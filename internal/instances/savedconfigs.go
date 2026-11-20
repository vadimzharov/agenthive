package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

// SavedConfig is the metadata AgentHive keeps for one saved config
// tarball (see SaveConfig in configsave.go). Name is independent of the
// instance it was saved from (an admin picks it at save time, defaulting
// to the source instance's own name in the UI) so one saved config can be
// restored into more than one future instance, or kept around under a name
// that outlives the instance it came from.
type SavedConfig struct {
	Name           string    `json:"name"`
	AgentType      AgentType `json:"agentType"`
	SourceInstance string    `json:"sourceInstance"`
	SizeBytes      int64     `json:"sizeBytes"`
	SavedAt        time.Time `json:"savedAt"`
	// SavedBy is the actor who saved this config (issue #223).
	SavedBy string `json:"savedBy,omitempty"`
}

// SavedConfigStore persists saved config tarballs as plain files on a
// local directory -- meant to be a PVC mounted into AgentHive's own
// Deployment (see charts/agenthive/templates/deployment.yaml and
// pvc.yaml), not AgentHive's ConfigMap-backed Store (store.go): a
// session history tarball can run well past etcd's ~1MiB object limit,
// which ConfigMaps/Secrets are not a fit for. Each saved config is two
// files, "<name>.tar.gz" and "<name>.json" (the SavedConfig metadata) --
// kept separate like credentials.Manager's ConfigMap+Secret pair, so
// List (which only needs the small metadata file) never has to read a
// potentially-large tarball just to show a name in a table.
type SavedConfigStore struct {
	dir string
}

func NewSavedConfigStore(dir string) *SavedConfigStore {
	return &SavedConfigStore{dir: dir}
}

var ErrSavedConfigNotFound = fmt.Errorf("saved config not found")
var ErrSavedConfigAlreadyExists = fmt.Errorf("a saved config with that name already exists")

// validateSavedConfigName applies the same DNS-1123-label shape
// ValidateName enforces for instance names -- not because a saved
// config's name is ever used as a Kubernetes object name, but because it
// becomes a literal path element (tarPath/metaPath below) and this is a
// simple, already-trusted way to rule out "..", "/", and anything else
// that could escape dir.
func validateSavedConfigName(name string) error {
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid saved config name %q: %s", name, joinErrs(errs))
	}
	return nil
}

func joinErrs(errs []string) string {
	out := errs[0]
	for _, e := range errs[1:] {
		out += "; " + e
	}
	return out
}

func (s *SavedConfigStore) tarPath(name string) string  { return filepath.Join(s.dir, name+".tar.gz") }
func (s *SavedConfigStore) metaPath(name string) string { return filepath.Join(s.dir, name+".json") }

// List returns every saved config's metadata, sorted by name. Always a
// non-nil slice, even when empty -- same convention as every other list
// endpoint in this codebase (e.g. credentials.Manager.List,
// Provisioner.List): a nil slice encodes as JSON `null`, not `[]`, which
// breaks a caller (Go or the web UI) that calls .filter()/range over the
// decoded response without first guarding against null -- confirmed live
// against the actual UI (InstanceDialog's saved-config picker crashed on
// exactly this before this fix).
func (s *SavedConfigStore) List(ctx context.Context) ([]SavedConfig, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SavedConfig{}, nil
		}
		return nil, fmt.Errorf("reading saved-configs directory: %w", err)
	}

	out := []SavedConfig{}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		name := e.Name()[:len(e.Name())-len(".json")]
		cfg, err := s.readMeta(name)
		if err != nil {
			continue // a corrupt record shouldn't take the whole list down
		}
		out = append(out, *cfg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *SavedConfigStore) readMeta(name string) (*SavedConfig, error) {
	data, err := os.ReadFile(s.metaPath(name))
	if err != nil {
		return nil, err
	}
	var cfg SavedConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (s *SavedConfigStore) Get(ctx context.Context, name string) (*SavedConfig, error) {
	cfg, err := s.readMeta(name)
	if os.IsNotExist(err) {
		return nil, ErrSavedConfigNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading saved config metadata: %w", err)
	}
	return cfg, nil
}

// Save streams tarball (as produced by `tar czf -` inside the source
// instance's container -- see Provisioner.SaveConfig) to disk under name,
// then writes its metadata. The tarball is written to a temp file and
// renamed into place only once the stream completes successfully, so a
// client that disconnects or errs partway through an exec never leaves a
// half-written tarball visible to List/Get -- os.Rename within the same
// directory is atomic on every filesystem this is expected to run on.
func (s *SavedConfigStore) Save(ctx context.Context, name string, agentType AgentType, sourceInstance string, tarball io.Reader) (*SavedConfig, error) {
	if err := validateSavedConfigName(name); err != nil {
		return nil, err
	}
	if _, err := s.Get(ctx, name); err == nil {
		return nil, ErrSavedConfigAlreadyExists
	} else if err != ErrSavedConfigNotFound {
		return nil, err
	}

	tmpPath, size, err := s.writeTempTarball(name, tarball)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmpPath) // no-op once the rename below succeeds

	cfg := SavedConfig{Name: name, AgentType: agentType, SourceInstance: sourceInstance, SizeBytes: size, SavedAt: time.Now()}
	if a := ActorFrom(ctx); a != "" {
		cfg.SavedBy = a
	}
	metaData, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encoding metadata: %w", err)
	}
	if err := os.Rename(tmpPath, s.tarPath(name)); err != nil {
		return nil, fmt.Errorf("finalizing tarball: %w", err)
	}
	if err := os.WriteFile(s.metaPath(name), metaData, 0o644); err != nil {
		// Best-effort cleanup so a failed metadata write doesn't leave an
		// orphaned tarball with no corresponding list entry.
		_ = os.Remove(s.tarPath(name))
		return nil, fmt.Errorf("writing metadata: %w", err)
	}
	return &cfg, nil
}

// Overwrite replaces an existing saved config's tarball in place --
// the config editor's "Save changes" (configeditor.go), the one path
// that writes back under a name that already exists. AgentType and
// SourceInstance carry over from the existing metadata; only SizeBytes
// and SavedAt change. Same temp-file-then-rename shape as Save, and the
// metadata is renamed into place too, so a reader never sees a new
// tarball paired with half-written metadata.
func (s *SavedConfigStore) Overwrite(ctx context.Context, name string, tarball io.Reader) (*SavedConfig, error) {
	existing, err := s.Get(ctx, name)
	if err != nil {
		return nil, err
	}

	tmpPath, size, err := s.writeTempTarball(name, tarball)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmpPath) // no-op once the rename below succeeds

	cfg := *existing
	cfg.SizeBytes = size
	cfg.SavedAt = time.Now()
	if a := ActorFrom(ctx); a != "" {
		cfg.SavedBy = a
	}
	metaData, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encoding metadata: %w", err)
	}
	metaTmp, err := os.CreateTemp(s.dir, name+".json.tmp-*")
	if err != nil {
		return nil, fmt.Errorf("creating temp metadata file: %w", err)
	}
	metaTmpPath := metaTmp.Name()
	defer os.Remove(metaTmpPath)
	_, err = metaTmp.Write(metaData)
	closeErr := metaTmp.Close()
	if err != nil {
		return nil, fmt.Errorf("writing metadata: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("writing metadata: %w", closeErr)
	}

	if err := os.Rename(tmpPath, s.tarPath(name)); err != nil {
		return nil, fmt.Errorf("finalizing tarball: %w", err)
	}
	if err := os.Rename(metaTmpPath, s.metaPath(name)); err != nil {
		return nil, fmt.Errorf("finalizing metadata: %w", err)
	}
	return &cfg, nil
}

// writeTempTarball streams tarball into a temp file next to name's
// final path and returns that temp path for the caller to rename into
// place (and to os.Remove on every other path out). An empty stream is
// an error: `tar czf -` always emits a gzip header even for an empty
// directory, so zero bytes means the exec never produced anything.
func (s *SavedConfigStore) writeTempTarball(name string, tarball io.Reader) (string, int64, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", 0, fmt.Errorf("creating saved-configs directory: %w", err)
	}

	tmp, err := os.CreateTemp(s.dir, name+".tar.gz.tmp-*")
	if err != nil {
		return "", 0, fmt.Errorf("creating temp file: %w", err)
	}
	tmpPath := tmp.Name()

	size, err := io.Copy(tmp, tarball)
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("writing tarball: %w", err)
	}
	if size == 0 {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("saved config tarball is empty -- the source config directory may not exist")
	}
	return tmpPath, size, nil
}

// Open returns a reader over a saved config's tarball, for
// Provisioner.restoreConfig to stream as exec stdin into the new
// instance's helper pod. The caller must Close it.
func (s *SavedConfigStore) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	f, err := os.Open(s.tarPath(name))
	if os.IsNotExist(err) {
		return nil, ErrSavedConfigNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("opening saved config tarball: %w", err)
	}
	return f, nil
}

func (s *SavedConfigStore) Delete(ctx context.Context, name string) error {
	if _, err := s.Get(ctx, name); err != nil {
		return err
	}
	if err := os.Remove(s.tarPath(name)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("deleting tarball: %w", err)
	}
	if err := os.Remove(s.metaPath(name)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("deleting metadata: %w", err)
	}
	return nil
}
