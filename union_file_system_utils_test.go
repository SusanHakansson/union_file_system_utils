package union_file_system_utils

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// newTestUnion builds a base and overlay directory under t.TempDir and returns
// the union plus the two roots, so tests can seed the base directly.
func newTestUnion(t *testing.T) (*UnionFS, string, string) {
	t.Helper()
	dir := t.TempDir()
	base := filepath.Join(dir, "base")
	overlay := filepath.Join(dir, "overlay")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	u, err := NewUnionFS(base, overlay)
	if err != nil {
		t.Fatalf("NewUnionFS: %v", err)
	}
	return u, base, overlay
}

func writeBase(t *testing.T, base, name, content string) {
	t.Helper()
	path := filepath.Join(base, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir base dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write base: %v", err)
	}
}

func TestNewUnionFSCreatesOverlay(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base")
	overlay := filepath.Join(dir, "overlay")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	u, err := NewUnionFS(base, overlay)
	if err != nil {
		t.Fatalf("NewUnionFS: %v", err)
	}
	if u.Base() != base {
		t.Fatalf("Base() = %q, want %q", u.Base(), base)
	}
	if u.Overlay() != overlay {
		t.Fatalf("Overlay() = %q, want %q", u.Overlay(), overlay)
	}
	if _, err := os.Stat(overlay); err != nil {
		t.Fatalf("overlay not created: %v", err)
	}
}

func TestNewUnionFSRejectsEmptyRoots(t *testing.T) {
	if _, err := NewUnionFS("", t.TempDir()); err == nil {
		t.Fatal("expected error for empty base")
	}
	if _, err := NewUnionFS(t.TempDir(), ""); err == nil {
		t.Fatal("expected error for empty overlay")
	}
}

func TestReadFileFallsThroughToBase(t *testing.T) {
	u, base, _ := newTestUnion(t)
	writeBase(t, base, "hello.txt", "from base")

	got, err := u.ReadFile("hello.txt")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "from base" {
		t.Fatalf("got %q, want %q", got, "from base")
	}
}

func TestReadFileOverlayWins(t *testing.T) {
	u, base, _ := newTestUnion(t)
	writeBase(t, base, "hello.txt", "from base")
	if err := u.WriteFile("hello.txt", []byte("from overlay"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := u.ReadFile("hello.txt")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "from overlay" {
		t.Fatalf("got %q, want %q", got, "from overlay")
	}

	// The base copy must be untouched.
	raw, err := os.ReadFile(filepath.Join(base, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "from base" {
		t.Fatalf("base was mutated: %q", raw)
	}
}

func TestReadFileMissing(t *testing.T) {
	u, _, _ := newTestUnion(t)
	_, err := u.ReadFile("nope.txt")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v, want fs.ErrNotExist", err)
	}
}

func TestWriteFileCreatesParentDirectories(t *testing.T) {
	u, _, overlay := newTestUnion(t)
	if err := u.WriteFile("a/b/c.txt", []byte("deep"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(overlay, "a", "b", "c.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "deep" {
		t.Fatalf("got %q, want %q", raw, "deep")
	}
}

func TestWriteFileRejectsEscapes(t *testing.T) {
	u, _, _ := newTestUnion(t)
	cases := []string{"../evil.txt", "/etc/passwd", ""}
	for _, name := range cases {
		if err := u.WriteFile(name, []byte("x"), 0o644); err == nil {
			t.Errorf("WriteFile(%q) succeeded, want error", name)
		}
	}
}

func TestReadFileRejectsEscapes(t *testing.T) {
	u, _, _ := newTestUnion(t)
	if _, err := u.ReadFile("../secret"); err == nil {
		t.Fatal("expected error for parent traversal")
	}
	if _, err := u.ReadFile("/etc/passwd"); err == nil {
		t.Fatal("expected error for absolute path")
	}
}

func TestRemoveOnlyTouchesOverlay(t *testing.T) {
	u, base, _ := newTestUnion(t)
	writeBase(t, base, "keep.txt", "base")
	if err := u.WriteFile("keep.txt", []byte("overlay"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := u.Remove("keep.txt"); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// After removing the overlay copy the base copy is visible again.
	got, err := u.ReadFile("keep.txt")
	if err != nil {
		t.Fatalf("ReadFile after Remove: %v", err)
	}
	if string(got) != "base" {
		t.Fatalf("got %q, want %q", got, "base")
	}

	// Removing again reports not-exist; the base file is not removed.
	if err := u.Remove("keep.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("second Remove = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(filepath.Join(base, "keep.txt")); err != nil {
		t.Fatalf("base file vanished: %v", err)
	}
}

func TestExists(t *testing.T) {
	u, base, _ := newTestUnion(t)
	writeBase(t, base, "inbase.txt", "b")

	ok, err := u.Exists("inbase.txt")
	if err != nil || !ok {
		t.Fatalf("Exists(inbase.txt) = %v, %v; want true, nil", ok, err)
	}

	ok, err = u.Exists("missing.txt")
	if err != nil || ok {
		t.Fatalf("Exists(missing.txt) = %v, %v; want false, nil", ok, err)
	}

	if err := u.WriteFile("inoverlay.txt", []byte("o"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err = u.Exists("inoverlay.txt")
	if err != nil || !ok {
		t.Fatalf("Exists(inoverlay.txt) = %v, %v; want true, nil", ok, err)
	}
}

func TestReadDirMergesAndSorts(t *testing.T) {
	u, base, _ := newTestUnion(t)
	writeBase(t, base, "dir/a.txt", "a")
	writeBase(t, base, "dir/b.txt", "b")
	if err := u.WriteFile("dir/c.txt", []byte("c"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := u.WriteFile("dir/b.txt", []byte("b-overlay"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := u.ReadDir("dir")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	want := []string{"a.txt", "b.txt", "c.txt"}
	if len(names) != len(want) {
		t.Fatalf("got %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("got %v, want %v", names, want)
		}
	}

	// b.txt must be reported from the overlay, not the base.
	for _, e := range entries {
		if e.Name() == "b.txt" {
			info, err := e.Info()
			if err != nil {
				t.Fatal(err)
			}
			if info.Size() != int64(len("b-overlay")) {
				t.Fatalf("b.txt size = %d, want %d", info.Size(), len("b-overlay"))
			}
		}
	}
}

func TestReadDirMissing(t *testing.T) {
	u, _, _ := newTestUnion(t)
	_, err := u.ReadDir("nodir")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v, want fs.ErrNotExist", err)
	}
}

func TestReadDirEmptyDirectory(t *testing.T) {
	u, base, _ := newTestUnion(t)
	if err := os.MkdirAll(filepath.Join(base, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := u.ReadDir("empty")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("got %d entries, want 0", len(entries))
	}
}

func TestReadDirRoot(t *testing.T) {
	u, base, _ := newTestUnion(t)
	writeBase(t, base, "top.txt", "t")
	if err := u.WriteFile("other.txt", []byte("o"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := u.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
}
