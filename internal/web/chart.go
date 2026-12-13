package web

import (
	"fmt"
	"html/template"
	"math"
	"strings"
	"time"
)

type chartPoint struct {
	Label string
	Due   time.Time
	Pct   float64
}

// chartSVG draws a small line chart of score % against due date. The y axis
// runs from 50% to 100%, or further if a score is outside that.
func chartSVG(pts []chartPoint) template.HTML {
	const width, height = 480.0, 150.0
	const left, right, top, bottom, pad = 36.0, 470.0, 16.0, 136.0, 30.0
	lo, hi := 50.0, 100.0
	for _, p := range pts {
		lo = math.Min(lo, math.Floor(p.Pct/25)*25)
		hi = math.Max(hi, math.Ceil(p.Pct/25)*25)
	}
	y := func(v float64) float64 { return bottom - (v-lo)/(hi-lo)*(bottom-top) }
	first, span := pts[0].Due, pts[len(pts)-1].Due.Sub(pts[0].Due).Seconds()
	x := func(i int) float64 {
		switch {
		case len(pts) == 1:
			return (left + right) / 2
		case span <= 0:
			return left + pad + float64(i)/float64(len(pts)-1)*(right-left-2*pad)
		}
		return left + pad + pts[i].Due.Sub(first).Seconds()/span*(right-left-2*pad)
	}

	var b strings.Builder
	var label []string
	for _, p := range pts {
		label = append(label, p.Label+" "+formatPercent(p.Pct, 100))
	}
	fmt.Fprintf(&b, `<svg viewBox="0 0 %g %g" class="chart" role="img" aria-label="%s">`,
		width, height, template.HTMLEscapeString("Score: "+strings.Join(label, ", ")))
	b.WriteString(`<g stroke="#EEEEEA" stroke-width="1">`)
	for v := lo; v <= hi; v += 25 {
		fmt.Fprintf(&b, `<line x1="%g" y1="%.1f" x2="%g" y2="%.1f"/>`, left, y(v), right, y(v))
	}
	b.WriteString(`</g><g font-size="10" fill="#6B6B6B">`)
	for v := lo; v <= hi; v += 25 {
		fmt.Fprintf(&b, `<text x="30" y="%.1f" text-anchor="end">%g%%</text>`, y(v)+4, v)
	}
	b.WriteString(`</g>`)
	var line []string
	for i, p := range pts {
		line = append(line, fmt.Sprintf("%.1f,%.1f", x(i), y(p.Pct)))
	}
	fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="#1F4E8C" stroke-width="2"/>`, strings.Join(line, " "))
	b.WriteString(`<g fill="#1F4E8C">`)
	for i, p := range pts {
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3.5"/>`, x(i), y(p.Pct))
	}
	b.WriteString(`</g><g font-size="10" fill="#3C3C3C" text-anchor="middle">`)
	for i, p := range pts {
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f">%s</text>`, x(i), y(p.Pct)-8, template.HTMLEscapeString(p.Label))
	}
	b.WriteString(`</g></svg>`)
	return template.HTML(b.String())
}
