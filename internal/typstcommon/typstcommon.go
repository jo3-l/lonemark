// Package typstcommon is the built-in copy of typst-common, the Typst library
// that assignments use, without the parts they don't (notes-template.typ).
// Update it with "just sync-typst-common".
package typstcommon

import (
	"embed"
	"io/fs"
)

//go:embed files
var embedded embed.FS

// Files returns the library, with its files at the root.
func Files() fs.FS {
	files, err := fs.Sub(embedded, "files")
	if err != nil {
		panic(err) // only for an invalid path
	}
	return files
}
