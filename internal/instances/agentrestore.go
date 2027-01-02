package instances

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

// Restoring an agent from a backup file (#1077, docs/design/agent-backup.md
// "Restoring"): a preview from the start of the file, then the whole file,
// whose volumes are unpacked into new PVCs before the agent is installed.

const (
	agentRecordPrefix  = "objects/AgentInstance/"
	maxAgentRecordSize = 256 << 10
	// restorePreviewLimit is how much of the file a preview reads: the
	// manifest and the record are within its first 512 KiB.
	RestorePreviewLimit = 1 << 20
)

var (
	// ErrRestoreRefused: the file can't be restored on this install, or
	// the caller's choices don't allow it. Nothing has been changed.
	ErrRestoreRefused = errors.New("this backup can't be restored")
	// ErrRestorePlanChanged: the plan differs from the previewed one.
	ErrRestorePlanChanged = errors.New("the restore differs from the preview: preview the file again")
)

// AgentBackup is the start of an agent backup file: its manifest and the
// agent's settings.
type AgentBackup struct {
	Manifest archive.Manifest
	Spec     StoredSpec
}

// matchFollowedToolboxImage uses the immutable ID first. The saved name is a
// fallback for restores into an install whose catalog IDs differ.
func matchFollowedToolboxImage(spec StoredSpec, images []HarnessToolImage) *HarnessToolImage {
	for i := range images {
		if spec.FollowedToolboxImageID != "" && images[i].ID == spec.FollowedToolboxImageID {
			return &images[i]
		}
	}
	for i := range images {
		if spec.FollowedToolboxImageName != "" && images[i].Name == spec.FollowedToolboxImageName {
			return &images[i]
		}
	}
	return nil
}

// ReadAgentBackup reads the record that follows the manifest. r is then
// at the first volume entry.
func ReadAgentBackup(r *archive.Reader) (*AgentBackup, error) {
	m := r.Manifest()
	if m.Kind != archive.KindAgent || m.Agent == nil || m.Agent.ID == "" {
		return nil, fmt.Errorf("%w: it isn't a backup of an agent", ErrRestoreRefused)
	}
	hdr, err := r.Next()
	if err != nil {
		return nil, fmt.Errorf("reading the agent's settings: %w", err)
	}
	if hdr.Name != agentRecordPrefix+m.Agent.ID+".json" || hdr.Typeflag != tar.TypeReg || hdr.Size > maxAgentRecordSize {
		return nil, fmt.Errorf("%w: the agent's settings don't follow the manifest", archive.ErrNotAnArchive)
	}
	raw, err := io.ReadAll(io.LimitReader(r, maxAgentRecordSize+1))
	if err != nil {
		return nil, fmt.Errorf("reading the agent's settings: %w", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%w: the agent's settings aren't valid JSON", archive.ErrNotAnArchive)
	}
	cr, err := fromUnstructured(&unstructured.Unstructured{Object: obj})
	if err != nil || cr.Kind != "AgentInstance" {
		return nil, fmt.Errorf("%w: the agent's settings aren't an AgentInstance", archive.ErrNotAnArchive)
	}
	return &AgentBackup{Manifest: m, Spec: crToSpec(cr)}, nil
}

// AgentRestoreOptions are the caller's choices for a restore.
type AgentRestoreOptions struct {
	// Name of the new agent; empty keeps the name in the file.
	Name string `json:"name,omitempty"`
	// Credentials maps a credential ID in the file to its replacement on
	// this install, or to "" to leave it out.
	Credentials map[string]string `json:"credentials,omitempty"`
}

// AgentRestorePlan is what a restore will do, shown by the preview. Its
// checksum binds the restore to it.
type AgentRestorePlan struct {
	Agent            archive.AgentRef `json:"agent"`
	CreatedAt        time.Time        `json:"createdAt"`
	AgentHiveVersion string           `json:"agentHiveVersion,omitempty"`
	// Name is the new agent's name, and NameAvailable whether it's free.
	Name          string `json:"name"`
	NameAvailable bool   `json:"nameAvailable"`
	// NameError says why the name can't be used.
	NameError string `json:"nameError,omitempty"`
	// nameErr is NameError's error, so a taken name answers like a create.
	nameErr error
	Volumes []AgentRestoreVolume     `json:"volumes"`
	LeftOut []string                 `json:"leftOut"`
	Creds   []AgentRestoreCredential `json:"credentials"`
	// Unresolved: a credential that can't be attached has no choice yet.
	Unresolved          bool     `json:"unresolved"`
	LeftOutCapabilities []string `json:"leftOutCapabilities"`
	Warnings            []string `json:"warnings"`
	Checksum            string   `json:"checksum"`
}

// AgentRestoreVolume is one volume in the file.
type AgentRestoreVolume struct {
	Role      string `json:"role"`
	UsedBytes int64  `json:"usedBytes"`
	// Size is the volume's size when it was backed up, and RestoreSize
	// the size it gets: raised when the data wouldn't fit.
	Size        string `json:"size,omitempty"`
	RestoreSize string `json:"restoreSize"`
	Raised      bool   `json:"raised,omitempty"`
	// Restored is false for a volume this restore leaves out.
	Restored bool `json:"restored"`
}

// AgentRestoreCredential is a credential the agent refers to.
type AgentRestoreCredential struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Kind string `json:"kind"`
	// Available: the caller can attach it on this install.
	Available bool `json:"available"`
	// Replacement is the chosen credential's ID, and LeftOut set when the
	// caller leaves it out.
	Replacement string `json:"replacement,omitempty"`
	LeftOut     bool   `json:"leftOut,omitempty"`
}

// restorableRoles are the volumes an agent can get from a backup file.
var restorableRoles = map[string]bool{"config": true, "data": true, "workspace": true, "code-server-data": true}

// PlanAgentRestore checks a file against this install and the caller's
// choices, and changes nothing.
func (p *Provisioner) PlanAgentRestore(ctx context.Context, b *AgentBackup, opts AgentRestoreOptions) (*AgentRestorePlan, error) {
	spec := b.Spec
	m := b.Manifest
	if firstNonEmpty(spec.Mode, "persistent") != "persistent" {
		return nil, fmt.Errorf("%w: task agents aren't restored from files", ErrRestoreRefused)
	}
	agentType, err := resolveAgentType(string(spec.AgentType))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRestoreRefused, err)
	}
	if err := p.validateAgentDefinition(ctx, agentType); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRestoreRefused, err)
	}
	plan := &AgentRestorePlan{
		Agent: *m.Agent, CreatedAt: m.CreatedAt, AgentHiveVersion: m.AgentHiveVersion,
		Name:    firstNonEmpty(opts.Name, spec.Name),
		Volumes: []AgentRestoreVolume{}, LeftOut: append([]string{}, m.LeftOut...),
		Creds: []AgentRestoreCredential{}, LeftOutCapabilities: []string{}, Warnings: []string{},
	}
	if err := p.checkNameAvailable(ctx, plan.Name); err != nil {
		plan.NameError = err.Error()
		plan.nameErr = err
	} else {
		plan.NameAvailable = true
	}
	for _, role := range BackupVolumeRoles {
		info, ok := m.Volumes[role]
		if !ok {
			continue
		}
		v := AgentRestoreVolume{Role: role, UsedBytes: info.UsedBytes, Size: info.Size, Restored: restorableRoles[role]}
		v.RestoreSize, v.Raised = restoreSize(firstNonEmpty(info.Size, specVolumeSize(spec, role)), info.UsedBytes)
		if !v.Restored {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("The %s volume is in the file but isn't restored yet: the new agent starts with it empty.", role))
		}
		if v.Raised && v.Restored {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("The %s volume's data (%s) doesn't fit in %s: it gets %s.", role, humanBytes(v.UsedBytes), info.Size, v.RestoreSize))
		}
		plan.Volumes = append(plan.Volumes, v)
	}
	if err := p.planRestoreCredentials(ctx, spec, opts, plan); err != nil {
		return nil, err
	}
	extensions := p.loadExtensionEntries(ctx)
	for _, id := range sortedKeys(spec.Capabilities) {
		if findCapabilityInfo(id, extensions) == nil {
			plan.LeftOutCapabilities = append(plan.LeftOutCapabilities, id)
		}
	}
	if spec.ParentID != "" {
		plan.Warnings = append(plan.Warnings, "The agent was a child of another agent: it's restored without its parent.")
	}
	if spec.WebhookID != "" {
		plan.Warnings = append(plan.Warnings, "The agent was created by a webhook: it's restored without the webhook link.")
	}
	plan.Checksum = planChecksum(plan)
	return plan, nil
}

// planChecksum is the SHA-256 of the plan without its checksum.
func planChecksum(plan *AgentRestorePlan) string {
	c := *plan
	c.Checksum = ""
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func specVolumeSize(spec StoredSpec, role string) string {
	switch role {
	case "config":
		return spec.StorageConfigSize
	case "data":
		return spec.StorageDataSize
	case "workspace":
		return spec.StorageWorkspaceSize
	}
	return ""
}

// restoreSize is size, or a whole number of GiB with a quarter to spare
// when the data doesn't fit in size.
func restoreSize(size string, used int64) (string, bool) {
	q, err := resource.ParseQuantity(size)
	if err == nil && q.Value() >= used+used/4 {
		return q.String(), false
	}
	gib := int64(math.Ceil(float64(used+used/4) / float64(1<<30)))
	if gib < 1 {
		gib = 1
	}
	raised := fmt.Sprintf("%dGi", gib)
	if err == nil && q.Value() >= gib<<30 {
		return q.String(), false
	}
	return raised, true
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%d KiB", (n+1023)/1024)
	}
}

// planRestoreCredentials lists the agent's credentials, whether the caller
// can attach each on this install, and the caller's choice for those it
// can't.
func (p *Provisioner) planRestoreCredentials(ctx context.Context, spec StoredSpec, opts AgentRestoreOptions, plan *AgentRestorePlan) error {
	type ref struct{ id, name, kind string }
	var refs []ref
	if spec.SSHCredentialID != "" {
		refs = append(refs, ref{spec.SSHCredentialID, spec.SSHCredentialName, "ssh"})
	}
	for i, id := range spec.EnvCredentialIDs {
		refs = append(refs, ref{id, indexOr(spec.EnvCredentialNames, i), "env"})
	}
	for i, id := range spec.FileCredentialIDs {
		refs = append(refs, ref{id, indexOr(spec.FileCredentialNames, i), "file"})
	}
	registryIDs, _, err := registryCredentialIDsFromCapabilities(spec.Capabilities)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRestoreRefused, err)
	}
	for i, id := range registryIDs {
		refs = append(refs, ref{id, indexOr(spec.DockerConfigCredentialNames, i), "registry"})
	}
	reader, _ := p.creds.(CredentialMetadataReader)
	var accessible []string
	if reader != nil {
		if accessible, err = reader.AccessibleCredentialIDs(ctx, effectiveOwner(ActorFrom(ctx))); err != nil {
			return err
		}
	}
	usable := func(id, kind string) (CredentialMetadata, bool, error) {
		if reader == nil || id == "" || !containsString(accessible, id) {
			return CredentialMetadata{}, false, nil
		}
		meta, found, err := reader.CredentialByID(ctx, id)
		if err != nil {
			return meta, false, err
		}
		return meta, found && meta.Kind == kind && !meta.NeedsValue, nil
	}
	seen := map[string]bool{}
	for _, r := range refs {
		if seen[r.id] {
			continue
		}
		seen[r.id] = true
		meta, ok, err := usable(r.id, r.kind)
		if err != nil {
			return err
		}
		c := AgentRestoreCredential{ID: r.id, Name: firstNonEmpty(meta.Name, r.name), Kind: r.kind, Available: ok}
		if choice, chosen := opts.Credentials[r.id]; chosen && !ok {
			if choice == "" {
				c.LeftOut = true
			} else if _, ok, err := usable(choice, r.kind); err != nil {
				return err
			} else if !ok {
				return fmt.Errorf("%w: the replacement for %s credential %q can't be attached: choose another one", ErrRestoreRefused, r.kind, c.Name)
			} else {
				c.Replacement = choice
			}
		}
		if !c.Available && !c.LeftOut && c.Replacement == "" {
			plan.Unresolved = true
		}
		plan.Creds = append(plan.Creds, c)
	}
	return nil
}

func indexOr(values []string, i int) string {
	if i < len(values) {
		return values[i]
	}
	return ""
}

// restoreCreateRequest turns req, the file's settings as a create request,
// into the plan's agent: its name, credentials, capabilities and volume
// sizes.
func restoreCreateRequest(req CreateRequest, plan *AgentRestorePlan) (CreateRequest, error) {
	req.Name = plan.Name
	req.ParentID = ""
	req.SkipEgressProxyPreferenceValidation = true
	req.RestoreConfigFrom, req.RestoreConfigFromID = "", ""
	// A failed restore deletes the agent; a backup never has protection.
	req.DeletionProtection = false
	swap := map[string]string{}
	drop := map[string]bool{}
	for _, c := range plan.Creds {
		switch {
		case c.LeftOut:
			drop[c.ID] = true
		case c.Replacement != "":
			swap[c.ID] = c.Replacement
		}
	}
	mapIDs := func(ids []string) []string {
		out := []string{}
		for _, id := range ids {
			if drop[id] {
				continue
			}
			out = append(out, firstNonEmpty(swap[id], id))
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	if drop[req.SSHCredentialID] {
		req.SSHCredentialID = ""
	} else if r := swap[req.SSHCredentialID]; r != "" {
		req.SSHCredentialID = r
	}
	req.SSHCredentialName = ""
	req.EnvCredentialIDs, req.EnvCredentialNames = mapIDs(req.EnvCredentialIDs), nil
	req.FileCredentialIDs, req.FileCredentialNames = mapIDs(req.FileCredentialIDs), nil
	req.DockerConfigCredentialNames = nil
	for _, id := range plan.LeftOutCapabilities {
		delete(req.Capabilities, id)
	}
	if registryIDs, ok, err := registryCredentialIDsFromCapabilities(req.Capabilities); err != nil {
		return req, err
	} else if ok {
		if err := setRegistryCredentialIDs(req.Capabilities, mapIDs(registryIDs)); err != nil {
			return req, err
		}
	}
	for _, v := range plan.Volumes {
		switch v.Role {
		case "config":
			req.StorageConfigSize = v.RestoreSize
		case "data":
			req.StorageDataSize = v.RestoreSize
		case "workspace":
			req.StorageWorkspaceSize = v.RestoreSize
		}
	}
	return req, nil
}

// checkRestorePlan refuses a plan the restore can't go ahead with.
func checkRestorePlan(plan *AgentRestorePlan, checksum string) error {
	if checksum == "" || checksum != plan.Checksum {
		return ErrRestorePlanChanged
	}
	if !plan.NameAvailable {
		if plan.nameErr != nil {
			return fmt.Errorf("%w: %w", ErrRestoreRefused, plan.nameErr)
		}
		return fmt.Errorf("%w: %s", ErrRestoreRefused, strings.TrimSpace(plan.NameError))
	}
	if plan.Unresolved {
		return fmt.Errorf("%w: choose a replacement for each credential that can't be attached, or leave it out", ErrRestoreRefused)
	}
	return nil
}
