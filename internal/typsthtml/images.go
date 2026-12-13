package typsthtml

import (
	"path"
	"slices"
	"strings"
)

// ImageExts are the file extensions of the image formats that Typst reads.
var ImageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp"}

// IsImageName reports whether a file name has one of ImageExts, in any case.
func IsImageName(name string) bool {
	return slices.Contains(ImageExts, strings.ToLower(path.Ext(name)))
}
