package restore

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

const savedConfigsPrefix = "files/saved-configs/"

// Per-file caps: a tarball holds a session history, its metadata is small.
const (
	maxSavedConfigTarball  = 1 << 30
	maxSavedConfigMetadata = 1 << 20
)

// SavedConfig is a saved-config file in a backup: its name and size only.
// The data stays in the file and is copied by WriteSavedConfigs.
type SavedConfig struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func savedConfigLimit(name string) int64 {
	if strings.HasSuffix(name, ".json") {
		return maxSavedConfigMetadata
	}
	return maxSavedConfigTarball
}

// addSavedConfig validates one files/saved-configs/ entry. tar skips its
// data on the next Next call.
func (b *Backup) addSavedConfig(h *tar.Header, limits Limits) error {
	name := strings.TrimPrefix(h.Name, savedConfigsPrefix)
	if h.Typeflag != tar.TypeReg || !backup.SavedConfigName(name) {
		return fmt.Errorf("invalid saved config entry %q", h.Name)
	}
	if h.Size < 0 || h.Size > savedConfigLimit(name) {
		return fmt.Errorf("saved config size limit exceeded at %q", h.Name)
	}
	var total int64
	for _, existing := range b.SavedConfigs {
		if existing.Name == name {
			return fmt.Errorf("duplicate saved config entry %q", h.Name)
		}
		total += existing.Size
	}
	if total+h.Size > limits.SavedConfigBytes {
		return fmt.Errorf("saved configs size limit exceeded at %q", h.Name)
	}
	b.SavedConfigs = append(b.SavedConfigs, SavedConfig{Name: name, Size: h.Size})
	return nil
}

// WriteSavedConfigs reads the backup file again and copies its saved
// configs into root. It never replaces a file: the names that already
// exist are returned. Each file is written to a hidden temporary name and
// then linked into place, so an interrupted copy leaves no partial file
// behind under the real name. The file must be one that Load accepted.
func WriteSavedConfigs(file io.Reader, passphrase, root string) (skipped []string, err error) {
	if root == "" {
		return nil, errors.New("the saved-configs directory is not configured")
	}
	ar, err := archive.NewReader(file, passphrase)
	if err != nil {
		return nil, err
	}
	for {
		h, err := ar.Next()
		if err == io.EOF {
			return skipped, nil
		}
		if err != nil {
			return skipped, err
		}
		if !strings.HasPrefix(h.Name, savedConfigsPrefix) {
			continue
		}
		name := strings.TrimPrefix(h.Name, savedConfigsPrefix)
		if h.Typeflag != tar.TypeReg || !backup.SavedConfigName(name) || h.Size > savedConfigLimit(name) {
			return skipped, fmt.Errorf("invalid saved config entry %q", h.Name)
		}
		written, err := writeSavedConfig(root, name, io.LimitReader(ar, h.Size), h.Size)
		if err != nil {
			return skipped, fmt.Errorf("saved config %s: %w", name, err)
		}
		if !written {
			skipped = append(skipped, name)
		}
	}
}

func writeSavedConfig(root, name string, data io.Reader, size int64) (bool, error) {
	final := filepath.Join(root, name)
	if _, err := os.Lstat(final); err == nil {
		return false, nil
	}
	tmp, err := os.CreateTemp(root, "."+name+".tmp-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, data)
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return false, err
	}
	if err := os.Link(tmp.Name(), final); err != nil {
		if os.IsExist(err) {
			return false, nil
		}
		// A filesystem without hard links: the Lstat above already found
		// no file, and AgentHive is the only writer of this directory.
		if rerr := os.Rename(tmp.Name(), final); rerr != nil {
			return false, rerr
		}
	}
	return true, nil
}
