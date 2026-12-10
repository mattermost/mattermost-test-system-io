package htmlpage

import (
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	chartW           = 1120.0
	chartH           = 240.0
	chartPadL        = 48.0
	chartPadR        = 28.0
	chartPadT        = 12.0
	chartPadB        = 28.0
	chartTargetTicks = 4
	chartMaxXLabels  = 8
	chartBarFill     = 0.7
	sparkW           = 120.0
	sparkH           = 32.0
	sparkPad         = 2.0
)

// ChartSeries is one named series; nil, NaN and Inf values become gaps, never zeros.
type ChartSeries struct {
	Label  string
	Class  string
	Values []*float64
}

// ChartTick is a labeled axis position (Y for value ticks, X for category labels).
type ChartTick struct {
	Pos   float64
	Label string
}

// ChartPoint is one plotted point with its hover title.
type ChartPoint struct {
	X     float64
	Y     float64
	Title string
}

// ChartLegendItem pairs a series label with its CSS class.
type ChartLegendItem struct {
	Label string
	Class string
}

// ChartFrame holds the geometry shared by line and bar charts.
type ChartFrame struct {
	ViewBox    string
	Empty      bool
	Title      string
	PlotLeft   float64
	PlotRight  float64
	PlotTop    float64
	PlotBottom float64
	AxisLabelX float64
	XLabelY    float64
	YTicks     []ChartTick
	XLabels    []ChartTick
	Legend     []ChartLegendItem
}

// ChartLine is one series of a line chart; Path has one subpath per gap-free run.
type ChartLine struct {
	Label  string
	Class  string
	Path   string
	Points []ChartPoint
}

// LineChartData is server-computed geometry for a multi-series line chart.
type LineChartData struct {
	ChartFrame
	Lines       []ChartLine
	HasTarget   bool
	TargetY     float64
	TargetLabel string
}

// ChartBar is one rectangle of a bar chart.
type ChartBar struct {
	X     float64
	Y     float64
	W     float64
	H     float64
	Class string
	Title string
}

// BarChartData is server-computed geometry for a grouped or stacked bar chart.
type BarChartData struct {
	ChartFrame
	Bars  []ChartBar
	BaseY float64
}

// SparklineData is geometry for a small trend card; Dots mark isolated points between gaps.
type SparklineData struct {
	ViewBox string
	Empty   bool
	Title   string
	Path    string
	Dots    []ChartPoint
	HasLast bool
	LastX   float64
	LastY   float64
}

type chartXY struct {
	i    int
	x, y float64
	v    float64
}

type chartScale struct{ lo, hi float64 }

func (s chartScale) y(v float64) float64 {
	return round1(chartPadT + (s.hi-v)/(s.hi-s.lo)*(chartH-chartPadT-chartPadB))
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func finite(p *float64) (float64, bool) {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return 0, false
	}
	return *p, true
}

func formatChartNum(v float64) string {
	r := math.Round(v*100) / 100
	if r == 0 {
		return "0"
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

// ChartDateLabel shortens an ISO date (week start) to "Jan 2"; unparsable input is returned as is.
func ChartDateLabel(iso string) string {
	if len(iso) >= 10 {
		if t, err := time.Parse("2006-01-02", iso[:10]); err == nil {
			return t.Format("Jan 2")
		}
	}
	return iso
}

func niceStep(raw float64) float64 {
	exp := math.Pow(10, math.Floor(math.Log10(raw)))
	switch f := raw / exp; {
	case f <= 1:
		return exp
	case f <= 2:
		return 2 * exp
	case f <= 5:
		return 5 * exp
	default:
		return 10 * exp
	}
}

// niceScale pads [lo, hi] to tick-aligned bounds; the domain always includes zero.
func niceScale(lo, hi float64) (chartScale, float64) {
	lo, hi = math.Min(lo, 0), math.Max(hi, 0)
	if hi == lo {
		hi = lo + 1
	}
	step := niceStep((hi - lo) / chartTargetTicks)
	return chartScale{lo: math.Floor(lo/step) * step, hi: math.Ceil(hi/step) * step}, step
}

func chartViewBox(w, h float64) string {
	return "0 0 " + formatChartNum(w) + " " + formatChartNum(h)
}

func newChartFrame(s chartScale, step float64, labels []string, n int, xAt func(int) float64, series []ChartSeries) ChartFrame {
	f := ChartFrame{
		ViewBox:    chartViewBox(chartW, chartH),
		PlotLeft:   chartPadL,
		PlotRight:  chartW - chartPadR,
		PlotTop:    chartPadT,
		PlotBottom: chartH - chartPadB,
		AxisLabelX: chartPadL - 6,
		XLabelY:    chartH - chartPadB + 16,
	}
	ticks := int(math.Round((s.hi - s.lo) / step))
	for i := 0; i <= ticks; i++ {
		v := math.Round((s.lo+float64(i)*step)*1e9) / 1e9
		f.YTicks = append(f.YTicks, ChartTick{Pos: s.y(v), Label: formatChartNum(v)})
	}
	every := max((n+chartMaxXLabels-1)/chartMaxXLabels, 1)
	for i := 0; i < n && i < len(labels); i += every {
		f.XLabels = append(f.XLabels, ChartTick{Pos: xAt(i), Label: labels[i]})
	}
	for _, se := range series {
		if se.Label != "" {
			f.Legend = append(f.Legend, ChartLegendItem{Label: se.Label, Class: se.Class})
		}
	}
	return f
}

func chartLen(labels []string, series []ChartSeries) int {
	n := len(labels)
	for _, s := range series {
		n = max(n, len(s.Values))
	}
	return n
}

func chartLabel(labels []string, i int) string {
	if i < len(labels) {
		return labels[i]
	}
	return ""
}

func chartPointTitle(label, series string, v float64, unit string) string {
	text := formatChartNum(v) + unit
	if series != "" {
		text = series + ": " + text
	}
	if label != "" {
		text = label + " · " + text
	}
	return text
}

func xCentered(n int) func(int) float64 {
	return func(i int) float64 {
		plotW := chartW - chartPadL - chartPadR
		if n <= 1 {
			return round1(chartPadL + plotW/2)
		}
		return round1(chartPadL + float64(i)*plotW/float64(n-1))
	}
}

func runs(vals []*float64, n int, x func(int) float64, y func(float64) float64) [][]chartXY {
	var out [][]chartXY
	var cur []chartXY
	for i := 0; i < n; i++ {
		var p *float64
		if i < len(vals) {
			p = vals[i]
		}
		v, ok := finite(p)
		if !ok {
			if cur != nil {
				out = append(out, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, chartXY{i: i, x: x(i), y: y(v), v: v})
	}
	if cur != nil {
		out = append(out, cur)
	}
	return out
}

func runsPath(rs [][]chartXY) string {
	var b strings.Builder
	for _, r := range rs {
		for j, p := range r {
			switch {
			case j == 0 && b.Len() > 0:
				b.WriteString(" M")
			case j == 0:
				b.WriteByte('M')
			default:
				b.WriteByte('L')
			}
			b.WriteString(formatChartNum(p.x) + " " + formatChartNum(p.y))
		}
	}
	return b.String()
}

// LineChart builds multi-series line geometry. The y domain always includes zero and the
// optional target; nil points split the line instead of dropping to zero.
func LineChart(labels []string, series []ChartSeries, target *float64, unit string) LineChartData {
	n := chartLen(labels, series)
	lo, hi, found := math.Inf(1), math.Inf(-1), false
	for _, s := range series {
		for _, p := range s.Values {
			if v, ok := finite(p); ok {
				lo, hi, found = math.Min(lo, v), math.Max(hi, v), true
			}
		}
	}
	if !found {
		return LineChartData{ChartFrame: ChartFrame{ViewBox: chartViewBox(chartW, chartH), Empty: true}}
	}
	tv, hasT := finite(target)
	if hasT {
		lo, hi = math.Min(lo, tv), math.Max(hi, tv)
	}
	scale, step := niceScale(lo, hi)
	x := xCentered(n)
	out := LineChartData{ChartFrame: newChartFrame(scale, step, labels, n, x, series), HasTarget: hasT}
	if hasT {
		out.TargetY = scale.y(tv)
		out.TargetLabel = "Target " + formatChartNum(tv) + unit
	}
	for _, s := range series {
		rs := runs(s.Values, n, x, scale.y)
		line := ChartLine{Label: s.Label, Class: s.Class, Path: runsPath(rs)}
		for _, r := range rs {
			for _, p := range r {
				line.Points = append(line.Points, ChartPoint{X: p.x, Y: p.y, Title: chartPointTitle(chartLabel(labels, p.i), s.Label, p.v, unit)})
			}
		}
		out.Lines = append(out.Lines, line)
	}
	return out
}

// BarChart builds grouped (stacked=false) or stacked bars. Nil values draw no bar; negative
// values extend below the zero baseline.
func BarChart(labels []string, series []ChartSeries, stacked bool, unit string) BarChartData {
	n := chartLen(labels, series)
	lo, hi, found := math.Inf(1), math.Inf(-1), false
	for i := 0; i < n; i++ {
		var pos, neg float64
		for _, s := range series {
			if i >= len(s.Values) {
				continue
			}
			v, ok := finite(s.Values[i])
			if !ok {
				continue
			}
			found = true
			if !stacked {
				lo, hi = math.Min(lo, v), math.Max(hi, v)
				continue
			}
			if v >= 0 {
				pos += v
			} else {
				neg += v
			}
			lo, hi = math.Min(lo, neg), math.Max(hi, pos)
		}
	}
	if !found {
		return BarChartData{ChartFrame: ChartFrame{ViewBox: chartViewBox(chartW, chartH), Empty: true}}
	}
	scale, step := niceScale(lo, hi)
	if unit == "" && step < 1 {
		step = 1
		scale = chartScale{lo: math.Floor(scale.lo), hi: math.Ceil(scale.hi)}
	}
	slot := (chartW - chartPadL - chartPadR) / float64(max(n, 1))
	center := func(i int) float64 { return round1(chartPadL + (float64(i)+0.5)*slot) }
	out := BarChartData{ChartFrame: newChartFrame(scale, step, labels, n, center, series), BaseY: scale.y(0)}
	inner := slot * chartBarFill
	bw := inner
	if !stacked {
		bw = inner / float64(len(series))
	}
	for i := 0; i < n; i++ {
		var pos, neg float64
		for si, s := range series {
			if i >= len(s.Values) {
				continue
			}
			v, ok := finite(s.Values[i])
			if !ok {
				continue
			}
			from := 0.0
			x0 := chartPadL + float64(i)*slot + (slot-inner)/2
			switch {
			case !stacked:
				x0 += float64(si) * bw
			case v >= 0:
				from, pos = pos, pos+v
			default:
				from, neg = neg, neg+v
			}
			top, bottom := scale.y(math.Max(from, from+v)), scale.y(math.Min(from, from+v))
			h := round1(bottom - top)
			if v != 0 && h < 1 {
				// A non-zero value must stay visible next to much larger ones.
				if v > 0 {
					top = bottom - 1
				}
				h = 1
			}
			out.Bars = append(out.Bars, ChartBar{
				X: round1(x0), Y: top, W: round1(bw), H: h,
				Class: s.Class, Title: chartPointTitle(chartLabel(labels, i), s.Label, v, unit),
			})
		}
	}
	return out
}

// Sparkline builds a small unlabeled trend line scaled to the data range (not zero-based).
func Sparkline(values []*float64) SparklineData {
	out := SparklineData{ViewBox: chartViewBox(sparkW, sparkH)}
	lo, hi, found := math.Inf(1), math.Inf(-1), false
	for _, p := range values {
		if v, ok := finite(p); ok {
			lo, hi, found = math.Min(lo, v), math.Max(hi, v), true
		}
	}
	if !found {
		out.Empty = true
		return out
	}
	n := len(values)
	x := func(i int) float64 {
		if n <= 1 {
			return sparkW / 2
		}
		return round1(sparkPad + float64(i)*(sparkW-2*sparkPad)/float64(n-1))
	}
	y := func(v float64) float64 {
		if hi == lo {
			return sparkH / 2
		}
		return round1(sparkPad + (hi-v)/(hi-lo)*(sparkH-2*sparkPad))
	}
	rs := runs(values, n, x, y)
	out.Path = runsPath(rs)
	for _, r := range rs {
		if len(r) == 1 {
			out.Dots = append(out.Dots, ChartPoint{X: r[0].x, Y: r[0].y})
		}
	}
	last := rs[len(rs)-1]
	out.HasLast, out.LastX, out.LastY = true, last[len(last)-1].x, last[len(last)-1].y
	return out
}
