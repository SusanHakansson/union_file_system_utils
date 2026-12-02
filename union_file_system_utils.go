// Package union_file_system_utils provides a read-through union of a
// read-only base directory and a writable overlay directory.
//
// Reads are routed to the overlay when the requested path exists there;
// otherwise they fall through to the base. Writes always go to the overlay.
// The union never mutates the base directory.
package union_file_system_utils

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// UnionFS overlays a writable directory on top of a read-only base directory.
//
// The zero value is not usable; construct one with NewUnionFS.
type UnionFS struct {
	base    string
	overlay string
}

// NewUnionFS returns a UnionFS whose reads consult overlay first and fall
// through to base. Paths are interpreted relative to the two roots; absolute
// paths and paths containing ".." are rejected by the file operations.
//
// Both directories are expected to exist. The base directory is never written
// to; the overlay directory is created if it does not exist.
func NewUnionFS(base, overlay string) (*UnionFS, error) {
	if base == "" {
		return nil, errors.New("union_file_system_utils: base directory must not be empty")
	}
	if overlay == "" {
		return nil, errors.New("union_file_system_utils: overlay directory must not be empty")
	}
	if err := os.MkdirAll(overlay, 0o755); err != nil {
		return nil, err
	}
	return &UnionFS{base: base, overlay: overlay}, nil
}

// Base returns the read-only base directory.
func (u *UnionFS) Base() string { return u.base }

// Overlay returns the writable overlay directory.
func (u *UnionFS) Overlay() string { return u.overlay }

// sanitize rejects paths that would escape the union roots. Empty paths and
// paths that clean to "." are treated as the root itself, which is allowed
// for listing but not for file operations.
func sanitize(name string) (string, error) {
	if name == "" {
		return "", errors.New("union_file_system_utils: empty path")
	}
	if filepath.IsAbs(name) {
		return "", errors.New("union_file_system_utils: absolute paths are not allowed")
	}
	clean := filepath.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("union_file_system_utils: path escapes the union root")
	}
	return clean, nil
}

// overlayPath returns the path of name inside the overlay directory.
func (u *UnionFS) overlayPath(name string) string {
	return filepath.Join(u.overlay, name)
}

// basePath returns the path of name inside the base directory.
func (u *UnionFS) basePath(name string) string {
	return filepath.Join(u.base, name)
}

// resolve returns the filesystem path that a read of name should use.
//
// The overlay wins whenever the name exists there, even if it is a directory
// that also exists in the base. That is the whole point of the union: once a
// path has been written to the overlay it masks the base entry completely.
func (u *UnionFS) resolve(name string) (string, bool, error) {
	clean, err := sanitize(name)
	if err != nil {
		return "", false, err
	}
	oPath := u.overlayPath(clean)
	if _, err := os.Stat(oPath); err == nil {
		return oPath, true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	bPath := u.basePath(clean)
	if _, err := os.Stat(bPath); err == nil {
		return bPath, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	return "", false, fs.ErrNotExist
}

// ReadFile returns the contents of name, preferring the overlay copy.
func (u *UnionFS) ReadFile(name string) ([]byte, error) {
	path, _, err := u.resolve(name)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// WriteFile writes data to name in the overlay, creating parent directories as
// needed. The base directory is never touched.
func (u *UnionFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	clean, err := sanitize(name)
	if err != nil {
		return err
	}
	if clean == "." {
		return errors.New("union_file_system_utils: cannot write to the union root")
	}
	path := u.overlayPath(clean)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}

// Remove deletes name from the overlay. Removing a file that only exists in
// the base is not supported: the base is read-only. It returns fs.ErrNotExist
// when the overlay has no entry for name.
func (u *UnionFS) Remove(name string) error {
	clean, err := sanitize(name)
	if err != nil {
		return err
	}
	if clean == "." {
		return errors.New("union_file_system_utils: cannot remove the union root")
	}
	path := u.overlayPath(clean)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fs.ErrNotExist
		}
		return err
	}
	return os.RemoveAll(path)
}

// Exists reports whether name is visible through the union, in either layer.
func (u *UnionFS) Exists(name string) (bool, error) {
	_, _, err := u.resolve(name)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// ReadDir lists the entries of the directory name as seen through the union.
//
// Entries that exist in both layers are reported once, with the overlay's
// FileInfo, because the overlay entry is what reads will resolve to. The
// result is sorted by filename, matching os.ReadDir.
func (u *UnionFS) ReadDir(name string) ([]fs.DirEntry, error) {
	clean, err := sanitize(name)
	if err != nil {
		return nil, err
	}
	if clean == "." {
		clean = ""
	}

	seen := make(map[string]fs.DirEntry)

	bPath := u.basePath(clean)
	if bEntries, err := os.ReadDir(bPath); err == nil {
		for _, e := range bEntries {
			seen[e.Name()] = e
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	oPath := u.overlayPath(clean)
	if oEntries, err := os.ReadDir(oPath); err == nil {
		for _, e := range oEntries {
			seen[e.Name()] = e
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if len(seen) == 0 {
		// Distinguish "empty directory" from "no such directory" by checking
		// whether either layer has the directory at all.
		if _, _, err := u.resolve(clean); err != nil {
			return nil, err
		}
		return nil, nil
	}

	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sortStrings(names)
	out := make([]fs.DirEntry, 0, len(names))
	for _, n := range names {
		out = append(out, seen[n])
	}
	return out, nil
}

// sortStrings is a tiny insertion sort so this file depends on nothing beyond
// the packages already imported. Directory listings are small enough that the
// asymptotics do not matter.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
