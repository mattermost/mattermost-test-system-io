package htmlpage

import (
	"bytes"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func fp(v float64) *float64 { return &v }

func TestLineChartGeometry(t *testing.T) {
	nan := math.NaN()
	tests := []struct {
		name       string
		labels     []string
		series     []ChartSeries
		target     *float64
		wantEmpty  bool
		wantPoints int
		wantMoves  int
		wantLines  int
		firstTick  string
		lastTick   string
	}{
		{name: "no series", wantEmpty: true},
		{name: "series without values", series: []ChartSeries{{Label: "a"}}, wantEmpty: true},
		{name: "all nil", series: []ChartSeries{{Values: []*float64{nil, nil}}}, wantEmpty: true},
		{name: "target only", series: []ChartSeries{{Values: []*float64{nil}}}, target: fp(90), wantEmpty: true},
		{
			name: "single point", labels: []string{"Jan 2"},
			series:     []ChartSeries{{Label: "a", Values: []*float64{fp(50)}}},
			wantPoints: 1, wantMoves: 1, wantLines: 1, firstTick: "0", lastTick: "60",
		},
		{
			name: "gap splits path", labels: []string{"a", "b", "c", "d"},
			series:     []ChartSeries{{Values: []*float64{fp(1), fp(2), nil, fp(4)}}},
			wantPoints: 3, wantMoves: 2, wantLines: 1, firstTick: "0", lastTick: "4",
		},
		{
			name: "NaN is a gap", labels: []string{"a", "b", "c"},
			series:     []ChartSeries{{Values: []*float64{fp(1), &nan, fp(3)}}},
			wantPoints: 2, wantMoves: 2, wantLines: 1, firstTick: "0", lastTick: "3",
		},
		{
			name: "all equal", labels: []string{"a", "b", "c"},
			series:     []ChartSeries{{Values: []*float64{fp(7), fp(7), fp(7)}}},
			wantPoints: 3, wantMoves: 1, wantLines: 1, firstTick: "0", lastTick: "8",
		},
		{
			name: "all zero", labels: []string{"a", "b"},
			series:     []ChartSeries{{Values: []*float64{fp(0), fp(0)}}},
			wantPoints: 2, wantMoves: 1, wantLines: 1, firstTick: "0", lastTick: "1",
		},
		{
			name: "negative values", labels: []string{"a", "b"},
			series:     []ChartSeries{{Values: []*float64{fp(-5), fp(3)}}},
			wantPoints: 2, wantMoves: 1, wantLines: 1, firstTick: "-6", lastTick: "4",
		},
		{
			name: "target above data", labels: []string{"a", "b"},
			series:     []ChartSeries{{Values: []*float64{fp(50), fp(60)}}},
			target:     fp(95),
			wantPoints: 2, wantMoves: 1, wantLines: 1, firstTick: "0", lastTick: "100",
		},
		{
			name: "target below data", labels: []string{"a", "b"},
			series:     []ChartSeries{{Values: []*float64{fp(80), fp(90)}}},
			target:     fp(-10),
			wantPoints: 2, wantMoves: 1, wantLines: 1, firstTick: "-50", lastTick: "100",
		},
		{
			name: "two series", labels: []string{"a", "b"},
			series: []ChartSeries{
				{Label: "x", Class: "kpi-series-1", Values: []*float64{fp(1), fp(2)}},
				{Label: "y", Class: "kpi-series-2", Values: []*float64{nil, fp(3)}},
			},
			wantPoints: 3, wantMoves: 2, wantLines: 2, firstTick: "0", lastTick: "3",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := LineChart(tc.labels, tc.series, tc.target, "")
			if got.Empty != tc.wantEmpty {
				t.Fatalf("Empty = %v, want %v", got.Empty, tc.wantEmpty)
			}
			if got.ViewBox != "0 0 1120 240" {
				t.Fatalf("ViewBox = %q", got.ViewBox)
			}
			if tc.wantEmpty {
				if len(got.Lines) != 0 || got.HasTarget || len(got.YTicks) != 0 {
					t.Fatalf("empty chart carries geometry: %+v", got)
				}
				return
			}
			if len(got.Lines) != tc.wantLines {
				t.Fatalf("lines = %d, want %d", len(got.Lines), tc.wantLines)
			}
			points, moves := 0, 0
			for _, l := range got.Lines {
				points += len(l.Points)
				moves += strings.Count(l.Path, "M")
			}
			if points != tc.wantPoints || moves != tc.wantMoves {
				t.Fatalf("points=%d moves=%d, want %d/%d", points, moves, tc.wantPoints, tc.wantMoves)
			}
			if got.YTicks[0].Label != tc.firstTick || got.YTicks[len(got.YTicks)-1].Label != tc.lastTick {
				t.Fatalf("ticks %q..%q, want %q..%q", got.YTicks[0].Label, got.YTicks[len(got.YTicks)-1].Label, tc.firstTick, tc.lastTick)
			}
			for _, l := range got.Lines {
				for _, p := range l.Points {
					if p.Y < got.PlotTop || p.Y > got.PlotBottom || p.X < got.PlotLeft || p.X > got.PlotRight {
						t.Fatalf("point outside plot: %+v", p)
					}
				}
			}
			if got.HasTarget != (tc.target != nil) {
				t.Fatalf("HasTarget = %v", got.HasTarget)
			}
			if got.HasTarget && (got.TargetY < got.PlotTop || got.TargetY > got.PlotBottom) {
				t.Fatalf("TargetY %v outside plot", got.TargetY)
			}
		})
	}
}

func TestLineChartSinglePointCenteredNoSegment(t *testing.T) {
	got := LineChart([]string{"Jan 2"}, []ChartSeries{{Label: "a", Values: []*float64{fp(5)}}}, nil, "%")
	l := got.Lines[0]
	if strings.Contains(l.Path, "L") {
		t.Fatalf("single point must not draw a segment: %q", l.Path)
	}
	if l.Points[0].X != 570 {
		t.Fatalf("x = %v, want centered 570", l.Points[0].X)
	}
	if l.Points[0].Title != "Jan 2 · a: 5%" {
		t.Fatalf("title = %q", l.Points[0].Title)
	}
}

func TestLineChartTargetYOrdering(t *testing.T) {
	got := LineChart([]string{"a", "b"}, []ChartSeries{{Values: []*float64{fp(50), fp(60)}}}, fp(95), "%")
	if got.TargetLabel != "Target 95%" {
		t.Fatalf("label = %q", got.TargetLabel)
	}
	if !(got.TargetY < got.Lines[0].Points[0].Y) {
		t.Fatalf("target 95 must sit above data 50: target=%v point=%v", got.TargetY, got.Lines[0].Points[0].Y)
	}
}

func TestLineChartXLabelsThinned(t *testing.T) {
	labels := make([]string, 26)
	vals := make([]*float64, 26)
	for i := range labels {
		labels[i] = "w"
		vals[i] = fp(float64(i))
	}
	got := LineChart(labels, []ChartSeries{{Values: vals}}, nil, "")
	if len(got.XLabels) > chartMaxXLabels {
		t.Fatalf("x labels = %d, want <= %d", len(got.XLabels), chartMaxXLabels)
	}
}

func TestBarChartGeometry(t *testing.T) {
	tests := []struct {
		name      string
		series    []ChartSeries
		stacked   bool
		wantEmpty bool
		wantBars  int
		lastTick  string
	}{
		{name: "empty", wantEmpty: true},
		{name: "all nil", series: []ChartSeries{{Values: []*float64{nil, nil}}}, wantEmpty: true},
		{name: "single series", series: []ChartSeries{{Values: []*float64{fp(1), fp(2), nil}}}, wantBars: 2, lastTick: "2"},
		{name: "single bar", series: []ChartSeries{{Values: []*float64{fp(4)}}}, wantBars: 1, lastTick: "4"},
		{name: "zero values", series: []ChartSeries{{Values: []*float64{fp(0), fp(0)}}}, wantBars: 2, lastTick: "1"},
		{
			name: "grouped", wantBars: 4, lastTick: "4",
			series: []ChartSeries{{Values: []*float64{fp(1), fp(2)}}, {Values: []*float64{fp(3), fp(4)}}},
		},
		{
			name: "stacked sums into domain", stacked: true, wantBars: 4, lastTick: "10",
			series: []ChartSeries{{Values: []*float64{fp(4), fp(2)}}, {Values: []*float64{fp(6), fp(3)}}},
		},
		{name: "negative", series: []ChartSeries{{Values: []*float64{fp(-3), fp(2)}}}, wantBars: 2, lastTick: "2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BarChart([]string{"a", "b", "c"}, tc.series, tc.stacked, "")
			if got.Empty != tc.wantEmpty {
				t.Fatalf("Empty = %v", got.Empty)
			}
			if tc.wantEmpty {
				if len(got.Bars) != 0 {
					t.Fatalf("empty chart has bars")
				}
				return
			}
			if len(got.Bars) != tc.wantBars {
				t.Fatalf("bars = %d, want %d", len(got.Bars), tc.wantBars)
			}
			if last := got.YTicks[len(got.YTicks)-1].Label; last != tc.lastTick {
				t.Fatalf("last tick %q, want %q", last, tc.lastTick)
			}
			for _, b := range got.Bars {
				if b.H < 0 || b.Y < got.PlotTop || b.Y+b.H > got.PlotBottom+0.2 {
					t.Fatalf("bar outside plot: %+v", b)
				}
			}
		})
	}
}

func TestBarChartCountsUseIntegerTicks(t *testing.T) {
	for _, v := range []float64{0, 1, 2} {
		got := BarChart([]string{"a"}, []ChartSeries{{Values: []*float64{fp(v)}}}, false, "")
		for _, tick := range got.YTicks {
			if strings.Contains(tick.Label, ".") {
				t.Errorf("max %v: non-integer y tick %q", v, tick.Label)
			}
		}
	}
}

func TestBarChartTinyNonZeroStaysVisible(t *testing.T) {
	got := BarChart([]string{"a", "b", "c"}, []ChartSeries{{Values: []*float64{fp(1), fp(5000), fp(0)}}}, false, "")
	if got.Bars[0].H < 1 {
		t.Fatalf("count 1 next to 5000 must be visible: %+v", got.Bars[0])
	}
	if math.Abs(got.Bars[0].Y+got.Bars[0].H-got.BaseY) > 0.11 {
		t.Fatalf("tiny bar must sit on the baseline: %+v base=%v", got.Bars[0], got.BaseY)
	}
	if got.Bars[2].H != 0 {
		t.Fatalf("true zero must stay zero height: %+v", got.Bars[2])
	}
}

func TestBarChartStackedBarsTouch(t *testing.T) {
	got := BarChart([]string{"a"}, []ChartSeries{{Values: []*float64{fp(4)}}, {Values: []*float64{fp(6)}}}, true, "")
	lower, upper := got.Bars[0], got.Bars[1]
	if math.Abs((upper.Y+upper.H)-lower.Y) > 0.11 {
		t.Fatalf("stack gap: lower=%+v upper=%+v", lower, upper)
	}
	if lower.X != upper.X || lower.W != upper.W {
		t.Fatalf("stacked bars must share x/width")
	}
}

func TestBarChartNegativeBelowBaseline(t *testing.T) {
	got := BarChart([]string{"a", "b"}, []ChartSeries{{Values: []*float64{fp(-3), fp(2)}}}, false, "")
	if got.Bars[0].Y < got.BaseY-0.11 {
		t.Fatalf("negative bar must start at baseline: %+v base=%v", got.Bars[0], got.BaseY)
	}
	if got.Bars[1].Y+got.Bars[1].H > got.BaseY+0.11 {
		t.Fatalf("positive bar must end at baseline: %+v base=%v", got.Bars[1], got.BaseY)
	}
}

func TestSparklineChart(t *testing.T) {
	tests := []struct {
		name      string
		in        []*float64
		wantEmpty bool
		wantMoves int
		wantDots  int
		wantL     bool
	}{
		{name: "nil input", wantEmpty: true},
		{name: "all nil", in: []*float64{nil, nil}, wantEmpty: true},
		{name: "single point", in: []*float64{fp(3)}, wantMoves: 1, wantDots: 1},
		{name: "flat", in: []*float64{fp(2), fp(2), fp(2)}, wantMoves: 1, wantL: true},
		{name: "gap with isolated tail", in: []*float64{fp(1), fp(2), nil, fp(5)}, wantMoves: 2, wantDots: 1, wantL: true},
		{name: "negatives", in: []*float64{fp(-4), fp(-1)}, wantMoves: 1, wantL: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Sparkline(tc.in)
			if got.ViewBox != "0 0 120 32" {
				t.Fatalf("ViewBox = %q", got.ViewBox)
			}
			if got.Empty != tc.wantEmpty {
				t.Fatalf("Empty = %v", got.Empty)
			}
			if tc.wantEmpty {
				if got.Path != "" || got.HasLast {
					t.Fatalf("empty sparkline has geometry: %+v", got)
				}
				return
			}
			if strings.Count(got.Path, "M") != tc.wantMoves || len(got.Dots) != tc.wantDots || strings.Contains(got.Path, "L") != tc.wantL {
				t.Fatalf("path=%q dots=%d", got.Path, len(got.Dots))
			}
			if !got.HasLast || got.LastY < 0 || got.LastY > 32 || got.LastX < 0 || got.LastX > 120 {
				t.Fatalf("bad last point: %+v", got)
			}
		})
	}
}

func TestChartDateLabel(t *testing.T) {
	tests := map[string]string{
		"2026-01-05":           "Jan 5",
		"2026-12-28T00:00:00Z": "Dec 28",
		"not a date":           "not a date",
		"":                     "",
	}
	for in, want := range tests {
		if got := ChartDateLabel(in); got != want {
			t.Errorf("ChartDateLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChartPartialsRender(t *testing.T) {
	line := LineChart([]string{"Jan 2", "Jan 9"}, []ChartSeries{{Label: "Main", Class: "kpi-series-1", Values: []*float64{fp(90), nil}}}, fp(95), "%")
	line.Title = "Main pass rate"
	bar := BarChart([]string{"Jan 2"}, []ChartSeries{{Label: "Fail", Class: "kpi-series-2", Values: []*float64{fp(3)}}}, true, "")
	bar.Title = "Failures"
	spark := Sparkline([]*float64{fp(1), fp(2)})
	spark.Title = "Trend"
	empty := LineChart(nil, nil, nil, "")
	chrome := buildKPIChrome("/kpi/flaky", url.Values{"repo": {"mattermost/desktop"}, "window": {"14d"}}, []string{"mattermost/desktop", "mattermost/mattermost"}, []string{"ios"}, time.Unix(0, 0), time.Unix(7200, 0))

	tests := []struct {
		tmpl string
		data any
		want []string
	}{
		{"kpi-line-chart", line, []string{`role="img"`, `aria-label="Main pass rate"`, "<title>Jan 2 · Main: 90%</title>", "kpi-chart-target", "Target 95%", "kpi-legend-swatch kpi-series-1"}},
		{"kpi-line-chart", empty, []string{"No data for this period."}},
		{"kpi-bar-chart", bar, []string{"<rect", "kpi-bar-seg kpi-series-2", "Jan 2 · Fail: 3"}},
		{"kpi-sparkline", spark, []string{"<svg", "kpi-spark-line", `aria-label="Trend"`}},
		{"kpi-sparkline", Sparkline(nil), []string{"No trend data"}},
		{"kpi-chrome", chrome, []string{`aria-label="KPI sections"`, `aria-current="page"`, ">14d<", "Failure patterns", `data-kpi-filter="repo"`, `data-kpi-filter="platform"`, ">iOS<", ">Desktop<", "<time datetime="}},
		{"kpi-grade-pill", kpiGradePill(kpi.GradeResult{Status: kpi.GradeOffTrack}), []string{"Off track", "kpi-state-active"}},
		{"kpi-breadcrumb", []KPILink{{Label: "KPI", Href: "/kpi"}, {Label: "Test"}}, []string{`<a href="/kpi">KPI</a>`, `<span aria-current="page">Test</span>`}},
		{"kpi-cursor-pager", KPICursorPager{NextHref: "/kpi/flaky?cursor=abc"}, []string{`rel="next"`, "is-disabled"}},
		{"kpi-cursor-pager", KPICursorPager{}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.tmpl, func(t *testing.T) {
			var buf bytes.Buffer
			if err := pageTmpl.ExecuteTemplate(&buf, tc.tmpl, tc.data); err != nil {
				t.Fatalf("execute: %v", err)
			}
			out := buf.String()
			if strings.Contains(out, "ZgotmplZ") {
				t.Fatalf("unsafe value rejected by escaper:\n%s", out)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}
		})
	}
}
