package instances

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

// ErrRestoreEntry refuses a backup file with an entry that can't be
// restored safely. Nothing of that volume has reached the agent when the
// entry is refused before its data; a refusal stops the whole restore.
var ErrRestoreEntry = errors.New("the backup file has an entry that can't be restored")

// dirMode is a directory whose mode is set after its volume is unpacked:
// it's unpacked writable, so that a read-only directory (Go's module cache,
// for one) can still be filled by the helper pod's non-root tar.
type dirMode struct {
	Name string
	Mode int64
}

// restoreEntries reads an agent backup's volumes, after the record, one
// volume at a time and in the file's order. Each volume is rewritten as a
// tar of its own, with names relative to the volume, for one `tar -x` in
// that volume's directory.
//
// Every entry is checked before its data goes anywhere (#1077):
//   - archive.Reader has already checked that the name is relative and
//     canonical, without "..", and that the type is a file, a directory, a
//     symbolic or a hard link;
//   - the entry is under volumes/<role>/, for a role of the plan, and the
//     volumes come one after the other: a volume can't continue after the
//     next has started;
//   - a hard link's target is in the same volume;
//   - no entry is written through a symbolic link of the file: a symbolic
//     link may point anywhere, as agents' own links do (installers link to
//     absolute paths), but tar never follows one while unpacking.
type restoreEntries struct {
	src     *archive.Reader
	allowed map[string]bool
	done    map[string]bool
	next    *tar.Header
	ended   bool
}

func newRestoreEntries(src *archive.Reader, roles []string) *restoreEntries {
	allowed := make(map[string]bool, len(roles))
	for _, role := range roles {
		allowed[role] = true
	}
	return &restoreEntries{src: src, allowed: allowed, done: map[string]bool{}}
}

// peek reads the next header, once.
func (e *restoreEntries) peek() (*tar.Header, error) {
	if e.next != nil || e.ended {
		return e.next, nil
	}
	hdr, err := e.src.Next()
	if err == io.EOF {
		e.ended = true
		return nil, nil
	}
	if err != nil {
		if errors.Is(err, archive.ErrNotAnArchive) {
			return nil, fmt.Errorf("%w: %v", ErrRestoreEntry, err)
		}
		return nil, err
	}
	e.next = hdr
	return hdr, nil
}

// volumeOf returns the role an entry belongs to.
func volumeOf(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "volumes/")
	if !ok {
		return "", false
	}
	role, _, _ := strings.Cut(strings.TrimSuffix(rest, "/"), "/")
	return role, role != ""
}

// nextVolume returns the role of the next volume in the file, or "" when
// the file has ended. The end of the file has then been verified: a file
// cut off or changed fails here, not later.
func (e *restoreEntries) nextVolume() (string, error) {
	hdr, err := e.peek()
	if err != nil || hdr == nil {
		return "", err
	}
	role, ok := volumeOf(hdr.Name)
	switch {
	case !ok:
		return "", fmt.Errorf("%w: %q is not part of a volume", ErrRestoreEntry, hdr.Name)
	case !e.allowed[role]:
		return "", fmt.Errorf("%w: the %q volume isn't in the backup's manifest", ErrRestoreEntry, role)
	case e.done[role]:
		return "", fmt.Errorf("%w: the %s volume continues after another one started", ErrRestoreEntry, role)
	}
	return role, nil
}

// skipVolume reads the volume's entries without writing them anywhere, for
// a volume that is left out of the restore.
func (e *restoreEntries) skipVolume(ctx context.Context, role string) error {
	_, err := e.writeVolume(ctx, role, io.Discard)
	return err
}

// writeVolume writes the entries of role, which nextVolume returned, to w
// as a tar, and returns the directory modes to set once it's unpacked.
func (e *restoreEntries) writeVolume(ctx context.Context, role string, w io.Writer) ([]dirMode, error) {
	e.done[role] = true
	root := "volumes/" + role
	tw := tar.NewWriter(w)
	links := map[string]bool{}
	var modes []dirMode
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		hdr, err := e.peek()
		if err != nil {
			return nil, err
		}
		if hdr == nil {
			break
		}
		if r, _ := volumeOf(hdr.Name); r != role {
			break
		}
		e.next = nil
		name := strings.TrimSuffix(strings.TrimPrefix(hdr.Name, root), "/")
		name = strings.TrimPrefix(name, "/")
		if name == "" || name == "lost+found" || strings.HasPrefix(name, "lost+found/") {
			// The volume's root, and the file system's own directory,
			// which the new volume has already.
			if _, err := io.Copy(io.Discard, e.src); err != nil {
				return nil, err
			}
			continue
		}
		if through := throughLink(links, name); through != "" {
			return nil, fmt.Errorf("%w: %s/%s would be written through the symbolic link %s", ErrRestoreEntry, root, name, through)
		}
		out := &tar.Header{
			Typeflag: hdr.Typeflag, Name: name, Mode: hdr.Mode, Size: 0,
			ModTime: hdr.ModTime, Uid: hdr.Uid, Gid: hdr.Gid, Format: tar.FormatPAX,
		}
		switch hdr.Typeflag {
		case tar.TypeReg:
			out.Size = hdr.Size
			out.Format = restoreEntryFormat(hdr.Size)
		case tar.TypeDir:
			out.Name += "/"
			if hdr.Mode&0o700 != 0o700 {
				modes = append(modes, dirMode{Name: name, Mode: hdr.Mode & 0o7777})
				out.Mode |= 0o700
			}
		case tar.TypeSymlink:
			out.Linkname = hdr.Linkname
			links[name] = true
		case tar.TypeLink:
			if !archive.Within(root, hdr.Linkname) || strings.TrimSuffix(hdr.Linkname, "/") == root {
				return nil, fmt.Errorf("%w: the hard link %s points out of its volume", ErrRestoreEntry, hdr.Name)
			}
			target := strings.TrimPrefix(hdr.Linkname, root+"/")
			if through := throughLink(links, target); through != "" {
				return nil, fmt.Errorf("%w: the hard link %s/%s points through the symbolic link %s", ErrRestoreEntry, root, name, through)
			}
			out.Linkname = target
		}
		if err := tw.WriteHeader(out); err != nil {
			return nil, fmt.Errorf("unpacking the %s volume: %w", role, err)
		}
		if out.Size > 0 {
			if _, err := io.CopyN(tw, e.src, out.Size); err != nil {
				return nil, fmt.Errorf("unpacking the %s volume: %w", role, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("unpacking the %s volume: %w", role, err)
	}
	return modes, nil
}

// throughLink returns the symbolic link among name's parent directories.
func throughLink(links map[string]bool, name string) string {
	if len(links) == 0 {
		return ""
	}
	for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if links[dir] {
			return dir
		}
	}
	return ""
}

// ustarMaxSize is the largest file size a plain tar header can hold.
const ustarMaxSize = 1<<33 - 1

// restoreEntryFormat picks the header format for a regular file that the
// helper pod's tar unpacks. That tar is BusyBox in most agent images: it
// ignores a PAX size record and reads a file of 8 GiB or more as empty,
// then fails on its data. The GNU format stores such a size in the header
// itself (base-256), which BusyBox reads.
func restoreEntryFormat(size int64) tar.Format {
	if size > ustarMaxSize {
		return tar.FormatGNU
	}
	return tar.FormatPAX
}
