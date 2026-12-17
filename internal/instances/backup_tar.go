package instances

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"log"
	"strings"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

// copyBackupVolume reads the helper pod's tar stream for one volume entry
// by entry and writes each entry again under volumes/<role>/. It strips the
// "./" prefix busybox tar writes, skips the volume's root entry, prefixes
// hard-link targets the same way and keeps symlink targets as they are.
// archive.Writer.AddFile validates every rewritten name, so a stream with
// an absolute or escaping name fails the backup. Nothing is buffered beyond
// one tar block: entry data is copied straight through.
func copyBackupVolume(dst *archive.Writer, role string, src io.Reader) error {
	prefix := "volumes/" + role + "/"
	tr := tar.NewReader(src)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the %s volume: %w", role, err)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" || name == "." || name == "./" {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeDir, tar.TypeSymlink, tar.TypeLink:
		default:
			// Devices and FIFOs can't be restored as files; busybox tar
			// already skips sockets.
			log.Printf("backup: skipping %s volume entry %q of type %q", role, name, hdr.Typeflag)
			continue
		}
		hdr.Name = prefix + name
		if hdr.Typeflag == tar.TypeLink {
			hdr.Linkname = prefix + strings.TrimPrefix(hdr.Linkname, "./")
		}
		if err := dst.AddFile(hdr, tr); err != nil {
			return fmt.Errorf("writing the %s volume: %w", role, err)
		}
	}
}

// copyBackupTransferTar rewrites the one combined helper tar. Its first
// path component names the volume role and must be part of the requested plan.
func copyBackupTransferTar(ctx context.Context, dst *archive.Writer, src io.Reader, allowed map[string]bool) error {
	tr := tar.NewReader(src)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading combined backup tar: %w", err)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" || name == "." {
			continue
		}
		role, rest, ok := strings.Cut(name, "/")
		if !ok || !allowed[role] {
			return fmt.Errorf("backup transfer contains an unplanned volume role")
		}
		if rest == "" {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeDir, tar.TypeSymlink, tar.TypeLink:
		default:
			log.Printf("backup: skipping %s volume entry %q of type %q", role, rest, hdr.Typeflag)
			continue
		}
		prefix := "volumes/" + role + "/"
		hdr.Name = prefix + rest
		if hdr.Typeflag == tar.TypeLink {
			hdr.Linkname = prefix + strings.TrimPrefix(strings.TrimPrefix(hdr.Linkname, "./"), role+"/")
		}
		if err := dst.AddFile(hdr, tr); err != nil {
			return fmt.Errorf("writing the %s volume: %w", role, err)
		}
	}
}
