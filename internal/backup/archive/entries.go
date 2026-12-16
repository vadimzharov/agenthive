package archive

import (
	"archive/tar"
	"fmt"
	"path"
	"strings"
)

// ValidateEntry checks an entry's name and type, on write and on read, so a
// crafted file can't make a restore write outside the place it unpacks to:
//
//   - the name is relative, in canonical form (path.Clean, with an optional
//     trailing slash for a directory), and has no ".." element;
//   - the entry is a regular file, a directory, a symbolic link or a hard
//     link; devices, FIFOs and other types are refused;
//   - a hard link's target is a canonical name of the archive as well.
//
// A symbolic link's target is not checked here: whether it may point
// outside its volume is the restore's decision. Use LinkWithin for that.
func ValidateEntry(hdr *tar.Header) error {
	if err := validateName(hdr.Name); err != nil {
		return err
	}
	switch hdr.Typeflag {
	case tar.TypeReg, tar.TypeDir, tar.TypeSymlink:
	case tar.TypeLink:
		if err := validateName(hdr.Linkname); err != nil {
			return fmt.Errorf("hard link %q: %w", hdr.Name, err)
		}
	default:
		return fmt.Errorf("%w: entry %q has unsupported type %q", ErrNotAnArchive, hdr.Name, hdr.Typeflag)
	}
	if hdr.Typeflag == tar.TypeSymlink && hdr.Linkname == "" {
		return fmt.Errorf("%w: symbolic link %q has no target", ErrNotAnArchive, hdr.Name)
	}
	if hdr.Size < 0 {
		return fmt.Errorf("%w: entry %q has a negative size", ErrNotAnArchive, hdr.Name)
	}
	return nil
}

func validateName(name string) error {
	trimmed := strings.TrimSuffix(name, "/")
	switch {
	case trimmed == "":
		return fmt.Errorf("%w: an entry has an empty name", ErrNotAnArchive)
	case strings.ContainsRune(name, 0) || strings.ContainsRune(name, '\\'):
		return fmt.Errorf("%w: entry name %q has a forbidden character", ErrNotAnArchive, name)
	case strings.HasPrefix(name, "/"):
		return fmt.Errorf("%w: entry name %q is absolute", ErrNotAnArchive, name)
	case path.Clean(trimmed) != trimmed:
		return fmt.Errorf("%w: entry name %q isn't in canonical form", ErrNotAnArchive, name)
	case trimmed == ".." || strings.HasPrefix(trimmed, "../") || trimmed == ".":
		return fmt.Errorf("%w: entry name %q leaves the archive", ErrNotAnArchive, name)
	}
	return nil
}

// LinkWithin reports whether a symbolic link named name with the target
// target stays inside root once resolved. name and root are archive names
// (root is, for example, "volumes/workspace"); an absolute target never
// stays inside.
func LinkWithin(root, name, target string) bool {
	if target == "" || strings.HasPrefix(target, "/") {
		return false
	}
	root = path.Clean(root)
	resolved := path.Join(path.Dir(name), target)
	return resolved == root || strings.HasPrefix(resolved, root+"/")
}

// Within reports whether the archive name name is root or below it.
func Within(root, name string) bool {
	root = path.Clean(root)
	name = path.Clean(strings.TrimSuffix(name, "/"))
	return name == root || strings.HasPrefix(name, root+"/")
}
