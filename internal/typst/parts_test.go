package typst

import "testing"

func TestSplitParts(t *testing.T) {
	body := `<p>prefix</p><div class="lm-part"><p>a</p></div><div class="lm-part"><div>b</div></div>`
	parts, ok := splitParts(body, 2)
	if !ok || parts[0] != "<p>a</p>" || parts[1] != "<div>b</div>" {
		t.Errorf("got %q %v", parts, ok)
	}
}

func TestSplitPartsNested(t *testing.T) {
	body := `<div class="lm-part"><div>a</div><div class="lm-part"><p>b</p></div></div>`
	if parts, ok := splitParts(body, 2); ok {
		t.Errorf("got %q for nested parts", parts)
	}
}
