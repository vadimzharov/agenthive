package credentials

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/vadimzharov/agenthive/internal/actor"
)

const (
	managedByLabel = "app.kubernetes.io/managed-by"
	managedByValue = "agenthive"
	kindLabel      = "agenthive.io/credential-kind"
	credentialIDLabel = "agenthive.io/credential-id"
	claimPrefix = "agenthive-credname-"
	claimIDKey = "id"
	metaKey        = "meta.json"
)

// Manager stores credentials as a ConfigMap (metadata, see Credential) +
// Secret (the actual values) pair per credential, both named
// "credential-<name>", both in AgentHive's own namespace. Kept as two
// objects rather than one so the metadata -- safe to return from the list
// API -- and the values -- never returned once written -- have distinct,
// obviously-different-looking storage, instead of one object where a
// future change to the list handler could accidentally leak secret data by
// returning the wrong field.
type Manager struct {
	k8s       kubernetes.Interface
	namespace string
}

func NewManager(k8s kubernetes.Interface, namespace string) *Manager {
	return &Manager{k8s: k8s, namespace: namespace}
}

func objectName(credentialName string) string { return "credential-" + credentialName }

var ErrNotFound = fmt.Errorf("credential not found")
var ErrAlreadyExists = fmt.Errorf("credential already exists")

func (m *Manager) Create(ctx context.Context, req CreateRequest) (*Credential, error) {
	if err := ValidateName(req.Name); err != nil {
		return nil, err
	}

	var secretData map[string]string
	cred := Credential{Name: req.Name, Kind: req.Kind, CreatedAt: time.Now()}
	if a := actor.From(ctx); a != "" {
		cred.UpdatedBy = a
		cred.UpdatedAt = time.Now().UTC()
	}

	switch req.Kind {
	case KindSSH:
		if req.SSHPrivateKey == "" {
			return nil, fmt.Errorf("sshPrivateKey is required for an ssh credential")
		}
		// Repair terminal-copy-paste artifacts (CRLF, trailing whitespace,
		// a missing final newline) before validating or storing anything
		// -- see NormalizePastedSSHText's own doc comment for why this
		// has to happen here, not just be documented as a thing to avoid.
		req.SSHPrivateKey = NormalizePastedSSHText(req.SSHPrivateKey)
		if req.SSHPublicKey != "" {
			req.SSHPublicKey = NormalizePastedSSHText(req.SSHPublicKey)
		}
		if req.SSHKnownHosts != "" {
			req.SSHKnownHosts = NormalizePastedSSHText(req.SSHKnownHosts)
		}
		if err := ValidateSSHPrivateKey(req.SSHPrivateKey); err != nil {
			return nil, err
		}
		if req.SSHPublicKey != "" {
			if err := ValidateSSHPublicKey(req.SSHPublicKey); err != nil {
				return nil, err
			}
		}
		secretData = map[string]string{
			"id_ed25519":     req.SSHPrivateKey,
			"id_ed25519.pub": req.SSHPublicKey,
			"known_hosts":    req.SSHKnownHosts,
		}
	case KindEnv:
		if len(req.EnvValues) == 0 {
			return nil, fmt.Errorf("envValues must have at least one entry for an env credential")
		}
		secretData = req.EnvValues
		cred.EnvKeys = sortedKeys(req.EnvValues)
	case KindRegistry:
		// TrimSpace, not the full line-oriented normalization
		// NormalizePastedSSHText does: these are single-line fields (a
		// hostname, a username, a token), so the only realistic
		// copy-paste artifact is leading/trailing whitespace -- most
		// often a trailing newline from copying a token off a web page.
		server := strings.TrimSpace(req.RegistryServer)
		username := strings.TrimSpace(req.RegistryUsername)
		password := strings.TrimSpace(req.RegistryPassword)
		if server == "" || username == "" || password == "" {
			return nil, fmt.Errorf("registryServer, registryUsername, and registryPassword are all required for a registry credential")
		}
		cred.RegistryServer = server
		secretData = map[string]string{
			corev1.DockerConfigJsonKey: GenerateDockerConfigJSON(server, username, password),
		}
	default:
		return nil, fmt.Errorf("unknown credential kind %q (must be %q, %q, or %q)", req.Kind, KindSSH, KindEnv, KindRegistry)
	}

	// kubernetes.io/dockerconfigjson is its own Secret type specifically
	// so kubelet/other tooling that looks for image-pull credentials by
	// type can find it -- buildctl itself doesn't care, but there's no
	// reason not to label this one correctly, the same as any Secret
	// created directly (not through this library) for that purpose would
	// be.
	secretType := corev1.SecretTypeOpaque
	if req.Kind == KindRegistry {
		secretType = corev1.SecretTypeDockerConfigJson
	}

	name := objectName(req.Name)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: m.namespace,
			Labels:    map[string]string{managedByLabel: managedByValue, kindLabel: string(req.Kind)},
		},
		Type:       secretType,
		StringData: secretData,
	}
	if _, err := m.k8s.CoreV1().Secrets(m.namespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return nil, ErrAlreadyExists
		}
		return nil, fmt.Errorf("writing credential secret: %w", err)
	}

	if err := m.saveMeta(ctx, cred); err != nil {
		// Best-effort cleanup so a failed metadata write doesn't leave an
		// orphaned Secret with no corresponding list entry.
		_ = m.k8s.CoreV1().Secrets(m.namespace).Delete(ctx, name, metav1.DeleteOptions{})
		return nil, err
	}
	return &cred, nil
}

func (m *Manager) saveMeta(ctx context.Context, cred Credential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("encoding credential metadata: %w", err)
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      objectName(cred.Name),
			Namespace: m.namespace,
			Labels:    map[string]string{managedByLabel: managedByValue, kindLabel: string(cred.Kind)},
		},
		Data: map[string]string{metaKey: string(data)},
	}
	_, err = m.k8s.CoreV1().ConfigMaps(m.namespace).Create(ctx, cm, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("writing credential metadata: %w", err)
	}
	return nil
}

func (m *Manager) List(ctx context.Context) ([]Credential, error) {
	list, err := m.k8s.CoreV1().ConfigMaps(m.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: managedByLabel + "=" + managedByValue,
	})
	if err != nil {
		return nil, err
	}

	creds := make([]Credential, 0, len(list.Items))
	for i := range list.Items {
		raw, ok := list.Items[i].Data[metaKey]
		if !ok {
			continue
		}
		var cred Credential
		if err := json.Unmarshal([]byte(raw), &cred); err != nil {
			continue // a corrupt record shouldn't take the whole list down
		}
		creds = append(creds, cred)
	}
	sort.Slice(creds, func(i, j int) bool { return creds[i].Name < creds[j].Name })
	return creds, nil
}

func (m *Manager) Delete(ctx context.Context, name string) error {
	err := m.k8s.CoreV1().Secrets(m.namespace).Delete(ctx, objectName(name), metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting credential secret: %w", err)
	}
	err = m.k8s.CoreV1().ConfigMaps(m.namespace).Delete(ctx, objectName(name), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("deleting credential metadata: %w", err)
	}
	return nil
}

// CredentialKind returns the kind ("ssh", "env", "registry") of the named
// credential, or "" when it doesn't exist -- including when only one of
// its two objects is left (the metadata ConfigMap or the Secret can each
// be removed by hand in Kubernetes, and either way the credential can't
// be attached any more). Only checks that the Secret exists; never reads
// or returns its values. Used to reject an instance Create/Update that
// names a missing credential up front, instead of saving a spec the
// controller can never apply (issue #101).
func (m *Manager) CredentialKind(ctx context.Context, name string) (string, error) {
	cm, err := m.k8s.CoreV1().ConfigMaps(m.namespace).Get(ctx, objectName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	_, err = m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, objectName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return cm.Labels[kindLabel], nil
}

// SSHMaterial returns the current contents of a saved ssh credential's
// Secret, keyed id_ed25519/id_ed25519.pub/known_hosts -- the exact shape
// instances.Provisioner writes straight into an instance's own ssh Secret
// when the admin attaches this credential (see internal/instances/
// secrets.go).
func (m *Manager) SSHMaterial(ctx context.Context, name string) (map[string]string, error) {
	return m.secretData(ctx, name)
}

// EnvMaterial merges the Secret contents of every named env credential
// into one map, for an instance that attaches more than one bundle. Later
// names in the list win on a key collision -- callers control order, so
// this is deterministic given the same input, not an arbitrary map
// iteration race.
func (m *Manager) EnvMaterial(ctx context.Context, names []string) (map[string]string, error) {
	merged := map[string]string{}
	for _, name := range names {
		data, err := m.secretData(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("credential %q: %w", name, err)
		}
		for k, v := range data {
			merged[k] = v
		}
	}
	return merged, nil
}

// MergedDockerConfigJSON merges the `auths` entries of every named
// registry credential's stored dockerconfigjson blob into one combined
// config.json -- the exact bytes instances.Provisioner writes straight
// into an instance's own docker-config Secret when the admin attaches
// these credentials (see internal/instances/secrets.go), same idiom as
// EnvMaterial above but at the `auths`-map level instead of the whole
// Secret. Later names in the list win on a duplicate registry-server
// key, same determinism convention (caller controls order, not an
// arbitrary map iteration race) as EnvMaterial.
func (m *Manager) MergedDockerConfigJSON(ctx context.Context, names []string) (string, error) {
	auths := map[string]interface{}{}
	for _, name := range names {
		data, err := m.secretData(ctx, name)
		if err != nil {
			return "", fmt.Errorf("credential %q: %w", name, err)
		}
		var parsed struct {
			Auths map[string]interface{} `json:"auths"`
		}
		if err := json.Unmarshal([]byte(data[corev1.DockerConfigJsonKey]), &parsed); err != nil {
			return "", fmt.Errorf("credential %q: parsing stored dockerconfigjson: %w", name, err)
		}
		for server, entry := range parsed.Auths {
			auths[server] = entry
		}
	}
	// Only ever built from re-marshaling already-valid JSON values parsed
	// above, so this cannot fail.
	data, _ := json.Marshal(map[string]interface{}{"auths": auths})
	return string(data), nil
}

// GenerateDockerConfigJSON builds the JSON a kubernetes.io/
// dockerconfigjson Secret expects (the same shape `kubectl create secret
// docker-registry` / `docker login` produce) for a single registry login
// -- exported so internal/instances' own test/verification code can
// construct one the same way without duplicating the format.
func GenerateDockerConfigJSON(server, username, password string) string {
	auth := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
	cfg := map[string]interface{}{
		"auths": map[string]interface{}{
			server: map[string]string{
				"username": username,
				"password": password,
				"auth":     auth,
			},
		},
	}
	// Only ever called with the three fields above already validated
	// non-empty and JSON-safe (strings) -- marshaling a map of strings
	// cannot fail.
	data, _ := json.Marshal(cfg)
	return string(data)
}

func (m *Manager) secretData(ctx context.Context, name string) (map[string]string, error) {
	secret, err := m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, objectName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(secret.Data))
	for k, v := range secret.Data {
		out[k] = string(v)
	}
	return out, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
