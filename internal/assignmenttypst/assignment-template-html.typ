// The HTML version of typst-common's assignment-template.typ: the same
// functions, with the paged-only ones replaced, and lm-mark for highlighting
// the quotes that grader comments refer to. Compiled documents see it as
// typst-common/assignment-template.typ, and the original as
// typst-common/assignment-template-paged.typ (see NewRenderer in html.go).
#import "assignment-template-paged.typ": *
#import "proof-env.typ": proof-has-qed-stack
#import "base-style.typ": only-number-labelled-equations

#let lm-qed() = {
  html.elem("span", attrs: (class: "qed"), sym.square.stroked)
  proof-has-qed-stack.update(p => (..p.slice(0, -1), true))
}
#let proof(..args) = {
  let pos = args.pos()
  assert(pos.len() in (1, 2))
  let (title, body) = if pos.len() == 1 { ("Proof", pos.at(0)) } else { (pos.at(0), pos.at(1)) }
  let include-qed = args.named().at("include-qed", default: true)
  html.elem("div", attrs: (class: "proof"), {
    emph[#title.]
    [ ]
    proof-has-qed-stack.update(p => (..p, false))
    body
    if include-qed { context if not proof-has-qed-stack.get().last() { lm-qed() } }
    proof-has-qed-stack.update(p => p.slice(0, -1))
  })
}
#let solution(body, include-qed: true) = proof("Solution", body, include-qed: include-qed)
// Highlights body, the quote that comment n refers to. ApplyHighlights inserts calls
// to it, and IntactHighlights finds the <mark> tags (both in highlights.go), so keep
// the tag's form in sync with the regexp there.
#let lm-mark(n, body) = html.elem("mark", attrs: (data-c: str(n)), [#body#html.elem("sup", str(n))])
#let assignment(doc, ..args) = {
  show: proof-env-rules
  // as in the paged layout, so that references to equations compile
  show: only-number-labelled-equations.with(ignored-labels: (qedhere,))
  doc
}
