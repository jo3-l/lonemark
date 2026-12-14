package assignmenttypst

import (
	"reflect"
	"testing"
)

func TestApplyHighlights(t *testing.T) {
	src := "We have $x = y$. Then by induction $x = z$. Done."
	got, applied := ApplyHighlights(src, []Highlight{
		{1, "by induction"},
		{2, "x"},       // ambiguous: skipped
		{3, "Then by"}, // overlaps highlight 1: skipped
		{4, "Done."},
		{5, "not in the source"},
	})
	want := "We have $x = y$. Then #lm-mark(1)[by induction] $x = z$. #lm-mark(4)[Done.]"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !reflect.DeepEqual(applied, []int{1, 4}) {
		t.Errorf("applied = %v", applied)
	}
}

func TestApplyHighlightsRaw(t *testing.T) {
	src := "Run `sort(a)` first.\n```\nfor i in a:\n  f(i)\n```\nThen \\` stop."
	got, applied := ApplyHighlights(src, []Highlight{
		{1, "sort"},             // inside inline raw text: skipped
		{2, "for i in a:"},      // inside a raw block: skipped
		{3, "first.\n```\nfor"}, // ends inside a raw block: skipped
		{4, "Run `sort(a)`"},    // contains raw text: fine
		{5, "stop."},            // after an escaped backtick
	})
	want := "#lm-mark(4)[Run `sort(a)`] first.\n```\nfor i in a:\n  f(i)\n```\nThen \\` #lm-mark(5)[stop.]"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !reflect.DeepEqual(applied, []int{4, 5}) {
		t.Errorf("applied = %v", applied)
	}
}
