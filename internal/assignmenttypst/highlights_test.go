package assignmenttypst

import (
	"context"
	"reflect"
	"strings"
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

func TestRenderWorkingHighlights(t *testing.T) {
	r := newTestRenderer(t)
	answer := "Run `sort(a)` first. // a comment\n\n```\nfor i in a:\n```\n\nThen $a + b alpha$ #text(\"holds\") by $x = y$. Done."
	html, applied, err := RenderWorkingHighlights(context.Background(), r, htmlHeader, answer, []Highlight{
		{1, "sort"},          // in inline raw text: skipped
		{2, "for i in a:"},   // in a raw block: skipped
		{3, "a comment"},     // skipped
		{4, "b alpha"},       // part of a formula: skipped
		{5, "holds"},         // in a string: skipped
		{6, "by $x ="},       // cuts a formula in half: skipped
		{7, "Run `sort(a)`"}, // contains raw text: fine
		{8, "$x = y$"},       // a whole formula: fine
		{9, "Done."},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(applied, []int{7, 8, 9}) {
		t.Errorf("applied = %v", applied)
	}
	if strings.Count(html, "<mark") != 3 || strings.Contains(html, "lm-mark") {
		t.Errorf("html = %s", html)
	}
}

// The first quote leaves a bracket open, and the second closes one too many. They
// must not make up for each other.
func TestRenderWorkingHighlightsComplementary(t *testing.T) {
	answer := "#solution[\n  First `a` then. Later `b` end. Fine.\n]"
	_, applied, err := RenderWorkingHighlights(context.Background(), newTestRenderer(t), htmlHeader, answer, []Highlight{
		{1, "First `a"},
		{2, "b` end"},
		{3, "Fine."},
	}, nil)
	if err != nil || !reflect.DeepEqual(applied, []int{3}) {
		t.Errorf("applied = %v, err = %v", applied, err)
	}
}
