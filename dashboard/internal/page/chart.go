package page

import (
	"html/template"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	chartWidth  = 544.0
	chartHeight = 200.0
	chartPadL   = 48.0
	chartPadR   = 8.0
	chartPadT   = 10.0
	chartPadB   = 24.0
	plotWidth   = chartWidth - chartPadL - chartPadR
	plotHeight  = chartHeight - chartPadT - chartPadB
	gridLines   = 4
	// timeTick is the distance between two times under a graph.
	timeTick = 5 * time.Minute
	// lineColors is the number of lines that can be told apart.
	lineColors = 10
)

type chartKind int

const (
	lines chartKind = iota
	areas
	bars
)

// series is one color on a graph. A value that is not a number leaves a gap.
type series struct {
	label  string
	class  string
	values []float64
}

type chart struct {
	kind   chartKind
	title  string
	unit   string
	empty  string
	end    time.Time
	series []series
	format func(float64) string
	// whole is true when every value is a whole number, so the steps are whole too.
	whole bool
}

type chartView struct {
	Title  string
	Unit   string
	Empty  string
	SVG    template.HTML
	Legend []legendItem
}

type legendItem struct {
	Label  string
	Swatch template.HTML
}

func (c chart) view() chartView {
	out := chartView{Title: c.title, Unit: c.unit, Empty: c.empty}
	if c.empty != "" {
		return out
	}
	out.SVG = template.HTML(c.draw()) // #nosec G203 -- draw escapes snapshot text; the rest is produced here
	for _, item := range c.series {
		shape := `<rect class="` + item.class + `" width="12" height="12" rx="2"/>`
		if c.kind == lines {
			shape = `<line class="line ` + item.class + `" x2="16" y1="6" y2="6"/>`
		}
		out.Legend = append(out.Legend, legendItem{
			Label:  item.label,
			Swatch: template.HTML(`<svg width="16" height="12" aria-hidden="true">` + shape + `</svg>`), // #nosec G203 -- class names are produced here
		})
	}
	return out
}

// lineClass is the color of line i. Five colors are solid, the next five are dashed,
// and every later line has one neutral color.
func lineClass(i int) string {
	if i < lineColors {
		return "series-" + strconv.Itoa(i+1)
	}
	return "series-other"
}

func (c chart) stacked() bool {
	return c.kind != lines
}

// top returns the largest value that the graph must fit.
func (c chart) top() float64 {
	var top float64
	for i := range bucketCount {
		var sum float64
		for _, item := range c.series {
			if v := item.values[i]; !math.IsNaN(v) {
				if c.stacked() {
					sum += v
				} else {
					sum = max(sum, v)
				}
			}
		}
		top = max(top, sum)
	}
	return top
}

// niceStep returns the smallest round step for which four steps reach top.
func niceStep(top float64) float64 {
	if top <= 0 || math.IsInf(top, 0) || math.IsNaN(top) {
		return 1
	}
	want := top / gridLines
	unit := math.Pow(10, math.Floor(math.Log10(want)))
	for _, factor := range []float64{1, 2, 2.5, 5, 10} {
		// The small margin keeps 0.1+0.2 from asking for the next step.
		if unit*factor*(1+1e-9) >= want {
			return unit * factor
		}
	}
	return unit * 10
}

func (c chart) draw() string {
	stepY := niceStep(c.top())
	if c.whole {
		stepY = max(1, math.Ceil(stepY))
	}
	maxY := stepY * gridLines
	y := func(v float64) float64 { return chartPadT + plotHeight*(1-min(v/maxY, 1)) }
	var b strings.Builder
	write := func(parts ...string) {
		for _, part := range parts {
			_, _ = b.WriteString(part)
		}
	}
	write(`<svg class="plot" viewBox="0 0 544 200" role="img" aria-label="`, escape(c.title+", "+c.unit), `">`)
	for i := range gridLines + 1 {
		at := coord(y(stepY * float64(i)))
		write(`<line class="grid" x1="`, coord(chartPadL), `" x2="`, coord(chartWidth-chartPadR), `" y1="`, at, `" y2="`, at, `"/>`)
		write(`<text class="axis" text-anchor="end" x="`, coord(chartPadL-8), `" y="`, coord(y(stepY*float64(i))+4), `">`,
			strconv.FormatFloat(stepY*float64(i), 'g', 6, 64), `</text>`)
	}
	start := c.end.Add(-chartWindow)
	for at := start.Truncate(timeTick); !at.After(c.end); at = at.Add(timeTick) {
		if at.Before(start) {
			continue
		}
		x := chartPadL + plotWidth*float64(at.Sub(start))/float64(chartWindow)
		anchor := "middle"
		if x < chartPadL+16 {
			anchor = "start"
		} else if x > chartWidth-chartPadR-16 {
			anchor = "end"
		}
		write(`<text class="axis" text-anchor="`, anchor, `" x="`, coord(x), `" y="`, coord(chartHeight-4), `" data-clock="minutes" data-time="`,
			at.UTC().Format(time.RFC3339), `">`, at.UTC().Format("15:04"), `</text>`)
	}
	base := make([]float64, bucketCount)
	for _, item := range c.series {
		switch c.kind {
		case lines:
			c.drawLine(write, item, y)
		case areas:
			c.drawArea(write, item, base, y)
		case bars:
			c.drawBars(write, item, base, y)
		}
	}
	c.drawTips(write, start)
	write(`</svg>`)
	return b.String()
}

// spansOf returns the first and the last index of each run of values.
func spansOf(values []float64) [][2]int {
	var out [][2]int
	open := false
	for i, v := range values {
		switch {
		case math.IsNaN(v):
			open = false
		case open:
			out[len(out)-1][1] = i
		default:
			out = append(out, [2]int{i, i})
			open = true
		}
	}
	return out
}

func bucketX(i int) float64 {
	return chartPadL + plotWidth*(float64(i)+0.5)/float64(bucketCount)
}

func (chart) drawLine(write func(...string), item series, y func(float64) float64) {
	for _, span := range spansOf(item.values) {
		write(`<polyline class="line `, item.class, `" points="`)
		if span[0] == span[1] {
			// One point alone is a short line, so that it can be seen.
			write(coord(bucketX(span[0])-3), `,`, coord(y(item.values[span[0]])), ` `)
		}
		for i := span[0]; i <= span[1]; i++ {
			write(coord(bucketX(i)), `,`, coord(y(item.values[i])), ` `)
		}
		write(`"/>`)
	}
}

func (chart) drawArea(write func(...string), item series, base []float64, y func(float64) float64) {
	half := plotWidth / float64(bucketCount) / 2
	for _, span := range spansOf(item.values) {
		write(`<polygon class="fill `, item.class, `" points="`)
		// The area covers the whole width of its first and last point.
		point := func(i int, v float64) {
			x := bucketX(i)
			if i == span[0] {
				x -= half
			}
			if i == span[1] && span[0] != span[1] {
				x += half
			}
			write(coord(x), `,`, coord(y(v)), ` `)
		}
		for i := span[0]; i <= span[1]; i++ {
			point(i, base[i]+item.values[i])
		}
		if span[0] == span[1] {
			i := span[0]
			write(coord(bucketX(i)+half), `,`, coord(y(base[i]+item.values[i])), ` `, coord(bucketX(i)+half), `,`, coord(y(base[i])), ` `)
		}
		for i := span[1]; i >= span[0]; i-- {
			point(i, base[i])
		}
		write(`"/>`)
	}
	stack(base, item.values)
}

func (chart) drawBars(write func(...string), item series, base []float64, y func(float64) float64) {
	width := plotWidth / float64(bucketCount)
	for i, v := range item.values {
		if math.IsNaN(v) || v <= 0 {
			continue
		}
		top := y(base[i] + v)
		write(`<rect class="`, item.class, `" x="`, coord(bucketX(i)-width/2+1), `" y="`, coord(top), `" width="`, coord(width-2),
			`" height="`, coord(y(base[i])-top), `"/>`)
	}
	stack(base, item.values)
}

func stack(base, values []float64) {
	for i, v := range values {
		if !math.IsNaN(v) {
			base[i] += v
		}
	}
}

// drawTips adds one area for each point. It shows the time and every value when the pointer is over it.
func (c chart) drawTips(write func(...string), start time.Time) {
	width := plotWidth / float64(bucketCount)
	for i := range bucketCount {
		var text strings.Builder
		for _, item := range c.series {
			if v := item.values[i]; !math.IsNaN(v) {
				_, _ = text.WriteString("\n" + item.label + ": " + c.format(v))
			}
		}
		if text.Len() == 0 {
			continue
		}
		at := start.Add(time.Duration(i) * bucketWidth).UTC()
		write(`<rect class="hit" x="`, coord(bucketX(i)-width/2), `" y="`, coord(chartPadT), `" width="`, coord(width), `" height="`, coord(plotHeight),
			`"><title data-clock="seconds" data-time="`, at.Format(time.RFC3339), `">`, at.Format("15:04:05"), ` UTC`, escape(text.String()), `</title></rect>`)
	}
}

// timeBar draws running and waiting time next to each other. top is the longest time on the page.
func timeBar(run, wait, top float64) template.HTML {
	const width = 76.0
	size := func(v float64) float64 {
		if v <= 0 || top <= 0 {
			return 0
		}
		return max(1, (width-2)*v/top)
	}
	label := formatMS(run) + " ms running, " + formatMS(wait) + " ms waiting"
	return template.HTML(`<svg width="76" height="8" role="img" aria-label="` + escape(label) + `"><title>` + escape(label) + `</title>` + // #nosec G203 -- numbers formatted here
		`<rect class="run" height="8" width="` + coord(size(run)) + `"/><rect class="wait" height="8" x="` + coord(size(run)) + `" width="` + coord(size(wait)) + `"/></svg>`)
}

func coord(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}
