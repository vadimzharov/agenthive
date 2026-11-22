package instances

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

// SavedConfig is the metadata AgentHive keeps for one saved config
// tarball (see SaveConfig in configsave.go). Name is independent of the
// instance it was saved from (an admin picks it at save time, defaulting
// to the source instance's own name in the UI) so one saved config can be
// restored into more than one future instance, or kept around under a name
// that outlives the instance it came from.
//
// ID is a stable 12-char base32 identifier. Owner is the subject who
// saved this config (or "none:" for legacy configs). Saved configs are
// personal only: no sharing.
type SavedConfig struct {
	Name           string    `json:"name"`
	ID             string    `json:"id,omitempty"`
	Owner          string    `json:"owner,omitempty"`
	AgentType      AgentType `json:"agentType"`
	SourceInstance string    `json:"sourceInstance"`
	SizeBytes      int64     `json:"sizeBytes"`
	SavedAt        time.Time `json:"savedAt"`
	// SavedBy is the actor who saved this config (issue #223).
	SavedBy string `json:"savedBy,omitempty"`
}

const savedConfigIDAlphabet = "bcdfghjklmnpqrstvwxz2456789"
const savedConfigIDLength = 12

func newSavedConfigID() (string, error) {
	max := big.NewInt(int64(len(savedConfigIDAlphabet)))
	buf := make([]byte, savedConfigIDLength)
	for i := range buf {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generating saved config ID: %w", err)
		}
		buf[i] = savedConfigIDAlphabet[n.Int64()]
	}
	return string(buf), nil
}

func isSavedConfigID(s string) bool {
	if len(s) != savedConfigIDLength {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune(savedConfigIDAlphabet, r) {
			return false
		}
	}
	return true
}

// SavedConfigStore persists saved config tarballs as plain files on a
// local directory -- meant to be a PVC mounted into AgentHive's own
// Deployment (see charts/agenthive/templates/deployment.yaml and
// pvc.yaml), not AgentHive's ConfigMap-backed Store (store.go): a
// session history tarball can run well past etcd's ~1MiB object limit,
// which ConfigMaps/Secrets are not a fit for. Each saved config is two
// files. Legacy configs use "<name>.tar.gz" and "<name>.json". New
// configs use "<id>.tar.gz" and "<id>.json" (the SavedConfig metadata
// JSON contains both id and name). List reads all .json files and uses
// the id field to locate the tarball.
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

func (s *SavedConfigStore) tarPathByID(id string) string  { return filepath.Join(s.dir, id+".tar.gz") }
func (s *SavedConfigStore) metaPathByID(id string) string { return filepath.Join(s.dir, id+".json") }
func (s *SavedConfigStore) tarPathByName(name string) string {
	return filepath.Join(s.dir, name+".tar.gz")
}
func (s *SavedConfigStore) metaPathByName(name string) string {
	return filepath.Join(s.dir, name+".json")
}

// filePaths returns where cfg's tarball and metadata actually live. Configs
// saved since #227 use <id>.*; pre-#227 configs keep their <name>.* files
// even after the startup migration gives them an ID (legacy code still
// reads <name>.json), so an ID alone doesn't say which naming applies --
// only the presence of <id>.json does.
func (s *SavedConfigStore) filePaths(cfg *SavedConfig) (tarPath, metaPath string) {
	if cfg.ID != "" {
		if _, err := os.Stat(s.metaPathByID(cfg.ID)); err == nil {
			return s.tarPathByID(cfg.ID), s.metaPathByID(cfg.ID)
		}
	}
	return s.tarPathByName(cfg.Name), s.metaPathByName(cfg.Name)
}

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
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		filename := e.Name()[:len(e.Name())-len(".json")]
		var cfg *SavedConfig
		var err error
		if isSavedConfigID(filename) {
			cfg, err = s.readMetaByID(filename)
		} else {
			cfg, err = s.readMetaByName(filename)
		}
		if err != nil {
			continue // a corrupt record shouldn't take the whole list down
		}
		// Deduplicate: a migrated legacy config has both <name>.json and <id>.json
		if cfg.ID != "" && seen[cfg.ID] {
			continue
		}
		seen[cfg.ID] = true
		out = append(out, *cfg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *SavedConfigStore) readMetaByName(name string) (*SavedConfig, error) {
	data, err := os.ReadFile(s.metaPathByName(name))
	if err != nil {
		return nil, err
	}
	var cfg SavedConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (s *SavedConfigStore) readMetaByID(id string) (*SavedConfig, error) {
	data, err := os.ReadFile(s.metaPathByID(id))
	if err != nil {
		return nil, err
	}
	var cfg SavedConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// GetByName retrieves a saved config by name (legacy path).
func (s *SavedConfigStore) GetByName(ctx context.Context, name string) (*SavedConfig, error) {
	cfg, err := s.readMetaByName(name)
	if os.IsNotExist(err) {
		return nil, ErrSavedConfigNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading saved config metadata: %w", err)
	}
	return cfg, nil
}

// GetByID retrieves a saved config by ID. For legacy configs without an
// ID, falls back to looking up by name (the name may match the filename).
func (s *SavedConfigStore) GetByID(ctx context.Context, id string) (*SavedConfig, error) {
	if isSavedConfigID(id) {
		cfg, err := s.readMetaByID(id)
		if err == nil {
			return cfg, nil
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("reading saved config metadata: %w", err)
		}
	}
	// Fallback: search all configs for matching ID (legacy config that was migrated)
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, cfg := range list {
		if cfg.ID == id {
			return &cfg, nil
		}
	}
	return nil, ErrSavedConfigNotFound
}

// GetByNameOrID tries ID first, then name. Used by the resolver.
func (s *SavedConfigStore) GetByNameOrID(ctx context.Context, nameOrID string) (*SavedConfig, error) {
	if isSavedConfigID(nameOrID) {
		return s.GetByID(ctx, nameOrID)
	}
	return s.GetByName(ctx, nameOrID)
}

// Get is the legacy name-based getter, kept for callers that pass a
// filename-derived name (the edit session code paths).
func (s *SavedConfigStore) Get(ctx context.Context, name string) (*SavedConfig, error) {
	return s.GetByName(ctx, name)
}

// Delete is the legacy name-based deleter, kept for callers that pass a
// filename-derived name.
func (s *SavedConfigStore) Delete(ctx context.Context, name string) error {
	return s.DeleteByID(ctx, name)
}

// Save streams tarball (as produced by `tar czf -` inside the source
// instance's container -- see Provisioner.SaveConfig) to disk under a
// generated ID, then writes its metadata. Files are named <id>.tar.gz
// and <id>.json. The tarball is written to a temp file and renamed into
// place only once the stream completes successfully, so a client that
// disconnects or errs partway through an exec never leaves a half-written
// tarball visible to List/Get -- os.Rename within the same directory is
// atomic on every filesystem this is expected to run on.
func (s *SavedConfigStore) Save(ctx context.Context, name string, agentType AgentType, sourceInstance, owner string, tarball io.Reader) (*SavedConfig, error) {
	if err := validateSavedConfigName(name); err != nil {
		return nil, err
	}
	id, err := newSavedConfigID()
	if err != nil {
		return nil, err
	}
	if existing, err := s.GetByName(ctx, name); err == nil && existing.Owner == effectiveOwner(owner) {
		return nil, ErrSavedConfigAlreadyExists
	} else if err != nil && err != ErrSavedConfigNotFound {
		return nil, err
	}
	// Also check ID-based configs (GetByName only reads legacy <name>.json).
	all, err := s.List(ctx)
	if err == nil {
		effective := effectiveOwner(owner)
		for _, cfg := range all {
			if cfg.Name == name && cfg.Owner == effective {
				return nil, ErrSavedConfigAlreadyExists
			}
		}
	}

	tmpPath, size, err := s.writeTempTarball(id, tarball)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmpPath) // no-op once the rename below succeeds

	cfg := SavedConfig{
		Name:           name,
		ID:             id,
		Owner:          effectiveOwner(owner),
		AgentType:      agentType,
		SourceInstance: sourceInstance,
		SizeBytes:      size,
		SavedAt:        time.Now(),
	}
	if a := ActorFrom(ctx); a != "" {
		cfg.SavedBy = a
	}
	metaData, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encoding metadata: %w", err)
	}
	if err := os.Rename(tmpPath, s.tarPathByID(id)); err != nil {
		return nil, fmt.Errorf("finalizing tarball: %w", err)
	}
	if err := os.WriteFile(s.metaPathByID(id), metaData, 0o644); err != nil {
		// Best-effort cleanup so a failed metadata write doesn't leave an
		// orphaned tarball with no corresponding list entry.
		_ = os.Remove(s.tarPathByID(id))
		return nil, fmt.Errorf("writing metadata: %w", err)
	}
	return &cfg, nil
}

// Overwrite replaces an existing saved config's tarball in place --
// the config editor's "Save changes" (configeditor.go), the one path
// that writes back under an ID that already exists. AgentType and
// SourceInstance carry over from the existing metadata; only SizeBytes
// and SavedAt change. Same temp-file-then-rename shape as Save, and the
// metadata is renamed into place too, so a reader never sees a new
// tarball paired with half-written metadata.
func (s *SavedConfigStore) Overwrite(ctx context.Context, id string, tarball io.Reader) (*SavedConfig, error) {
	existing, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	// Determine the storage key (ID for new configs, name for legacy).
	storageKey := id
	if existing.ID == "" {
		storageKey = existing.Name
	}

	tmpPath, size, err := s.writeTempTarball(storageKey, tarball)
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
	metaTmp, err := os.CreateTemp(s.dir, storageKey+".json.tmp-*")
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

	tarDest, metaDest := s.filePaths(existing)

	if err := os.Rename(tmpPath, tarDest); err != nil {
		return nil, fmt.Errorf("finalizing tarball: %w", err)
	}
	if err := os.Rename(metaTmpPath, metaDest); err != nil {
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
func (s *SavedConfigStore) Open(ctx context.Context, id string) (io.ReadCloser, error) {
	cfg, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	tarPath, _ := s.filePaths(cfg)
	f, err := os.Open(tarPath)
	if os.IsNotExist(err) {
		return nil, ErrSavedConfigNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("opening saved config tarball: %w", err)
	}
	return f, nil
}

// DeleteByID removes a saved config by ID.
func (s *SavedConfigStore) DeleteByID(ctx context.Context, id string) error {
	cfg, err := s.GetByID(ctx, id)
	if err != nil {
		return err
	}
	tarPath, metaPath := s.filePaths(cfg)
	if err := os.Remove(tarPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("deleting tarball: %w", err)
	}
	if err := os.Remove(metaPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("deleting metadata: %w", err)
	}
	return nil
}

// RekeyOwner moves every saved config owned by from to to (issue #275).
// Only the metadata JSON changes; the tarballs stay where they are. A
// config migrated from before IDs can have two metadata files
// (<name>.json and <id>.json), so every file carrying its ID is
// rewritten. It returns the configs that move (or would, with dryRun)
// and the names that clash with one to already owns; on any clash
// nothing is written.
func (s *SavedConfigStore) RekeyOwner(ctx context.Context, from, to string, dryRun bool) ([]SavedConfig, []string, error) {
	from, to = effectiveOwner(from), effectiveOwner(to)
	all, err := s.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	taken := map[string]bool{}
	for _, c := range all {
		if effectiveOwner(c.Owner) == to {
			taken[c.Name] = true
		}
	}
	var moving []SavedConfig
	var conflicts []string
	for _, c := range all {
		if effectiveOwner(c.Owner) != from {
			continue
		}
		if taken[c.Name] {
			conflicts = append(conflicts, c.Name)
			continue
		}
		moving = append(moving, c)
	}
	if dryRun || len(conflicts) > 0 {
		return moving, conflicts, nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("reading saved-configs directory: %w", err)
	}
	moved := make([]SavedConfig, 0, len(moving))
	for _, c := range moving {
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
				continue
			}
			path := filepath.Join(s.dir, e.Name())
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var meta SavedConfig
			if json.Unmarshal(raw, &meta) != nil || meta.ID != c.ID {
				continue
			}
			meta.Owner = to
			if err := writeFileAtomic(s.dir, path, meta); err != nil {
				return moved, nil, fmt.Errorf("moving saved config %q: %w", c.Name, err)
			}
		}
		c.Owner = to
		moved = append(moved, c)
	}
	return moved, nil, nil
}

// writeFileAtomic writes v as JSON to path via a temp file in dir and a
// rename, so a reader never sees a half-written metadata file.
func writeFileAtomic(dir, path string, v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once the rename succeeds
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// Migrate iterates over all .json files in the store directory and adds
// id and owner: "none:" to any that don't have them. Per-file errors are
// logged and skipped, never fatal. Idempotent: running twice is safe.
func (s *SavedConfigStore) Migrate(ctx context.Context) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("reading saved-configs directory: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		filename := e.Name()[:len(e.Name())-len(".json")]
		if isSavedConfigID(filename) {
			continue // already ID-based
		}
		if err := s.migrateOne(ctx, filename); err != nil {
			log.Printf("migrating saved config %q: %v (skipping)", filename, err)
		}
	}
	return nil
}

func (s *SavedConfigStore) migrateOne(ctx context.Context, name string) error {
	data, err := os.ReadFile(s.metaPathByName(name))
	if err != nil {
		return err
	}
	var cfg SavedConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if cfg.ID != "" {
		return nil // already migrated
	}
	id, err := newSavedConfigID()
	if err != nil {
		return err
	}
	cfg.ID = id
	cfg.Owner = "none:"
	metaData, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	// Write updated JSON alongside the existing file (don't rename,
	// legacy code still reads <name>.json).
	if err := os.WriteFile(s.metaPathByName(name), metaData, 0o644); err != nil {
		return err
	}
	return nil
}
