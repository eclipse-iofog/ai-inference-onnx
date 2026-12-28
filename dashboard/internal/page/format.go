package page

import (
	"html"
	"html/template"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// none is shown when a value cannot be computed.
const none = "–"

// formatRate writes a rate per second with one decimal below 100.
func formatRate(v float64) string {
	switch {
	case v <= 0:
		return "0"
	case v < 0.1:
		return "<0.1"
	case v < 99.95:
		return strconv.FormatFloat(v, 'f', 1, 64)
	default:
		return group(v)
	}
}

// formatMS writes milliseconds. Small values keep the digits that matter.
func formatMS(ms float64) string {
	switch {
	case ms <= 0:
		return "0"
	case ms < 0.01:
		return "<0.01"
	case ms < 0.995:
		return strconv.FormatFloat(ms, 'f', 2, 64)
	case ms < 9.95:
		return strconv.FormatFloat(ms, 'f', 1, 64)
	default:
		return group(ms)
	}
}

// formatPercent writes part of total as a percentage without the sign.
// A value that would be rounded to 0 or to 100 but is neither says so.
func formatPercent(part, total float64) string {
	if total <= 0 || part <= 0 {
		return "0"
	}
	percent := part / total * 100
	switch {
	case percent < 0.1:
		return "<0.1"
	case percent >= 100:
		return "100"
	case percent > 99.9:
		return ">99.9"
	default:
		return strconv.FormatFloat(percent, 'f', 1, 64)
	}
}

// formatSeconds writes a duration in seconds with one decimal below 10.
func formatSeconds(d time.Duration) string {
	switch s := d.Seconds(); {
	case s < 0.05:
		return "<0.1 s"
	case s < 9.95:
		return strconv.FormatFloat(s, 'f', 1, 64) + " s"
	default:
		return group(s) + " s"
	}
}

// formatMiB writes bytes as MiB without the unit.
func formatMiB(bytes uint64) string {
	return formatRate(float64(bytes) / (1 << 20))
}

// group writes v as a whole number with a comma between thousands.
func group(v float64) string {
	digits := strconv.FormatFloat(math.Round(v), 'f', 0, 64)
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			_ = b.WriteByte(',')
		}
		_, _ = b.WriteRune(c)
	}
	return b.String()
}

// count writes n with one or many, such as "1 request" and "2 requests".
func count(n float64, one, many string) string {
	if math.Round(n) == 1 {
		return "1 " + one
	}
	return group(n) + " " + many
}

// clock writes a time of day. The script replaces it with the time zone of the browser.
func clock(at time.Time) template.HTML {
	utc := at.UTC()
	return template.HTML(`<time data-clock="seconds" datetime="` + utc.Format(time.RFC3339) + `">` + utc.Format("15:04:05") + ` UTC</time>`) // #nosec G203 -- a formatted time
}

// sentence starts text with a capital letter and ends it with a period.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(text)
	// A file name keeps its case: "model.onnx: ..." is not a word to capitalize.
	word, _, _ := strings.Cut(text, " ")
	if !strings.ContainsAny(word, ".:/_") {
		text = string(unicode.ToUpper(first)) + text[size:]
	}
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

// shortID cuts a long generated id. The page has the whole id in a title.
func shortID(id string) string {
	const limit = 20
	runes := []rune(id)
	if len(runes) <= limit {
		return id
	}
	return string(runes[:12]) + "…"
}

func escape(text string) string {
	return html.EscapeString(text)
}
