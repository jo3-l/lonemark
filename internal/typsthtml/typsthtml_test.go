package typsthtml

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// A relative cache directory must work: typst runs inside the workdir, so
// paths under it can't be relative to the caller's.
func TestRelativeCacheDir(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst not installed")
	}
	t.Chdir(t.TempDir())
	r, err := NewRenderer("typst", "cache", nil)
	if err != nil {
		t.Fatal(err)
	}
	html, err := r.RenderHTML(context.Background(), Job{Source: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "hello") {
		t.Errorf("RenderHTML = %q, want it to contain %q", html, "hello")
	}
}
