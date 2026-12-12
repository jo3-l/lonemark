package typsthtml

import "testing"

func TestSplitParts(t *testing.T) {
	body := `<p>prefix</p><div class="lm-part" id="lm-part-0"><p>a</p></div><div class="lm-part" id="lm-part-1"><div>b</div></div>`
	parts, ok := splitParts(body, 2)
	if !ok || parts[0] != "<p>a</p>" || parts[1] != "<div>b</div>" {
		t.Errorf("got %q %v", parts, ok)
	}
}
