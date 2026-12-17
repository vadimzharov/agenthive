package credentials

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/backup"
)

const (
	managedByLabel    = "app.kubernetes.io/managed-by"
	managedByValue    = "agenthive"
	kindLabel         = "agenthive.io/credential-kind"
	credentialIDLabel = "agenthive.io/credential-id"
	ownerLabel        = "agenthive.io/owner"
	sharedLabel       = "agenthive.io/shared"
	claimPrefix       = "agenthive-credname-"
	claimIDKey        = "id"
	claimNameKey      = "name"
	metaKey           = "meta.json"
	credentialPrefix  = "credential-"
	idAlphabet        = "bcdfghjklmnpqrstvwxz2456789"
	idLength          = 12
)

// Manager stores credentials as a ConfigMap (metadata, see Credential) +
// Secret (the actual values) pair per credential, both named
// "credential-<id>", both in AgentHive's own namespace. Kept as two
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

func objectName(id string) string { return credentialPrefix + id }

var ErrNotFound = fmt.Errorf("credential not found")
var ErrAlreadyExists = fmt.Errorf("credential already exists")
var ErrNameAmbiguous = errors.New("credential name is ambiguous")

type AmbiguousNameError struct {
	IDs []string
}

func (e AmbiguousNameError) Error() string {
	return ErrNameAmbiguous.Error() + "; matching IDs: " + strings.Join(e.IDs, ", ")
}

func (e AmbiguousNameError) Unwrap() error { return ErrNameAmbiguous }

func ambiguousNameError(creds []Credential) error {
	ids := make([]string, 0, len(creds))
	for _, cred := range creds {
		ids = append(ids, cred.ID)
	}
	sort.Strings(ids)
	return AmbiguousNameError{IDs: ids}
}

type CredentialMetadata struct {
	ID           string
	Name         string
	Kind         string
	Owner        string
	Shared       bool
	UpdatedAt    time.Time
	EnvKeys      []string `json:"-"`
	ReservedKeys []string `json:"-"`
	FileName     string
	Size         int
	EnvVar       string
	Description  string
	NeedsValue   bool
}

func validID(id string) bool {
	if len(id) != idLength {
		return false
	}
	for _, char := range id {
		if !strings.ContainsRune(idAlphabet, char) {
			return false
		}
	}
	return true
}

func newCredentialID() (string, error) {
	max := big.NewInt(int64(len(idAlphabet)))
	buf := make([]byte, idLength)
	for i := range buf {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generating credential ID: %w", err)
		}
		buf[i] = idAlphabet[n.Int64()]
	}
	return string(buf), nil
}

func ownerKey(owner string) string {
	sum := sha256.Sum256([]byte(owner))
	return hex.EncodeToString(sum[:])[:12]
}

func effectiveOwner(owner string) string {
	if owner == "" {
		return "none:"
	}
	return owner
}

func claimName(owner, name string) string {
	return claimPrefix + ownerKey(owner) + "-" + name
}

func (m *Manager) Create(ctx context.Context, req CreateRequest) (*Credential, error) {
	if len([]rune(req.Description)) > 500 {
		return nil, fmt.Errorf("description must be 500 characters or fewer")
	}
	if err := ValidateName(req.Name); err != nil {
		return nil, err
	}
	id, err := newCredentialID()
	if err != nil {
		return nil, err
	}
	owner := effectiveOwner(actor.From(ctx))
	shared := req.Shared && actor.RoleFrom(ctx) == "admin"

	var secretData map[string]string
	cred := Credential{ID: id, Name: req.Name, Kind: req.Kind, Owner: owner, Shared: shared, CreatedAt: time.Now(), Description: req.Description}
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
		if err := ValidateEnvValues(req.EnvValues); err != nil {
			return nil, err
		}
		secretData = req.EnvValues
		cred.EnvKeys = sortedKeys(req.EnvValues)
		cred.ReservedKeys = reservedEnvKeys(cred.EnvKeys)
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
	case KindFile:
		data, err := ValidateFileCredential(req.FileName, req.EnvVar, req.ContentBase64)
		if err != nil {
			return nil, err
		}
		cred.FileName, cred.EnvVar, cred.Size = req.FileName, req.EnvVar, len(data)
		secretData = map[string]string{req.FileName: string(data)}
	default:
		return nil, fmt.Errorf("unknown credential kind %q (must be %q, %q, %q, or %q)", req.Kind, KindSSH, KindEnv, KindRegistry, KindFile)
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

	if err := m.claim(ctx, cred); err != nil {
		return nil, err
	}
	name := objectName(cred.ID)
	labels := credentialLabels(cred)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: m.namespace, Labels: labels},
		Type:       secretType,
		Data:       stringBytes(secretData),
	}
	if _, err := m.k8s.CoreV1().Secrets(m.namespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		_ = m.releaseClaim(ctx, cred)
		if apierrors.IsAlreadyExists(err) {
			return nil, ErrAlreadyExists
		}
		return nil, fmt.Errorf("writing credential secret: %w", err)
	}

	if err := m.saveMeta(ctx, cred); err != nil {
		_ = m.k8s.CoreV1().Secrets(m.namespace).Delete(ctx, name, metav1.DeleteOptions{})
		_ = m.releaseClaim(ctx, cred)
		return nil, err
	}
	return &cred, nil
}

// Update replaces only supplied secret fields. It writes the Secret first,
// then updates metadata; on metadata failure the old Secret is restored.
func (m *Manager) Update(ctx context.Context, id string, req UpdateRequest) (*Credential, error) {
	if req.Description != nil && len([]rune(*req.Description)) > 500 {
		return nil, fmt.Errorf("description must be 500 characters or fewer")
	}
	if !validID(id) {
		return nil, ErrNotFound
	}
	cms := m.k8s.CoreV1().ConfigMaps(m.namespace)
	cm, err := cms.Get(ctx, objectName(id), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var cred Credential
	if err := json.Unmarshal([]byte(cm.Data[metaKey]), &cred); err != nil {
		return nil, fmt.Errorf("reading credential metadata: %w", err)
	}
	if req.Name != nil && *req.Name != cred.Name {
		return nil, fmt.Errorf("credential name is immutable")
	}
	if req.Kind != nil && *req.Kind != cred.Kind {
		return nil, fmt.Errorf("credential kind is immutable")
	}
	if req.Description != nil {
		cred.Description = *req.Description
	}
	secrets := m.k8s.CoreV1().Secrets(m.namespace)
	needsValue := cm.Annotations[backup.NeedsValueAnnotation] == "true"
	secret, err := secrets.Get(ctx, objectName(id), metav1.GetOptions{})
	missing := false
	if apierrors.IsNotFound(err) && needsValue {
		// Restored from a backup without secret values (#994): this update
		// gives it its value again, so every value is required (there are
		// no old ones to keep) and the Secret is created.
		missing = true
		secretType := corev1.SecretTypeOpaque
		if cred.Kind == KindRegistry {
			secretType = corev1.SecretTypeDockerConfigJson
		}
		secret = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: objectName(id), Namespace: m.namespace, Labels: credentialLabels(cred)}, Type: secretType}
		err = nil
	}
	if err != nil {
		return nil, err
	}
	oldData := map[string][]byte{}
	for k, v := range secret.Data {
		oldData[k] = append([]byte(nil), v...)
	}
	data := map[string][]byte{}
	for k, v := range oldData {
		data[k] = v
	}
	switch cred.Kind {
	case KindSSH:
		for field, key := range map[string]string{"sshPrivateKey": "id_ed25519", "sshPublicKey": "id_ed25519.pub", "sshKnownHosts": "known_hosts"} {
			var value *string
			switch field {
			case "sshPrivateKey":
				value = req.SSHPrivateKey
			case "sshPublicKey":
				value = req.SSHPublicKey
			case "sshKnownHosts":
				value = req.SSHKnownHosts
			}
			if value == nil {
				continue
			}
			normalized := NormalizePastedSSHText(*value)
			if field == "sshPrivateKey" {
				if err := ValidateSSHPrivateKey(normalized); err != nil {
					return nil, err
				}
			} else if field == "sshPublicKey" && normalized != "\n" {
				if err := ValidateSSHPublicKey(normalized); err != nil {
					return nil, err
				}
			}
			if *value == "" && field != "sshPrivateKey" {
				delete(data, key)
			} else {
				data[key] = []byte(normalized)
			}
		}
		if len(data["id_ed25519"]) == 0 {
			return nil, fmt.Errorf("sshPrivateKey must remain present")
		}
	case KindEnv:
		if req.EnvValues == nil {
			return nil, fmt.Errorf("envValues is required for env updates")
		}
		merged := map[string]string{}
		for key, value := range req.EnvValues {
			if !envKeyPattern.MatchString(key) {
				return nil, fmt.Errorf("invalid env key %q", key)
			}
			if value == nil {
				old, ok := oldData[key]
				if !ok {
					return nil, fmt.Errorf("new env key %q must have a value", key)
				}
				merged[key] = string(old)
			} else {
				merged[key] = *value
			}
		}
		if err := ValidateEnvValues(merged); err != nil {
			return nil, err
		}
		data = map[string][]byte{}
		for k, v := range merged {
			data[k] = []byte(v)
		}
		cred.EnvKeys = sortedKeys(merged)
		cred.ReservedKeys = reservedEnvKeys(cred.EnvKeys)
	case KindRegistry:
		if req.RegistryServer != nil && strings.TrimSpace(*req.RegistryServer) != cred.RegistryServer {
			return nil, fmt.Errorf("registry server is immutable")
		}
		if (req.RegistryUsername == nil) != (req.RegistryPassword == nil) {
			return nil, fmt.Errorf("registry username and password must be replaced together")
		}
		if req.RegistryUsername != nil {
			u, p := strings.TrimSpace(*req.RegistryUsername), strings.TrimSpace(*req.RegistryPassword)
			if u == "" || p == "" {
				return nil, fmt.Errorf("registry username and password are required")
			}
			data[corev1.DockerConfigJsonKey] = []byte(GenerateDockerConfigJSON(cred.RegistryServer, u, p))
		}
	case KindFile:
		if req.FileName != nil {
			cred.FileName = *req.FileName
		}
		if req.EnvVar != nil {
			cred.EnvVar = *req.EnvVar
		}
		if req.ContentBase64 != nil {
			decoded, err := ValidateFileCredential(cred.FileName, cred.EnvVar, *req.ContentBase64)
			if err != nil {
				return nil, err
			}
			data = map[string][]byte{cred.FileName: decoded}
			cred.Size = len(decoded)
		} else {
			var content []byte
			for _, v := range oldData {
				content = v
				break
			}
			if _, err := ValidateFileCredential(cred.FileName, cred.EnvVar, base64.StdEncoding.EncodeToString(content)); err != nil {
				return nil, err
			}
			data = map[string][]byte{cred.FileName: content}
			cred.Size = len(content)
		}
	default:
		return nil, fmt.Errorf("unknown credential kind %q", cred.Kind)
	}
	previous := secret.DeepCopy()
	secret.Data = data
	if missing {
		_, err = secrets.Create(ctx, secret, metav1.CreateOptions{})
	} else {
		_, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("updating credential secret: %w", err)
	}
	if a := actor.From(ctx); a != "" {
		cred.UpdatedBy = a
	}
	cred.UpdatedAt = time.Now().UTC()
	cred.NeedsValue = false
	encoded, err := json.Marshal(cred)
	if err == nil {
		cm.Data[metaKey] = string(encoded)
		if needsValue {
			delete(cm.Annotations, backup.NeedsValueAnnotation)
		}
		_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	}
	if err != nil && missing {
		_ = secrets.Delete(context.WithoutCancel(ctx), secret.Name, metav1.DeleteOptions{})
		return nil, fmt.Errorf("updating credential metadata: %w", err)
	}
	if err != nil {
		_, restoreErr := secrets.Update(ctx, previous, metav1.UpdateOptions{})
		if restoreErr != nil {
			return nil, fmt.Errorf("updating metadata failed (%v) and secret rollback failed: %w", err, restoreErr)
		}
		return nil, fmt.Errorf("updating credential metadata: %w", err)
	}
	return &cred, nil
}

func credentialLabels(cred Credential) map[string]string {
	return map[string]string{
		managedByLabel:    managedByValue,
		kindLabel:         string(cred.Kind),
		credentialIDLabel: cred.ID,
		ownerLabel:        ownerKey(cred.Owner),
		sharedLabel:       fmt.Sprint(cred.Shared),
	}
}

func stringBytes(values map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(values))
	for k, v := range values {
		out[k] = []byte(v)
	}
	return out
}

func (m *Manager) claim(ctx context.Context, cred Credential) error {
	claims := m.k8s.CoreV1().ConfigMaps(m.namespace)
	lockName := claimPrefix + "lock-" + ownerKey(cred.Owner) + "-" + cred.Name
	lock := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: lockName, Namespace: m.namespace},
		Data:       map[string]string{claimIDKey: cred.ID, claimNameKey: cred.Name},
	}
	if _, err := claims.Create(ctx, lock, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("locking credential name %q: %w", cred.Name, err)
		}
		existing, getErr := claims.Get(ctx, lockName, metav1.GetOptions{})
		if getErr != nil {
			return getErr
		}
		if existing.CreationTimestamp.IsZero() || time.Since(existing.CreationTimestamp.Time) < time.Minute {
			return ErrAlreadyExists
		}
		uid := existing.UID
		if err := claims.Delete(ctx, lockName, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			return fmt.Errorf("removing stale credential name lock %q: %w", cred.Name, err)
		}
		if _, err := claims.Create(ctx, lock, metav1.CreateOptions{}); err != nil {
			if apierrors.IsAlreadyExists(err) {
				return ErrAlreadyExists
			}
			return fmt.Errorf("locking credential name %q: %w", cred.Name, err)
		}
	}
	defer m.deleteClaim(context.WithoutCancel(ctx), lockName, cred.ID)

	ownerClaim := claimName(cred.Owner, cred.Name)
	sharedClaim := claimName("*", cred.Name)
	claimNames := []string{ownerClaim}
	if cred.Shared {
		claimNames = []string{sharedClaim}
	}
	created := make([]string, 0, len(claimNames))
	for _, name := range claimNames {
		if existing, err := claims.Get(ctx, name, metav1.GetOptions{}); err == nil {
			if existing.Data[claimIDKey] != cred.ID {
				for _, createdName := range created {
					_ = m.deleteClaim(ctx, createdName, cred.ID)
				}
				return ErrAlreadyExists
			}
			continue
		} else if !apierrors.IsNotFound(err) {
			for _, createdName := range created {
				_ = m.deleteClaim(ctx, createdName, cred.ID)
			}
			return fmt.Errorf("checking credential name claim %q: %w", name, err)
		}
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: m.namespace},
			Data:       map[string]string{claimIDKey: cred.ID},
		}
		if _, err := claims.Create(ctx, cm, metav1.CreateOptions{}); err != nil {
			for _, createdName := range created {
				_ = m.deleteClaim(ctx, createdName, cred.ID)
			}
			if apierrors.IsAlreadyExists(err) {
				return ErrAlreadyExists
			}
			return fmt.Errorf("claiming credential name %q: %w", cred.Name, err)
		}
		created = append(created, name)
	}
	return nil
}

func (m *Manager) deleteClaim(ctx context.Context, name, id string) error {
	claims := m.k8s.CoreV1().ConfigMaps(m.namespace)
	claim, err := claims.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if claim.Data[claimIDKey] != id {
		return nil
	}
	uid := claim.UID
	err = claims.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return nil
	}
	return err
}

func (m *Manager) releaseClaim(ctx context.Context, cred Credential) error {
	if err := m.deleteClaim(ctx, claimName(cred.Owner, cred.Name), cred.ID); err != nil {
		return err
	}
	if err := m.deleteClaim(ctx, claimName("*", cred.Name), cred.ID); err != nil {
		return err
	}
	lockName := claimPrefix + "lock-" + ownerKey(cred.Owner) + "-" + cred.Name
	if err := m.deleteClaim(ctx, lockName, cred.ID); err != nil {
		return err
	}
	return nil
}

func (m *Manager) saveMeta(ctx context.Context, cred Credential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("encoding credential metadata: %w", err)
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      objectName(cred.ID),
			Namespace: m.namespace,
			Labels:    credentialLabels(cred),
		},
		Data: map[string]string{metaKey: string(data)},
	}
	_, err = m.k8s.CoreV1().ConfigMaps(m.namespace).Create(ctx, cm, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("writing credential metadata: %w", err)
	}
	return nil
}

func (m *Manager) Migrate(ctx context.Context) error {
	cms, err := m.k8s.CoreV1().ConfigMaps(m.namespace).List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		return err
	}
	for i := range cms.Items {
		cm := &cms.Items[i]
		if cm.Labels[kindLabel] == "" {
			continue
		}
		var cred Credential
		if json.Unmarshal([]byte(cm.Data[metaKey]), &cred) != nil {
			continue
		}
		if cred.ID == "" {
			id, err := newCredentialID()
			if err != nil {
				log.Printf("credentials: migration: could not generate ID for %q: %v", cm.Name, err)
				continue
			}
			cred.ID = id
		}
		if existingID := cm.Labels[credentialIDLabel]; existingID != "" && existingID != cred.ID {
			log.Printf("credentials: migration: ID %q does not match label %q for %q, skipping", cred.ID, existingID, cm.Name)
			continue
		}
		if !validID(cred.ID) {
			log.Printf("credentials: migration: invalid ID %q for %q, skipping", cred.ID, cm.Name)
			continue
		}
		if existing, err := m.k8s.CoreV1().ConfigMaps(m.namespace).Get(ctx, objectName(cred.ID), metav1.GetOptions{}); err == nil && existing.Name != cm.Name {
			log.Printf("credentials: migration: ID %q already in use by %q for %q, skipping", cred.ID, existing.Name, cm.Name)
			continue
		} else if err != nil && !apierrors.IsNotFound(err) {
			log.Printf("credentials: migration: checking ID %q: %v", cred.ID, err)
			continue
		}
		if cred.Owner == "" {
			cred.Owner = "none:"
			cred.Shared = false
		}
		if cred.Kind == "" {
			cred.Kind = Kind(cm.Labels[kindLabel])
		}
		labels := credentialLabels(cred)
		updated, err := json.Marshal(cred)
		if err != nil {
			log.Printf("credentials: migration: encoding %q: %v", cm.Name, err)
			continue
		}
		metadataChanged := cm.Data[metaKey] != string(updated)
		for key, value := range labels {
			if cm.Labels[key] != value {
				metadataChanged = true
			}
		}
		secret, secretErr := m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
		if secretErr != nil && !apierrors.IsNotFound(secretErr) {
			log.Printf("credentials: migration: checking secret %q: %v", cm.Name, secretErr)
			continue
		}
		if secretErr == nil {
			secretLabels := mergeLabels(secret.Labels, labels)
			secretChanged := false
			for key, value := range labels {
				if secret.Labels[key] != value {
					secretChanged = true
				}
			}
			if secretChanged {
				if err := m.patchLabels(ctx, "secrets", cm.Name, secretLabels); err != nil {
					log.Printf("credentials: migration: updating secret %q: %v", cm.Name, err)
				}
			}
		}
		if metadataChanged {
			metadataLabels := mergeLabels(cm.Labels, labels)
			patch, err := json.Marshal(map[string]interface{}{"metadata": map[string]interface{}{"labels": metadataLabels}, "data": map[string]string{metaKey: string(updated)}})
			if err != nil {
				log.Printf("credentials: migration: patching metadata %q: %v", cm.Name, err)
				continue
			}
			if _, err := m.k8s.CoreV1().ConfigMaps(m.namespace).Patch(ctx, cm.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
				log.Printf("credentials: migration: updating credential metadata %q: %v", cm.Name, err)
				continue
			}
		}

		if err := m.claim(ctx, cred); err != nil {
			log.Printf("credentials: migration: claiming %q: %v", cm.Name, err)
		}
		if cred.Shared {
			if err := m.deleteClaim(ctx, claimName(cred.Owner, cred.Name), cred.ID); err != nil {
				log.Printf("credentials: migration: deleting personal claim %q: %v", cm.Name, err)
			}
		} else {
			if err := m.deleteClaim(ctx, claimName("*", cred.Name), cred.ID); err != nil {
				log.Printf("credentials: migration: deleting shared claim %q: %v", cm.Name, err)
			}
		}
	}
	return nil
}

func (m *Manager) patchLabels(ctx context.Context, resource, name string, labels map[string]string) error {
	patch, err := json.Marshal(map[string]interface{}{"metadata": map[string]interface{}{"labels": labels}})
	if err != nil {
		return err
	}
	if resource == "configmaps" {
		_, err = m.k8s.CoreV1().ConfigMaps(m.namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	} else {
		_, err = m.k8s.CoreV1().Secrets(m.namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	}
	return err
}

func (m *Manager) List(ctx context.Context, owners ...string) ([]Credential, error) {
	list, err := m.k8s.CoreV1().ConfigMaps(m.namespace).List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		return nil, err
	}
	owner := ""
	if len(owners) > 0 {
		owner = effectiveOwner(owners[0])
	}
	filterOwner := owner != "" && actor.RoleFrom(ctx) != "admin"
	creds := make([]Credential, 0, len(list.Items))
	for i := range list.Items {
		var cred Credential
		if err := json.Unmarshal([]byte(list.Items[i].Data[metaKey]), &cred); err != nil {
			continue
		}
		labelID := list.Items[i].Labels[credentialIDLabel]
		if cred.ID == "" {
			cred.ID = labelID
		}
		if labelID != "" && labelID != cred.ID {
			continue
		}
		if filterOwner && cred.Owner != owner && !cred.Shared {
			continue
		}
		if cred.Kind == KindEnv {
			cred.ReservedKeys = reservedEnvKeys(cred.EnvKeys)
		}
		cred.NeedsValue = list.Items[i].Annotations[backup.NeedsValueAnnotation] == "true"
		creds = append(creds, cred)
	}
	sort.Slice(creds, func(i, j int) bool {
		if creds[i].Name == creds[j].Name {
			return creds[i].ID < creds[j].ID
		}
		return creds[i].Name < creds[j].Name
	})
	return creds, nil
}

func reservedEnvKeys(keys []string) []string {
	out := make([]string, 0)
	for _, key := range keys {
		if IsReservedEnvName(key) {
			out = append(out, key)
		}
	}
	return out
}

func (m *Manager) lookup(ctx context.Context, id string) (*corev1.ConfigMap, Credential, error) {
	cms := m.k8s.CoreV1().ConfigMaps(m.namespace)
	cm, err := cms.Get(ctx, objectName(id), metav1.GetOptions{})
	if err == nil && cm.Labels[credentialIDLabel] == id {
		var cred Credential
		if json.Unmarshal([]byte(cm.Data[metaKey]), &cred) == nil && (cred.ID == "" || cred.ID == id) {
			if cred.ID == "" {
				cred.ID = id
			}
			if cred.Kind == KindEnv {
				cred.ReservedKeys = reservedEnvKeys(cred.EnvKeys)
			}
			cred.NeedsValue = cm.Annotations[backup.NeedsValueAnnotation] == "true"
			return cm, cred, nil
		}
	} else if err != nil && !apierrors.IsNotFound(err) {
		return nil, Credential{}, err
	}
	list, err := cms.List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		return nil, Credential{}, err
	}
	for i := range list.Items {
		item := &list.Items[i]
		var cred Credential
		if json.Unmarshal([]byte(item.Data[metaKey]), &cred) != nil {
			continue
		}
		labelID := item.Labels[credentialIDLabel]
		if cred.ID == "" {
			cred.ID = labelID
		}
		if cred.ID == id && labelID == id {
			if cred.Kind == KindEnv {
				cred.ReservedKeys = reservedEnvKeys(cred.EnvKeys)
			}
			cred.NeedsValue = item.Annotations[backup.NeedsValueAnnotation] == "true"
			return item, cred, nil
		}
	}
	return nil, Credential{}, ErrNotFound
}

func metadata(cred Credential) CredentialMetadata {
	reserved := make([]string, 0)
	if cred.Kind == KindEnv {
		for _, key := range cred.EnvKeys {
			if IsReservedEnvName(key) {
				reserved = append(reserved, key)
			}
		}
	}
	return CredentialMetadata{ID: cred.ID, Name: cred.Name, Kind: string(cred.Kind), Owner: cred.Owner, Shared: cred.Shared, UpdatedAt: cred.UpdatedAt, EnvKeys: append([]string(nil), cred.EnvKeys...), ReservedKeys: reserved, FileName: cred.FileName, Size: cred.Size, EnvVar: cred.EnvVar, Description: cred.Description, NeedsValue: cred.NeedsValue}
}

func (m *Manager) CredentialByID(ctx context.Context, id string) (CredentialMetadata, bool, error) {
	_, cred, err := m.lookup(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return CredentialMetadata{}, false, nil
	}
	if err != nil {
		return CredentialMetadata{}, false, err
	}
	return metadata(cred), true, nil
}

// CredentialMetadataList returns one metadata snapshot for update fingerprinting.
func (m *Manager) CredentialMetadataList(ctx context.Context) ([]CredentialMetadata, error) {
	creds, err := m.credentials(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CredentialMetadata, 0, len(creds))
	for _, cred := range creds {
		out = append(out, metadata(cred))
	}
	return out, nil
}

// CredentialMetadataVisible reports whether a caller can access credential metadata.
// Keep this rule shared with AccessibleCredentialIDs so API annotations and
// credential selection cannot disagree about visibility.
func CredentialMetadataVisible(cred CredentialMetadata, owner string, isAdmin bool) bool {
	owner = effectiveOwner(owner)
	return cred.Owner == owner || cred.Shared || isAdmin && cred.Owner == "none:"
}

func (m *Manager) credentials(ctx context.Context) ([]Credential, error) {
	list, err := m.k8s.CoreV1().ConfigMaps(m.namespace).List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		return nil, err
	}
	out := make([]Credential, 0, len(list.Items))
	for i := range list.Items {
		cm := &list.Items[i]
		var cred Credential
		if json.Unmarshal([]byte(cm.Data[metaKey]), &cred) != nil {
			continue
		}
		labelID := cm.Labels[credentialIDLabel]
		if cred.ID == "" {
			cred.ID = labelID
		}
		if cred.ID == "" || labelID != "" && labelID != cred.ID {
			continue
		}
		cred.NeedsValue = cm.Annotations[backup.NeedsValueAnnotation] == "true"
		out = append(out, cred)
	}
	return out, nil
}

func (m *Manager) CredentialByName(ctx context.Context, name string) (CredentialMetadata, bool, error) {
	return m.credentialByName(ctx, name, "", false)
}

func (m *Manager) CredentialByNameForOwner(ctx context.Context, name, owner string) (CredentialMetadata, bool, error) {
	return m.credentialByName(ctx, name, effectiveOwner(owner), true)
}

func (m *Manager) credentialByName(ctx context.Context, name, owner string, filterOwner bool) (CredentialMetadata, bool, error) {
	creds, err := m.credentials(ctx)
	if err != nil {
		return CredentialMetadata{}, false, err
	}
	var found *Credential
	var matches []Credential
	for i := range creds {
		if creds[i].Name != name || filterOwner && effectiveOwner(creds[i].Owner) != owner {
			continue
		}
		matches = append(matches, creds[i])
	}
	if len(matches) > 1 {
		return CredentialMetadata{}, false, ambiguousNameError(matches)
	}
	if len(matches) == 1 {
		found = &matches[0]
	}
	if found == nil {
		return CredentialMetadata{}, false, nil
	}
	return metadata(*found), true, nil
}

func (m *Manager) ResolveCredentialName(ctx context.Context, name string, accessibleIDs []string) (CredentialMetadata, bool, error) {
	creds, err := m.credentials(ctx)
	if err != nil {
		return CredentialMetadata{}, false, err
	}
	allowed := make(map[string]bool, len(accessibleIDs))
	for _, id := range accessibleIDs {
		allowed[id] = true
	}
	matches := make([]Credential, 0, 1)
	for _, cred := range creds {
		if cred.Name == name && allowed[cred.ID] {
			matches = append(matches, cred)
		}
	}
	if len(matches) > 1 {
		return CredentialMetadata{}, false, ambiguousNameError(matches)
	}
	if len(matches) == 0 {
		return CredentialMetadata{}, false, nil
	}
	return metadata(matches[0]), true, nil
}

func (m *Manager) AccessibleCredentialIDs(ctx context.Context, owner string) ([]string, error) {
	creds, err := m.credentials(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(creds))
	isAdmin := actor.RoleFrom(ctx) == "admin"
	for _, cred := range creds {
		if CredentialMetadataVisible(metadata(cred), owner, isAdmin) {
			ids = append(ids, cred.ID)
		}
	}
	return ids, nil
}

func (m *Manager) SetShared(ctx context.Context, id string, shared bool) (*Credential, error) {
	cm, cred, err := m.lookup(ctx, id)
	if err != nil {
		return nil, err
	}
	if actor.RoleFrom(ctx) != "admin" {
		return nil, fmt.Errorf("sharing credentials requires admin")
	}
	if cred.Shared == shared {
		return &cred, nil
	}
	// Sharing publishes the values to every user, so an admin may share
	// only unowned credentials or their own -- never a user's personal
	// one. Unsharing only narrows access, so any admin may unshare any
	// credential: otherwise one shared under a subject that no longer
	// logs in (an auth.mode switch, a new IdP, a removed admin) could
	// never be unshared (issue #275).
	if shared && cred.Owner != "none:" && cred.Owner != effectiveOwner(actor.From(ctx)) {
		return nil, fmt.Errorf("only unowned credentials or the admin's own credentials can be shared")
	}
	updated := cred
	updated.Shared = shared
	if err := m.claim(ctx, updated); err != nil {
		return nil, err
	}
	data, err := json.Marshal(updated)
	if err != nil {
		claimOwner := updated.Owner
		if updated.Shared {
			claimOwner = "*"
		}
		_ = m.deleteClaim(context.WithoutCancel(ctx), claimName(claimOwner, updated.Name), updated.ID)
		return nil, err
	}
	cm.Data[metaKey] = string(data)
	cm.Labels = mergeLabels(cm.Labels, credentialLabels(updated))
	if _, err := m.k8s.CoreV1().ConfigMaps(m.namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		claimOwner := updated.Owner
		if updated.Shared {
			claimOwner = "*"
		}
		_ = m.deleteClaim(context.WithoutCancel(ctx), claimName(claimOwner, updated.Name), updated.ID)
		return nil, fmt.Errorf("updating credential metadata: %w", err)
	}
	secret, err := m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("checking credential secret labels: %w", err)
	}
	if err == nil {
		if err := m.patchLabels(ctx, "secrets", cm.Name, mergeLabels(secret.Labels, credentialLabels(updated))); err != nil {
			return nil, fmt.Errorf("updating credential secret labels: %w", err)
		}
	}
	oldClaimOwner := cred.Owner
	if cred.Shared {
		oldClaimOwner = "*"
	}
	if err := m.deleteClaim(ctx, claimName(oldClaimOwner, cred.Name), cred.ID); err != nil {
		return nil, err
	}
	return &updated, nil
}

// RekeyOwner moves every credential owned by from to the owner to (issue
// #275): metadata, the owner labels on both objects, and the per-owner
// name claim. Shared credentials keep their "*" claim. It returns the
// credentials that move (or would, with dryRun) and the names that clash
// with a personal credential to already owns; on any clash nothing is
// moved. Values are never read or rewritten.
func (m *Manager) RekeyOwner(ctx context.Context, from, to string, dryRun bool) ([]Credential, []string, error) {
	from, to = effectiveOwner(from), effectiveOwner(to)
	all, err := m.credentials(ctx)
	if err != nil {
		return nil, nil, err
	}
	taken := map[string]bool{}
	for _, c := range all {
		if effectiveOwner(c.Owner) == to && !c.Shared {
			taken[c.Name] = true
		}
	}
	var moving []Credential
	var conflicts []string
	for _, c := range all {
		if effectiveOwner(c.Owner) != from {
			continue
		}
		if !c.Shared && taken[c.Name] {
			conflicts = append(conflicts, c.Name)
			continue
		}
		moving = append(moving, c)
	}
	if dryRun || len(conflicts) > 0 {
		return moving, conflicts, nil
	}
	moved := make([]Credential, 0, len(moving))
	for _, c := range moving {
		updated, err := m.setOwner(ctx, c.ID, to)
		if err != nil {
			return moved, nil, fmt.Errorf("moving credential %q: %w", c.Name, err)
		}
		moved = append(moved, *updated)
	}
	return moved, nil, nil
}

// setOwner re-keys one credential: claim the name for the new owner first
// (fails with ErrAlreadyExists on a clash), then rewrite metadata and
// labels, then release the old owner's claim.
func (m *Manager) setOwner(ctx context.Context, id, to string) (*Credential, error) {
	cm, cred, err := m.lookup(ctx, id)
	if err != nil {
		return nil, err
	}
	from := effectiveOwner(cred.Owner)
	if from == to {
		return &cred, nil
	}
	updated := cred
	updated.Owner = to
	if !cred.Shared {
		if err := m.claim(ctx, updated); err != nil {
			return nil, err
		}
	}
	data, err := json.Marshal(updated)
	if err != nil {
		return nil, err
	}
	cm.Data[metaKey] = string(data)
	cm.Labels = mergeLabels(cm.Labels, credentialLabels(updated))
	if _, err := m.k8s.CoreV1().ConfigMaps(m.namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		if !cred.Shared {
			_ = m.deleteClaim(context.WithoutCancel(ctx), claimName(to, updated.Name), updated.ID)
		}
		return nil, fmt.Errorf("updating credential metadata: %w", err)
	}
	secret, err := m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("checking credential secret labels: %w", err)
	}
	if err == nil {
		if err := m.patchLabels(ctx, "secrets", cm.Name, mergeLabels(secret.Labels, credentialLabels(updated))); err != nil {
			return nil, fmt.Errorf("updating credential secret labels: %w", err)
		}
	}
	if !cred.Shared {
		if err := m.deleteClaim(ctx, claimName(from, cred.Name), cred.ID); err != nil {
			return nil, err
		}
	}
	return &updated, nil
}

func mergeLabels(have, updates map[string]string) map[string]string {
	out := make(map[string]string, len(have)+len(updates))
	for key, value := range have {
		out[key] = value
	}
	for key, value := range updates {
		out[key] = value
	}
	return out
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	cm, cred, err := m.lookup(ctx, id)
	if err != nil {
		return err
	}
	secretName := cm.Name
	if err := m.k8s.CoreV1().Secrets(m.namespace).Delete(ctx, secretName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting credential secret: %w", err)
	}
	if err := m.k8s.CoreV1().ConfigMaps(m.namespace).Delete(ctx, cm.Name, metav1.DeleteOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return ErrNotFound
		}
		return fmt.Errorf("deleting credential metadata: %w", err)
	}
	return m.releaseClaim(ctx, cred)
}

// CredentialKind returns the kind ("ssh", "env", "registry") of the named
// credential, or "" when it doesn't exist -- including when only one of
// its two objects is left (the metadata ConfigMap or the Secret can each
// be removed by hand in Kubernetes, and either way the credential can't
// be attached any more). Only checks that the Secret exists; never reads
// or returns its values. Used to reject an instance Create/Update that
// names a missing credential up front, instead of saving a spec the
// controller can never apply (issue #101).
func (m *Manager) CredentialKind(ctx context.Context, id string) (string, error) {
	cm, cred, err := m.lookup(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	secret, err := m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if secretID := secret.Labels[credentialIDLabel]; secretID != "" && cred.ID != "" && secretID != cred.ID {
		return "", nil
	}
	if cred.Kind != "" {
		return string(cred.Kind), nil
	}
	return cm.Labels[kindLabel], nil
}

// SSHMaterial returns the current contents of a saved ssh credential's
// Secret, keyed id_ed25519/id_ed25519.pub/known_hosts -- the exact shape
// instances.Provisioner writes straight into an instance's own ssh Secret
// when the admin attaches this credential (see internal/instances/
// secrets.go).
func (m *Manager) SSHMaterial(ctx context.Context, id string) (map[string]string, error) {
	return m.secretData(ctx, id)
}

// EnvMaterial merges the Secret contents of every credential ID in the list
// into one map, for an instance that attaches more than one bundle. Later
// IDs in the list win on a key collision -- callers control order, so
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

func (m *Manager) FileMaterials(ctx context.Context, ids []string) ([]FileMaterial, error) {
	out := make([]FileMaterial, 0, len(ids))
	for _, id := range ids {
		cm, cred, err := m.lookup(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("credential %q: %w", id, err)
		}
		if cred.Kind != KindFile {
			return nil, fmt.Errorf("credential %q is not a file credential", id)
		}
		sec, err := m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		out = append(out, FileMaterial{ID: cred.ID, FileName: cred.FileName, EnvVar: cred.EnvVar, Content: append([]byte(nil), sec.Data[cred.FileName]...)})
	}
	return out, nil
}

// MergedDockerConfigJSON merges the `auths` entries of every registry
// credential ID's stored dockerconfigjson blob into one combined config.json
// -- the exact bytes instances.Provisioner writes straight
// into an instance's own docker-config Secret when the admin attaches
// these credentials (see internal/instances/secrets.go), same idiom as
// EnvMaterial above but at the `auths`-map level instead of the whole
// Secret. Later IDs in the list win on a duplicate registry-server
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

func (m *Manager) secretData(ctx context.Context, id string) (map[string]string, error) {
	cm, cred, err := m.lookup(ctx, id)
	if err != nil {
		return nil, err
	}
	secret, err := m.k8s.CoreV1().Secrets(m.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if cred.ID != "" && secret.Labels[credentialIDLabel] != "" && secret.Labels[credentialIDLabel] != cred.ID {
		return nil, ErrNotFound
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
