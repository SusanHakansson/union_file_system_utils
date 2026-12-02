# union_file_system_utils

Overlays a writable directory on top of a read-only base directory, routing reads to the overlay whenever a file exists there and falling through to the base otherwise.

```go
package main

import (
	"fmt"
	"os"
	"path/filepath"

	union "union_file_system_utils"
)

func main() {
	dir, _ := os.MkdirTemp("", "union-demo")
	defer os.RemoveAll(dir)

	base := filepath.Join(dir, "base")
	overlay := filepath.Join(dir, "overlay")
	_ = os.MkdirAll(base, 0o755)
	_ = os.WriteFile(filepath.Join(base, "greeting.txt"), []byte("from base"), 0o644)

	u, err := union.NewUnionFS(base, overlay)
	if err != nil {
		panic(err)
	}

	b, _ := u.ReadFile("greeting.txt")
	fmt.Println(string(b)) // from base

	_ = u.WriteFile("greeting.txt", []byte("from overlay"), 0o644)
	b, _ = u.ReadFile("greeting.txt")
	fmt.Println(string(b)) // from overlay

	entries, _ := u.ReadDir(".")
	for _, e := range entries {
		fmt.Println(e.Name())
	}
}
```

## Why this exists

The problem is a familiar one: you have a directory of files you must not modify, and you want to layer changes on top of it without copying the whole tree. Copying is wasteful when only a handful of files change, and it loses the invariant that the base is pristine. A union view keeps the base untouched and makes the overlay the only place writes land.

The trade-off is deliberate: this library does not implement whiteouts. Removing a file that lives only in the base is not supported, because there is no portable, standard-library way to record a deletion in a directory that a plain `os.ReadDir` will later interpret correctly. `Remove` therefore only deletes overlay entries, and removing an overlay entry that shadows a base file simply reveals the base file again. If you need true deletion semantics you need a metadata sidecar, which is a different design with its own costs; this library stays small and predictable instead.

## API

- `NewUnionFS(base, overlay string) (*UnionFS, error)` — builds the union and creates `overlay` if needed.
- `(*UnionFS) Base() string` / `(*UnionFS) Overlay() string` — the two roots.
- `(*UnionFS) ReadFile(name string) ([]byte, error)` — overlay first, base second.
- `(*UnionFS) WriteFile(name string, data []byte, perm fs.FileMode) error` — always to the overlay, creating parent directories.
- `(*UnionFS) Remove(name string) error` — deletes the overlay entry only; returns `fs.ErrNotExist` when the overlay has no such entry.
- `(*UnionFS) Exists(name string) (bool, error)` — visible in either layer.
- `(*UnionFS) ReadDir(name string) ([]fs.DirEntry, error)` — merged, sorted by name, with overlay entries winning on collision.

## The awkward edge

Paths are sanitized, but not sandboxed. `ReadFile`, `WriteFile`, and `Remove` reject absolute paths and any path that cleans to `..` or starts with `../`, so the obvious traversal attempts fail. They do not, however, stop a symlink inside either root from pointing outside it; if you place a symlink in the overlay, reads through it follow the link. Treat the two roots as trusted input, and do not point them at directories an attacker can write to.

A second edge worth knowing: when a name exists in both layers, `ReadDir` reports the overlay's `fs.DirEntry`, so `Info()` reflects the overlay copy. That is consistent with what `ReadFile` returns, but it means the size and modification time you see are the overlay's, not the base's.
