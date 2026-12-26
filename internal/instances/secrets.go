package instances

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/platformenv"
)

// CredentialReader provides credential material by stable ID for reconciliation.
type CredentialReader interface {
	SSHMaterial(ctx context.Context, id string) (map[string]string, error)
	EnvMaterial(ctx context.Context, ids []string) (map[string]string, error)
	MergedDockerConfigJSON(ctx context.Context, ids []string) (string, error)
	FileMaterials(ctx context.Context, ids []string) ([]credentials.FileMaterial, error)
}

type CredentialValidator interface {
	CredentialKind(ctx context.Context, id string) (string, error)
}

// CredentialMetadata is an alias for the credentials package type so the
// interfaces defined here return the same type that *credentials.Manager
// produces. This makes the type assertion work at compile time, not just
// at runtime.
type CredentialMetadata = credentials.CredentialMetadata

type CredentialMetadataReader interface {
	CredentialByID(ctx context.Context, id string) (CredentialMetadata, bool, error)
	CredentialByName(ctx context.Context, name string) (CredentialMetadata, bool, error)
	ResolveCredentialName(ctx context.Context, name string, accessibleIDs []string) (CredentialMetadata, bool, error)
	AccessibleCredentialIDs(ctx context.Context, owner string) ([]string, error)
}

type CredentialMetadataLister interface {
	CredentialMetadataList(ctx context.Context) ([]CredentialMetadata, error)
}

// sshSecretName/envSecretName are the deterministic per-instance Secret
// names AgentHive creates directly via the Kubernetes API -- not
// through Helm values -- specifically so raw secret material never gets
// copied into Helm's own release-history Secret (what `helm get values`/
// `helm get manifest` would otherwise expose to anyone who can read Helm's
// storage). The chart only ever receives the resulting *Secret names*
// (sshSecretName/envSecretName in values.yaml), which it wires in via
// secretRef/envFrom -- see charts/agenthive-instance/templates/
// statefulset.yaml. The agent's own basic-auth password Secret
// ("<workloadName>-server-auth", e.g. "claude-01-server-auth") is the one exception: the chart renders that
// one itself from values.serverPassword (see templates/secret.yaml) --
// existingServerPassword below just reads it back across an Update so
// AgentHive doesn't have to also persist it.
//
// The argument is the instance's Helm release name (StoredSpec.releaseName).
func sshSecretName(release string) string          { return release + "-ssh" }
func envSecretName(release string) string          { return release + "-env" }
func dockerConfigSecretName(release string) string { return release + "-docker-config" }
func fileSecretName(release string) string         { return release + "-files" }

const pullCredentialLabel = "agenthive.io/pull-credential"

// applyCredentials copies the current value of whatever credentials spec
// references (from the library, via reader) into this instance's own
// ssh/env Secrets -- a full replace each time, not a merge: the set of
// attached credential IDs in spec is the complete desired state, so a
// credential that was detached since the last call must actually
// disappear from the instance's Secret, not linger. Called on every
// Create and every Update, so editing an instance (even with nothing
// credential-related changed) also naturally re-syncs it against the
// library -- e.g. if a credential's value was rotated since this instance
// last picked it up.
func (p *Provisioner) applyCredentials(ctx context.Context, spec StoredSpec) error {
	namespace, release := spec.Namespace, spec.releaseName()
	sshID := firstNonEmpty(spec.SSHCredentialID, spec.SSHCredentialName)
	if sshID != "" {
		data, err := p.creds.SSHMaterial(ctx, sshID)
		if err != nil {
			return fmt.Errorf("fetching ssh credential %q: %w", sshID, err)
		}
		if err := p.replaceSecret(ctx, namespace, sshSecretName(release), corev1.SecretTypeOpaque, data); err != nil {
			return fmt.Errorf("writing ssh secret: %w", err)
		}
	} else if err := p.deleteSecret(ctx, namespace, sshSecretName(release)); err != nil {
		return fmt.Errorf("deleting ssh secret: %w", err)
	}

	envIDs := credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames)
	if len(envIDs) > 0 {
		data, err := p.creds.EnvMaterial(ctx, envIDs)
		if err != nil {
			return fmt.Errorf("fetching env credentials %v: %w", envIDs, err)
		}
		for name := range data {
			if platformenv.IsManaged(name) {
				slog.Warn("dropping credential environment variable managed by AgentHive", "instanceID", spec.ID, "name", name)
				delete(data, name)
			}
		}
		if err := p.replaceSecret(ctx, namespace, envSecretName(release), corev1.SecretTypeOpaque, data); err != nil {
			return fmt.Errorf("writing env secret: %w", err)
		}
	} else if err := p.deleteSecret(ctx, namespace, envSecretName(release)); err != nil {
		return fmt.Errorf("deleting env secret: %w", err)
	}

	registryIDs := credentialRefs(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames)
	if len(registryIDs) > 0 {
		blob, err := p.creds.MergedDockerConfigJSON(ctx, registryIDs)
		if err != nil {
			return fmt.Errorf("fetching registry credentials %v: %w", registryIDs, err)
		}
		data := map[string]string{corev1.DockerConfigJsonKey: blob}
		if err := p.replaceSecret(ctx, namespace, dockerConfigSecretName(release), corev1.SecretTypeDockerConfigJson, data); err != nil {
			return fmt.Errorf("writing docker-config secret: %w", err)
		}
		// Also write to the build namespace so buildkitd (which runs
		// there) can mount the Secret cross-namespace is not possible
		// for k8s Secrets.
		if spec.BuildkitEnabled {
			if err := p.replaceSecret(ctx, spec.buildNamespace(), dockerConfigSecretName(release), corev1.SecretTypeDockerConfigJson, data); err != nil {
				return fmt.Errorf("writing docker-config secret to build namespace: %w", err)
			}
		}
	} else {
		if err := p.deleteSecret(ctx, namespace, dockerConfigSecretName(release)); err != nil {
			return fmt.Errorf("deleting docker-config secret: %w", err)
		}
		// Also clean up the build namespace copy.
		if spec.BuildkitEnabled {
			if err := p.deleteSecret(ctx, spec.buildNamespace(), dockerConfigSecretName(release)); err != nil {
				return fmt.Errorf("deleting docker-config secret from build namespace: %w", err)
			}
		}
	}
	fileIDs := credentialRefs(spec.FileCredentialIDs, spec.FileCredentialNames)
	var fileData = map[string]string{}
	if len(fileIDs) > 0 {
		files, err := p.creds.FileMaterials(ctx, fileIDs)
		if err != nil {
			return fmt.Errorf("fetching file credentials: %w", err)
		}
		for _, f := range files {
			fileData[f.FileName] = string(f.Content)
		}
	}
	if err := p.replaceSecret(ctx, namespace, fileSecretName(release), corev1.SecretTypeOpaque, fileData); err != nil {
		return fmt.Errorf("writing file credentials secret: %w", err)
	}
	inputs := renderInputs{}
	if p.agentSettings != nil {
		var err error
		inputs, err = p.loadRenderInputs(ctx)
		if err != nil {
			return err
		}
		inputs = p.specRenderInputs(ctx, spec, inputs, nil)
	}
	if err := p.applyPullCredentialCopies(ctx, spec, inputs, pullCredentialsFor(spec, inputs)); err != nil {
		return err
	}

	return nil
}

func (p *Provisioner) applyPullCredentialCopies(ctx context.Context, spec StoredSpec, pullInputs renderInputs, desired map[string][]string) error {
	keep := make(map[string]map[string]bool, len(desired))
	for namespace, ids := range desired {
		keep[namespace] = map[string]bool{}
		for _, id := range ids {
			blob, err := p.creds.MergedDockerConfigJSON(ctx, []string{id})
			if err != nil {
				settings := pullCredentialSettingNames(spec, pullInputs, id)
				return fmt.Errorf("resolving pull credential %q for %s: %w", id, strings.Join(settings, ", "), err)
			}
			name := pullSecretName(spec.releaseName(), id)
			if err := p.replaceSecretWithLabels(ctx, namespace, name, corev1.SecretTypeDockerConfigJson, map[string]string{corev1.DockerConfigJsonKey: blob}, map[string]string{pullCredentialLabel: id, instanceIDLabel: spec.ID}); err != nil {
				return fmt.Errorf("writing pull credential Secret %q in namespace %q: %w", name, namespace, err)
			}
			keep[namespace][name] = true
		}
	}
	namespaces, err := p.k8s.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: instanceIDLabel + "=" + spec.ID})
	if err != nil {
		return fmt.Errorf("listing instance namespaces for pull credential cleanup: %w", err)
	}
	seen := map[string]bool{spec.Namespace: true}
	if spec.BuildkitEnabled {
		seen[spec.buildNamespace()] = true
	}
	for _, namespace := range namespaces.Items {
		seen[namespace.Name] = true
	}
	for namespace := range desired {
		seen[namespace] = true
	}
	for namespace := range seen {
		secrets, err := p.k8s.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{LabelSelector: pullCredentialLabel})
		if err != nil {
			return fmt.Errorf("listing pull credential Secrets in namespace %q: %w", namespace, err)
		}
		for i := range secrets.Items {
			secret := &secrets.Items[i]
			if secret.Labels[instanceIDLabel] != spec.ID || keep[namespace][secret.Name] {
				continue
			}
			if err := p.deleteSecret(ctx, namespace, secret.Name); err != nil {
				return fmt.Errorf("deleting unused pull credential Secret %q: %w", secret.Name, err)
			}
		}
	}
	return nil
}

// SyncFileCredential reapplies one edited file credential to every attached instance.
func (p *Provisioner) SyncFileCredential(ctx context.Context, credID string, rerender bool) []string {
	usage, err := p.ReferenceUsage(ctx)
	if err != nil {
		return []string{"<usage lookup>"}
	}
	names := usage.Credentials[credID]
	sort.Strings(names)
	var failed []string
	for _, name := range names {
		spec, err := p.store.Get(ctx, name)
		if err != nil {
			failed = append(failed, name)
			continue
		}
		if err = p.applyCredentials(ctx, *spec); err != nil {
			failed = append(failed, name)
			continue
		}
		// A changed envVar or fileName changes the rendered pod template.
		if rerender && spec.Mode != "task" {
			reqID, idErr := newRequestID()
			if idErr != nil {
				failed = append(failed, name)
				continue
			}
			if err = p.store.RequestUpdate(ctx, spec.ID, reqID); err != nil {
				failed = append(failed, name)
			}
		}
	}
	return failed
}

// SyncRegistryPullCredential refreshes every image-pull copy after its source
// credential changes. Updating a Secret does not alter a pod template, so no
// restart or Helm render is requested.
func (p *Provisioner) SyncRegistryPullCredential(ctx context.Context, credID string) []string {
	namespaces, err := p.k8s.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		return []string{"<namespace lookup>"}
	}
	blob, err := p.creds.MergedDockerConfigJSON(ctx, []string{credID})
	if err != nil {
		return []string{"<pull credential lookup>"}
	}
	var failed []string
	for _, namespace := range namespaces.Items {
		secrets, err := p.k8s.CoreV1().Secrets(namespace.Name).List(ctx, metav1.ListOptions{LabelSelector: pullCredentialLabel + "=" + credID})
		if err != nil {
			failed = append(failed, namespace.Name+"/<pull Secret lookup>")
			continue
		}
		for i := range secrets.Items {
			secret := &secrets.Items[i]
			labels := map[string]string{pullCredentialLabel: secret.Labels[pullCredentialLabel]}
			if id := secret.Labels[instanceIDLabel]; id != "" {
				labels[instanceIDLabel] = id
			}
			if err := p.replaceSecretWithLabels(ctx, secret.Namespace, secret.Name, corev1.SecretTypeDockerConfigJson, map[string]string{corev1.DockerConfigJsonKey: blob}, labels); err != nil {
				failed = append(failed, secret.Namespace+"/"+secret.Name)
			}
		}
	}
	sort.Strings(failed)
	return failed
}

// replaceSecret creates the Secret if absent, or overwrites its entire
// contents with `data` on update -- unlike a merge, this is what lets
// detaching a credential (removing it from spec.EnvCredentialNames) that
// used to be the sole source of some key actually remove that key from the
// instance's Secret too. secretType matters beyond labeling: a
// kubernetes.io/dockerconfigjson Secret's own admission validation
// requires its data to be exactly the single `.dockerconfigjson` key
// callers here already provide for that case.
func (p *Provisioner) replaceSecret(ctx context.Context, namespace, name string, secretType corev1.SecretType, data map[string]string) error {
	return p.replaceSecretWithLabels(ctx, namespace, name, secretType, data, nil)
}

func (p *Provisioner) replaceSecretWithLabels(ctx context.Context, namespace, name string, secretType corev1.SecretType, data map[string]string, labels map[string]string) error {
	existing, err := p.k8s.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		secretLabels := map[string]string{managedByLabel: managedByValue, instanceIDLabel: instanceIDFromNamespace(namespace)}
		for key, value := range labels {
			secretLabels[key] = value
		}
		sec := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
				Labels:    secretLabels,
			},
			Type: secretType,
			Data: secretBytes(data),
		}
		_, err := p.k8s.CoreV1().Secrets(namespace).Create(ctx, sec, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	// Skip a write that wouldn't change anything: "restart pending"
	// (restart.go) treats any write after a container started as a change
	// that container hasn't picked up, and every Update re-applies
	// credentials whether or not they changed.
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	targetInstanceID := instanceIDFromNamespace(namespace)
	if id, ok := labels[instanceIDLabel]; ok {
		targetInstanceID = id
	}
	labelsMatch := existing.Labels[instanceIDLabel] == targetInstanceID
	for key, value := range labels {
		if existing.Labels[key] != value {
			labelsMatch = false
		}
	}
	existing.Labels[instanceIDLabel] = targetInstanceID
	if existing.Type == secretType && secretDataEqual(existing.Data, data) && labelsMatch {
		return nil
	}
	for key, value := range labels {
		existing.Labels[key] = value
	}
	existing.Data = secretBytes(data)
	existing.StringData = nil
	_, err = p.k8s.CoreV1().Secrets(namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func instanceIDFromNamespace(namespace string) string {
	return strings.TrimSuffix(strings.TrimPrefix(namespace, instanceNamespacePrefix), buildNamespaceSuffix)
}

func secretBytes(data map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(data))
	for k, v := range data {
		out[k] = []byte(v)
	}
	return out
}

func (p *Provisioner) deleteSecret(ctx context.Context, namespace, name string) error {
	err := p.k8s.CoreV1().Secrets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func secretDataEqual(have map[string][]byte, want map[string]string) bool {
	if len(have) != len(want) {
		return false
	}
	for k, v := range want {
		h, ok := have[k]
		if !ok || string(h) != v {
			return false
		}
	}
	return true
}

// existingServerPassword reads back opencode's own basic-auth password from
// the Secret the chart itself renders (templates/secret.yaml), so an Update
// that doesn't explicitly rotate the password can pass the *same* value
// back into Helm's values -- AgentHive never stores this password in
// its own Store (see StoredSpec's doc comment), only Kubernetes does, in
// that Secret.
func (p *Provisioner) existingServerPassword(ctx context.Context, spec StoredSpec) (string, bool) {
	sec, err := p.k8s.CoreV1().Secrets(spec.Namespace).Get(ctx, spec.serverAuthSecretName(), metav1.GetOptions{})
	if err != nil {
		return "", false
	}
	pw, ok := sec.Data["OPENCODE_SERVER_PASSWORD"]
	return string(pw), ok
}

// existingBrowserPassword is existingServerPassword's counterpart for the
// browser sidecar's own web-UI login password (see
// charts/agenthive-instance/templates/browser-secret.yaml).
func (p *Provisioner) existingBrowserPassword(ctx context.Context, namespace string) (string, bool) {
	sec, err := p.k8s.CoreV1().Secrets(namespace).Get(ctx, "browser-auth", metav1.GetOptions{})
	if err != nil {
		return "", false
	}
	pw, ok := sec.Data["WEB_AUTHENTICATION_PASSWORD"]
	return string(pw), ok
}

// InstancePasswords is what the dashboard's "copy password" action reads --
// see GetPasswords.
type InstancePasswords struct {
	// ServerPassword is opencode's own basic-auth password (and, for
	// agentType: claude, ttyd's -- same TTYD_CREDENTIAL value either
	// way, see templates/secret.yaml). Always populated once the
	// instance's Secret exists.
	ServerPassword string `json:"serverPassword"`
	// CodeServerPassword is only populated when CodeServerEnabled --
	// omitted (not just empty) otherwise, so the dashboard can tell
	// "no code-server" apart from "code-server's Secret isn't up yet".
	CodeServerPassword string `json:"codeServerPassword,omitempty"`
	// BrowserPassword follows CodeServerPassword's convention exactly:
	// only populated when BrowserEnabled, omitted otherwise.
	BrowserPassword string `json:"browserPassword,omitempty"`
	// Surfaces holds the passwords of exposed extension surfaces, keyed
	// capability ID -> surface key (e.g. surfaces["web-share"]["share"]);
	// see Instance.SurfaceURLs. code-server's is here too, besides the
	// older codeServerPassword field.
	Surfaces map[string]map[string]string `json:"surfaces,omitempty"`
}

// GetPasswords reads back name's actual Basic-auth passwords straight from
// Kubernetes -- the only place they're ever persisted (see StoredSpec's
// doc comment on ServerPassword: AgentHive's own Store never keeps a
// copy, by design, same reasoning CreateRequest/UpdateRequest's password
// fields are write-only and Instance's response type never echoes them
// back). This is the one deliberate exception to that "never round-trips"
// rule -- an admin who can already create/edit/delete this instance
// outright can already derive the same value with `kubectl get secret`;
// this just saves that round trip, on request, not as part of the normal
// list/get response.
func (p *Provisioner) GetPasswords(ctx context.Context, id string) (InstancePasswords, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return InstancePasswords{}, ErrNotFound
	}
	if err != nil {
		return InstancePasswords{}, err
	}

	var out InstancePasswords
	// Only return passwords for externally exposed surfaces (non-empty host).
	// The embedded terminal and browser proxies inject credentials server-side
	// and never call this endpoint.
	serverPasswordURL := spec.IngressHost != "" && !isTerminalAgent(spec.AgentType) && spec.IngressAuth != "agenthive"
	if isTerminalAgent(spec.AgentType) && spec.IngressHost != "" && !hasAgentHiveProtectedSurface(*spec, "terminal", "tty") {
		serverPasswordURL = true
	}
	if spec.OpencodeTerminalHost != "" && !hasAgentHiveProtectedSurface(*spec, "terminal", "tty") {
		serverPasswordURL = true
	}
	if serverPasswordURL {
		if pw, ok := p.existingServerPassword(ctx, *spec); ok {
			out.ServerPassword = pw
		}
	}
	if spec.CodeServerEnabled && spec.CodeServerHost != "" && !hasAgentHiveProtectedSurface(*spec, "code-server", "ide") {
		secrets, err := p.GetExtensionSecrets(ctx, spec.Namespace, "code-server")
		if err == nil {
			if pw, ok := secrets["surface-ide-password"]; ok {
				out.CodeServerPassword = pw
			}
		}
	}
	if spec.BrowserEnabled && spec.BrowserHost != "" && !hasAgentHiveProtectedSurface(*spec, "browser", "web") {
		if pw, ok := p.existingBrowserPassword(ctx, spec.Namespace); ok {
			out.BrowserPassword = pw
		}
	}
	out.Surfaces = p.extensionSurfacePasswords(ctx, *spec)
	return out, nil
}

// randomPassword generates a URL-safe password for opencode's basic auth
// when an admin doesn't supply one on create.
func randomPassword() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generating password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ErrNoBrowser means this instance doesn't have the browser capability
// enabled -- there's nothing for the dashboard's Browser tab to proxy.
var ErrNoBrowser = fmt.Errorf("this instance has no browser capability enabled")

// BrowserTarget is ResolveBrowserTarget's answer: which namespace the
// `browser` Service lives in (the Service name itself is always
// "browser" -- see charts/agenthive-instance/templates/
// browser-service.yaml), plus the web-UI credentials apiserver's proxy
// uses to log into the sidecar's own webauth on the admin's behalf --
// same "present already-valid credentials for them" idea as
// TerminalTarget.AuthHeader, except webauth is a login-page+cookie flow
// rather than Basic auth, so the proxy needs the raw credentials to
// perform that login itself (see apiserver/browser.go).
type BrowserTarget struct {
	ID           string
	InstanceName string
	Namespace    string
	Username     string
	Password     string
	Owner        string
}

// ResolveBrowserTarget looks up what's needed to proxy name's browser
// sidecar web UI. Returns ErrNoBrowser when the capability isn't enabled
// and ErrNotFound when no such instance exists -- both map to 4xx in
// apiserver, same convention as ResolveTerminalTarget.
func (p *Provisioner) ResolveBrowserTarget(ctx context.Context, id string) (BrowserTarget, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return BrowserTarget{}, ErrNotFound
	}
	if err != nil {
		return BrowserTarget{}, err
	}
	if !spec.BrowserEnabled {
		return BrowserTarget{}, ErrNoBrowser
	}
	pw, ok := p.existingBrowserPassword(ctx, spec.Namespace)
	if !ok {
		return BrowserTarget{}, fmt.Errorf("no browser-auth secret found for %q -- the instance may still be provisioning", id)
	}
	// Username is fixed to "admin" by the chart -- see browser-secret.yaml.
	return BrowserTarget{ID: spec.ID, InstanceName: spec.Name, Namespace: spec.Namespace, Username: "admin", Password: pw, Owner: spec.Owner}, nil
}

// ErrNoTerminal means this instance has no embedded terminal to proxy --
// Claude always has one (ttyd is its only UI); opencode only has one when
// OpencodeTerminalEnabled is set (see values.yaml's opencodeTerminal) --
// opencode's own web UI is a different kind of thing entirely (a full
// app, not a terminal), out of scope for TerminalTarget regardless.
var ErrNoTerminal = fmt.Errorf("this agent type has no embedded terminal")

// ErrNoSurface means this instance doesn't have the requested extension
// surface enabled or the surface definition has proxy:false.
var ErrNoSurface = fmt.Errorf("this instance has no such surface enabled")

// TerminalTarget is what apiserver's reverse-proxy handler needs to
// forward a browser's request for one instance's embedded terminal (see
// the dashboard's agent-picker-in-sidebar feature) to the real ttyd
// process -- which Service (by name, within Namespace) to reach, and the
// Basic-auth header to inject so the proxy can present already-valid
// credentials on the admin's behalf, the same way it never asks the
// admin to separately log into code-server or re-enter credentials for
// anything else AgentHive already generated. Namespace is the
// instance's StoredSpec.Namespace (hive-<id>), never its name.
type TerminalTarget struct {
	ID           string
	InstanceName string
	Namespace    string
	ServiceName  string
	AuthHeader   string
	Owner        string
}

// ResolveTerminalTarget looks up what's needed to proxy name's embedded
// terminal. Returns ErrNoTerminal if this instance's agent type/settings
// combination has no terminal to embed (see that var's doc comment), and
// ErrNotFound if no such instance exists at all -- apiserver maps both to
// a 4xx, never a 500, since they're both about the request being
// invalid, not the cluster side failing.
func (p *Provisioner) ResolveTerminalTarget(ctx context.Context, id string) (TerminalTarget, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return TerminalTarget{}, ErrNotFound
	}
	if err != nil {
		return TerminalTarget{}, err
	}

	// serviceName picks which of this release's two Services actually
	// has ttyd listening on its port 80 -- see
	// charts/agenthive-instance/templates/service.yaml (Claude's and
	// Codex's only Service IS its ttyd -- neither has a native web UI,
	// both wrap themselves in ttyd+tmux the same way, see their own
	// entrypoint scripts' tails) vs. opencode-terminal-service.yaml (a
	// dedicated Service, separate from the main agent one, which is
	// opencode's own web UI instead).
	var serviceName string
	switch {
	case isTerminalAgent(spec.AgentType):
		serviceName = spec.workloadName()
	case spec.OpencodeTerminalEnabled:
		serviceName = spec.terminalServiceName()
	default:
		return TerminalTarget{}, ErrNoTerminal
	}

	pw, ok := p.existingServerPassword(ctx, *spec)
	if !ok {
		return TerminalTarget{}, fmt.Errorf("no server-auth secret found for %q -- the instance may still be provisioning", id)
	}
	// "admin:" + the instance's own server password, same TTYD_CREDENTIAL
	// convention either way (see templates/secret.yaml) -- ttyd's Basic
	// auth doesn't care which agent type is running behind it.
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:"+pw))
	return TerminalTarget{ID: spec.ID, InstanceName: spec.Name, Namespace: spec.Namespace, ServiceName: serviceName, AuthHeader: auth, Owner: spec.Owner}, nil
}

// ResolveTerminalTargetByID resolves a terminal target from an instance ID.
func (p *Provisioner) ResolveTerminalTargetByID(ctx context.Context, id string) (TerminalTarget, error) {
	cr, err := p.store.GetCR(ctx, id)
	if err != nil {
		return TerminalTarget{}, err
	}
	spec := crToSpec(cr)
	if spec.Mode == "task" {
		out, err := p.store.GetByID(ctx, spec.ID)
		if err == nil {
			spec.TaskOutput = out.TaskOutput
		}
	}

	var serviceName string
	switch {
	case isTerminalAgent(spec.AgentType):
		serviceName = spec.workloadName()
	case spec.OpencodeTerminalEnabled:
		serviceName = spec.terminalServiceName()
	default:
		return TerminalTarget{}, ErrNoTerminal
	}

	pw, ok := p.existingServerPassword(ctx, spec)
	if !ok {
		return TerminalTarget{}, fmt.Errorf("no server-auth secret found for %q -- the instance may still be provisioning", id)
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:"+pw))
	return TerminalTarget{ID: spec.ID, InstanceName: spec.Name, Namespace: spec.Namespace, ServiceName: serviceName, AuthHeader: auth, Owner: spec.Owner}, nil
}

// ResolveWebUITargetByID resolves opencode's main web UI Service and generated Basic credentials.
func (p *Provisioner) ResolveWebUITargetByID(ctx context.Context, id string) (TerminalTarget, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return TerminalTarget{}, ErrNotFound
	}
	if err != nil {
		return TerminalTarget{}, err
	}
	adapter, adapterErr := p.AgentAdapter(ctx, spec.AgentType)
	if adapterErr != nil || adapter != "opencode" || spec.Mode == "task" {
		return TerminalTarget{}, ErrNotFound
	}
	pw, ok := p.existingServerPassword(ctx, *spec)
	if !ok {
		return TerminalTarget{}, fmt.Errorf("no server-auth secret found for %q -- the instance may still be provisioning", id)
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+pw))
	return TerminalTarget{ID: spec.ID, InstanceName: spec.Name, Namespace: spec.Namespace, ServiceName: spec.workloadName(), AuthHeader: auth, Owner: spec.Owner}, nil
}

// ResolveBrowserTargetByID resolves a browser target from an instance ID.
func (p *Provisioner) ResolveBrowserTargetByID(ctx context.Context, id string) (BrowserTarget, error) {
	cr, err := p.store.GetCR(ctx, id)
	if err != nil {
		return BrowserTarget{}, err
	}
	spec := crToSpec(cr)
	if spec.Mode == "task" {
		out, err := p.store.GetByID(ctx, spec.ID)
		if err == nil {
			spec.TaskOutput = out.TaskOutput
		}
	}
	if !spec.BrowserEnabled {
		return BrowserTarget{}, ErrNoBrowser
	}
	pw, ok := p.existingBrowserPassword(ctx, spec.Namespace)
	if !ok {
		return BrowserTarget{}, fmt.Errorf("no browser-auth secret found for %q -- the instance may still be provisioning", id)
	}
	return BrowserTarget{ID: spec.ID, InstanceName: spec.Name, Namespace: spec.Namespace, Username: "admin", Password: pw, Owner: spec.Owner}, nil
}

// extensionSecretName returns the deterministic Secret name for
// an extension's generated secrets, stored in the instance namespace.
func extensionSecretName(namespace, capID string) string {
	return namespace + "-" + capID + "-ext"
}

// GenerateExtensionSecrets generates the declared spec.secrets values
// for an extension capability and stores them in a per-instance Secret.
// Returns the map of secret name -> value. Values are stable across
// applies: if the Secret already exists, existing values are preserved.
func (p *Provisioner) GenerateExtensionSecrets(ctx context.Context, namespace, capID string, secrets []v1alpha1.SecretSpec) (map[string]string, error) {
	secretName := extensionSecretName(namespace, capID)
	existing, err := p.k8s.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("reading extension secret: %w", err)
	}
	if apierrors.IsNotFound(err) {
		existing = nil
	}

	result := make(map[string]string)
	if existing != nil {
		for _, s := range secrets {
			if v, ok := existing.Data[s.Name]; ok {
				result[s.Name] = string(v)
			}
		}
	}

	changed := false
	data := make(map[string]string)
	for _, s := range secrets {
		length := s.Length
		if length <= 0 {
			length = 32
		}
		if val, ok := result[s.Name]; ok {
			data[s.Name] = val
		} else {
			val := make([]byte, length)
			if _, err := rand.Read(val); err != nil {
				return nil, fmt.Errorf("generating secret %q: %w", s.Name, err)
			}
			result[s.Name] = base64.RawURLEncoding.EncodeToString(val)
			data[s.Name] = result[s.Name]
			changed = true
		}
	}

	if changed {
		// Convert string data to byte data for API compatibility.
		byteData := make(map[string][]byte, len(data))
		for k, v := range data {
			byteData[k] = []byte(v)
		}
		if existing != nil {
			if existing.Data == nil {
				existing.Data = make(map[string][]byte)
			}
			for k, v := range byteData {
				existing.Data[k] = v
			}
			_, err = p.k8s.CoreV1().Secrets(namespace).Update(ctx, existing, metav1.UpdateOptions{})
		} else {
			sec := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      secretName,
					Namespace: namespace,
					Labels:    map[string]string{managedByLabel: managedByValue, instanceIDLabel: instanceIDFromNamespace(namespace)},
				},
				Type: corev1.SecretTypeOpaque,
				Data: byteData,
			}
			_, err = p.k8s.CoreV1().Secrets(namespace).Create(ctx, sec, metav1.CreateOptions{})
		}
		if err != nil {
			return nil, fmt.Errorf("writing extension secret: %w", err)
		}
	}

	return result, nil
}

// GenerateExtensionSecretsWithPasswords generates secrets for an extension
// capability, including both auto-generated secrets and user-provided surface
// passwords. The surfacePasswords map is keyed by surface name and contains
// the password values to store. If a surface password is provided, it is
// stored as-is; if not, a random value is generated (for surfaces that need
// a password but the user didn't provide one).
func (p *Provisioner) GenerateExtensionSecretsWithPasswords(ctx context.Context, namespace, capID string, secrets []v1alpha1.SecretSpec, surfacePasswords map[string]map[string]string) (map[string]string, error) {
	secretName := extensionSecretName(namespace, capID)
	existing, err := p.k8s.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("reading extension secret: %w", err)
	}
	if apierrors.IsNotFound(err) {
		existing = nil
	}

	result := make(map[string]string)
	if existing != nil {
		for _, s := range secrets {
			if v, ok := existing.Data[s.Name]; ok {
				result[s.Name] = string(v)
			}
		}
	}

	changed := false
	data := make(map[string]string)
	for _, s := range secrets {
		// Check if this is a surface password.
		if surfacePasswords != nil {
			for surfaceKey, pw := range surfacePasswords[capID] {
				expectedName := "surface-" + surfaceKey + "-password"
				if s.Name == expectedName && pw != "" {
					result[s.Name] = pw
					data[s.Name] = pw
					changed = true
					continue
				}
			}
		}

		length := s.Length
		if length <= 0 {
			length = 32
		}
		if val, ok := result[s.Name]; ok {
			data[s.Name] = val
		} else {
			val := make([]byte, length)
			if _, err := rand.Read(val); err != nil {
				return nil, fmt.Errorf("generating secret %q: %w", s.Name, err)
			}
			result[s.Name] = base64.RawURLEncoding.EncodeToString(val)
			data[s.Name] = result[s.Name]
			changed = true
		}
	}

	if changed {
		byteData := make(map[string][]byte, len(data))
		for k, v := range data {
			byteData[k] = []byte(v)
		}
		if existing != nil {
			if existing.Data == nil {
				existing.Data = make(map[string][]byte)
			}
			for k, v := range byteData {
				existing.Data[k] = v
			}
			_, err = p.k8s.CoreV1().Secrets(namespace).Update(ctx, existing, metav1.UpdateOptions{})
		} else {
			sec := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      secretName,
					Namespace: namespace,
					Labels:    map[string]string{managedByLabel: managedByValue, instanceIDLabel: instanceIDFromNamespace(namespace)},
				},
				Type: corev1.SecretTypeOpaque,
				Data: byteData,
			}
			_, err = p.k8s.CoreV1().Secrets(namespace).Create(ctx, sec, metav1.CreateOptions{})
		}
		if err != nil {
			return nil, fmt.Errorf("writing extension secret: %w", err)
		}
	}

	return result, nil
}

// GetExtensionSecrets reads the generated secrets for an extension
// capability from the per-instance Secret. Returns nil if not found.
func (p *Provisioner) GetExtensionSecrets(ctx context.Context, namespace, capID string) (map[string]string, error) {
	secretName := extensionSecretName(namespace, capID)
	existing, err := p.k8s.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading extension secret: %w", err)
	}
	result := make(map[string]string)
	for k, v := range existing.Data {
		result[k] = string(v)
	}
	return result, nil
}
