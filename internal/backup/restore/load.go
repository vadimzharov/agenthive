// Package restore reads control-plane backups and builds a read-only restore plan.
package restore

import (
	"archive/tar"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Limits bounds plaintext object data retained while loading an archive.
type Limits struct {
	Objects     int
	ObjectBytes int64
	TotalBytes  int64
}

// WriteSavedConfigs copies validated saved configs without replacing existing files.
// Existing paths are returned to the caller for reporting.
func (b *Backup) WriteSavedConfigs(root string) ([]string, error) {
	if len(b.SavedConfigs) > 0 && root == "" {
		return nil, fmt.Errorf("saved-configs directory is not configured")
	}
	var skipped []string
	for _, file := range b.SavedConfigs {
		if !safeSavedConfigPath(file.Path) {
			return skipped, fmt.Errorf("invalid saved config path")
		}
		dest := filepath.Join(root, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return skipped, err
		}
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(err) {
			skipped = append(skipped, file.Path)
			continue
		}
		if err != nil {
			return skipped, err
		}
		_, copyErr := f.Write(file.Data)
		closeErr := f.Close()
		if copyErr != nil {
			_ = os.Remove(dest)
			return skipped, copyErr
		}
		if closeErr != nil {
			_ = os.Remove(dest)
			return skipped, closeErr
		}
	}
	return skipped, nil
}

func safeSavedConfigPath(rel string) bool {
	return rel != "" && filepath.IsLocal(rel) && path.Clean(rel) == rel && !strings.Contains(rel, "\\")
}

var secretsResource = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

var DefaultLimits = Limits{Objects: 20000, ObjectBytes: 1 << 20, TotalBytes: 64 << 20}

// Backup contains validated objects and archive metadata. Secret values are
// retained only in memory for the later restore writer.
type Backup struct {
	Manifest     archive.Manifest
	Objects      []*unstructured.Unstructured
	SavedConfigs []SavedConfig
}

// SavedConfig is a validated regular file from files/saved-configs/.
type SavedConfig struct {
	Path string
	Data []byte
}

// Load decrypts and validates a control-plane archive without exposing object
// contents in errors.
func Load(r io.Reader, passphrase string, limits Limits) (*Backup, error) {
	limits = normalizedLimits(limits)
	ar, err := archive.NewReader(r, passphrase)
	if err != nil {
		return nil, err
	}
	m := ar.Manifest()
	if m.Kind != archive.KindControlPlane {
		return nil, fmt.Errorf("expected a control-plane backup")
	}
	b := &Backup{Manifest: m, Objects: []*unstructured.Unstructured{}}
	seen := map[string]bool{}
	webhooks := map[string]bool{}
	var total int64
	for {
		h, err := ar.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(h.Name, "files/saved-configs/") {
			rel := strings.TrimPrefix(h.Name, "files/saved-configs/")
			if h.Typeflag != tar.TypeReg || !safeSavedConfigPath(rel) {
				return nil, fmt.Errorf("invalid saved config entry %q", h.Name)
			}
			if h.Size > limits.ObjectBytes {
				return nil, fmt.Errorf("saved config size limit exceeded at %q", h.Name)
			}
			total += h.Size
			if total > limits.TotalBytes {
				return nil, fmt.Errorf("total size limit exceeded at %q", h.Name)
			}
			for _, existing := range b.SavedConfigs {
				if existing.Path == rel {
					return nil, fmt.Errorf("duplicate saved config entry %q", h.Name)
				}
			}
			data, readErr := io.ReadAll(io.LimitReader(ar, limits.ObjectBytes+1))
			if readErr != nil || int64(len(data)) != h.Size {
				clear(data)
				return nil, fmt.Errorf("invalid saved config size at %q", h.Name)
			}
			b.SavedConfigs = append(b.SavedConfigs, SavedConfig{Path: rel, Data: data})
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("entry %q is not a regular object", h.Name)
		}
		parts := strings.Split(h.Name, "/")
		if len(parts) != 3 || parts[0] != "objects" || !strings.HasSuffix(parts[2], ".json") {
			return nil, fmt.Errorf("unexpected entry %q", h.Name)
		}
		name := strings.TrimSuffix(parts[2], ".json")
		if name == "" || path.Base(name) != name || name == "." || name == ".." {
			return nil, fmt.Errorf("invalid object entry %q", h.Name)
		}
		entry, ok := backup.Match(parts[1], name)
		if !ok && parts[1] == "Secret" && webhooks[name] {
			// A webhook's signing Secret is named after its AgentWebhook,
			// which the backup lists before any Secret.
			entry, ok = backup.Entry{Kind: "Secret", Resource: secretsResource, Name: name, Decision: backup.Secret}, true
		}
		if !ok || entry.Decision == backup.LeftOut {
			return nil, fmt.Errorf("object entry %q is not restorable", h.Name)
		}
		if seen[h.Name] {
			return nil, fmt.Errorf("duplicate object entry %q", h.Name)
		}
		seen[h.Name] = true
		if len(b.Objects) >= limits.Objects {
			return nil, fmt.Errorf("object limit exceeded at %q", h.Name)
		}
		if h.Size > limits.ObjectBytes {
			return nil, fmt.Errorf("object size limit exceeded at %q", h.Name)
		}
		total += h.Size
		if total > limits.TotalBytes {
			return nil, fmt.Errorf("total object size limit exceeded at %q", h.Name)
		}
		raw, err := io.ReadAll(io.LimitReader(ar, limits.ObjectBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read entry %q: %w", h.Name, err)
		}
		if int64(len(raw)) != h.Size {
			return nil, fmt.Errorf("invalid object size at %q", h.Name)
		}
		// UnmarshalJSON keeps integers as int64, like the API machinery;
		// encoding/json would turn them into float64.
		var obj unstructured.Unstructured
		if err := obj.UnmarshalJSON(raw); err != nil {
			clear(raw)
			return nil, fmt.Errorf("invalid JSON in entry %q", h.Name)
		}
		clear(raw)
		if obj.GetKind() != parts[1] || obj.GetName() != name {
			return nil, fmt.Errorf("object identity does not match entry %q", h.Name)
		}
		want := entry.Resource.Version
		if entry.Resource.Group != "" {
			want = entry.Resource.Group + "/" + want
		}
		if obj.GetAPIVersion() != want {
			return nil, fmt.Errorf("apiVersion does not match registry for %q", h.Name)
		}
		ns := obj.GetNamespace()
		if ns != "" && ns != m.Namespace {
			return nil, fmt.Errorf("namespace does not match backup for %q", h.Name)
		}
		if obj.GetKind() == "AgentWebhook" {
			webhooks[name] = true
		}
		b.Objects = append(b.Objects, &obj)
	}
	return b, nil
}

func normalizedLimits(l Limits) Limits {
	if l.Objects <= 0 {
		l.Objects = DefaultLimits.Objects
	}
	if l.ObjectBytes <= 0 {
		l.ObjectBytes = DefaultLimits.ObjectBytes
	}
	if l.TotalBytes <= 0 {
		l.TotalBytes = DefaultLimits.TotalBytes
	}
	return l
}
