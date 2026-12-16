package apiserver

import (
	"archive/tar"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

// copyBackupVolume rewrites one helper-pod tar stream into archive entries.
func copyBackupVolume(dst *archive.Writer, role string, src io.Reader) error {
	tr := tar.NewReader(src)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s volume tar: %w", role, err)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		name = strings.TrimSuffix(name, "/")
		if name == "" || name == "." {
			continue
		}
		clean := path.Clean(name)
		if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." || strings.HasPrefix(clean, "/") {
			return fmt.Errorf("invalid %s volume tar entry %q", role, hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			clean += "/"
		}
		if hdr.Typeflag == tar.TypeLink {
			target := strings.TrimPrefix(hdr.Linkname, "./")
			if target == "" || path.IsAbs(target) || path.Clean(target) == ".." || strings.HasPrefix(path.Clean(target), "../") {
				return fmt.Errorf("invalid hard-link target %q", hdr.Linkname)
			}
			hdr.Linkname = "volumes/" + role + "/" + path.Clean(target)
		}
		hdr.Name = "volumes/" + role + "/" + clean
		if err := dst.AddFile(hdr, tr); err != nil {
			return fmt.Errorf("write %s volume entry: %w", role, err)
		}
	}
}
