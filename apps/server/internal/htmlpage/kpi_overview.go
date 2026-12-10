package htmlpage

import (
	"cmp"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const (
	kpiOverviewPath       = "/kpi"
	kpiSparkMinPoints     = 4
	kpiMoMComparisonLabel = "Change"
)

type kpiMetricMeta struct {
	Key        string
	Slug       string
	Short      string
	Title      string
	Subtext    string
	Definition string
	Unit       string
}

var kpiMetricMetas = []kpiMetricMeta{
	{kpi.MetricMainPassRate, "main-pass", "Main pass", "Main pass rate", "", "Share of main-branch E2E runs where every test passed. Target 95% or more.", kpi.UnitPercent},
	{kpi.MetricFirstTryTestRate, "first-try", "First-try", "First-try test pass rate", "", "Share of tests that passed without a retry. Target 99% or more.", kpi.UnitPercent},
	{kpi.MetricPRFalseRedRate, "false-red", "False-red", "PR false-red rate", "", "Settled red PR runs caused by flakiness or shared failures. Target 5% or less.", kpi.UnitPercent},
	{kpi.MetricFlakyTestRate, "flaky", "Flaky rate", "Flaky test rate", "share of tests", "Share of tests with mixed pass/fail across at least 2 commits. Target 1.5% or less.", kpi.UnitPercent},
	{kpi.MetricPRRunTimeP50Ms, "run-time", "Run time", "PR run time (median)", "", "Median PR run duration across orchestrated repositories. Target 15 min or less.", kpi.UnitMs},
}

var (
	kpiTileCountRe = regexp.MustCompile(`(?i)(^|[^#\w])(\d{4,})(\s+(?:of|runs?|tests?|test results?|verdicts?|patterns?|commits?|settled|orchestrated|failures?)\b)`)
	kpiZeroBelowRe = regexp.MustCompile(`(?i)\b0 tests below limit\b`)
	kpiISODateRe   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	kpiRuleIDRe    = regexp.MustCompile(`(?i)^R-\d+$`)
	kpiTileWrapRe  = regexp.MustCompile(`^\d+(?:\.\d+)?%\s*\((.+)\)$`)
)

// KPIPanelErr is the inline error box for one degraded overview panel.
type KPIPanelErr struct {
	Title     string
	Message   string
	TimedOut  bool
	RetryHref string
}

// KPIRollup is the health strip above the KPI cards.
type KPIRollup struct {
	Period string
	Pills  []KPIGradePill
	Empty  bool
}

// KPIOverviewCard is one headline KPI card.
type KPIOverviewCard struct {
	Title          string
	Grade          KPIGradePill
	Value          string
	Sample         string
	NotTracked     bool
	Spark          SparklineData
	HasSpark       bool
	TargetText     string
	FillW          float64
	TargetX        float64
	FillClass      string
	GapText        string
	Comparison     string
	Direction      string
	DirectionClass string
	Href           string
}

// KPIScoreCell is one graded value in the scorecard and platform tables.
type KPIScoreCell struct {
	Plain bool
	Value string
	Note  string
	Grade KPIGradePill
}

// KPIMoMHeader is one month column header.
type KPIMoMHeader struct {
	Label   string
	Partial bool
}

// KPIMoMCell is one month value in the month-over-month table.
type KPIMoMCell struct {
	Value   string
	Samples string
	Class   string
}

// KPIMoMRow is one KPI row of the month-over-month table.
type KPIMoMRow struct {
	Title          string
	Subtext        string
	Target         string
	Cells          []KPIMoMCell
	Direction      string
	DirectionClass string
	Status         KPIGradePill
}

// KPIScorecardRow is one repository row of the scorecard.
type KPIScorecardRow struct {
	Name         string
	Meta         string
	Href         string
	Main         KPIScoreCell
	FirstTry     KPIScoreCell
	FalseRed     KPIScoreCell
	Flaky        KPIScoreCell
	RunTime      KPIScoreCell
	NotOrchestra bool
}

// KPIPlatformRow is one platform row of the platform comparison.
type KPIPlatformRow struct {
	Name     string
	Href     string
	Selected bool
	Runs     string
	Main     KPIScoreCell
	FirstTry KPIScoreCell
	FalseRed KPIScoreCell
	Flaky    KPIScoreCell
}

// KPITrendTable is the text alternative of the weekly trend chart.
type KPITrendTable struct {
	Caption string
	Headers []string
	Rows    []KPITrendRow
}

// KPITrendRow is one week of the trend table.
type KPITrendRow struct {
	Label string
	Cells []string
}

// KPIFailureItem is one entry in the top failures panel.
type KPIFailureItem struct {
	Category string
	State    string
	Summary  string
	Href     string
	Hits     string
	Spread   string
}

// KPIFlakyItem is one entry in the top flaky tests panel.
type KPIFlakyItem struct {
	Title   string
	Href    string
	Commits string
	Rate    string
	Repo    string
}

// KPITriageView is the AI triage summary panel.
type KPITriageView struct {
	Subtitle   string
	HasData    bool
	Unblocked  string
	Blocked    string
	Attention  string
	DecidedBy  string
	DetailHref string
}

// KPIOverviewPage is the view model for GET /kpi.
type KPIOverviewPage struct {
	Site  SiteInfo
	Title string

	Chrome    KPIChrome
	Notices   []string
	Subtitle  string
	WindowLbl string

	CardsErr   *KPIPanelErr
	Rollup     KPIRollup
	Cards      []KPIOverviewCard
	CardsEmpty bool

	TrendErr    *KPIPanelErr
	MetricTabs  []KPINavLink
	TrendTitle  string
	TrendDef    string
	Chart       LineChartData
	TrendTable  KPITrendTable
	HasTrendTbl bool

	MoMErr     *KPIPanelErr
	MoMMonths  []KPIMoMHeader
	MoMCompare string
	MoMRows    []KPIMoMRow

	ScoreErr  *KPIPanelErr
	Scorecard []KPIScorecardRow

	ShowPlatforms bool
	PlatformErr   *KPIPanelErr
	Platforms     []KPIPlatformRow
	PlatformRepo  string

	FailuresErr   *KPIPanelErr
	Failures      []KPIFailureItem
	FailuresLink  string
	FailuresLabel string

	FlakyErr   *KPIPanelErr
	Flaky      []KPIFlakyItem
	FlakyLink  string
	FlakyLabel string

	TriageErr  *KPIPanelErr
	Triage     KPITriageView
	TriageLink string
}

// kpiSyncQuery makes q agree with the sanitized filters so links never carry a rejected value.
func kpiSyncQuery(q url.Values, f kpi.FilterParams) {
	for k, v := range map[string]string{"app": f.App, "repo": f.Repo, "stage": f.Stage, "lane": f.Lane, "platform": f.Platform} {
		if v == "" {
			q.Del(k)
		} else {
			q.Set(k, v)
		}
	}
}

func kpiMetricMetaFor(key string) kpiMetricMeta {
	for _, m := range kpiMetricMetas {
		if m.Key == key {
			return m
		}
	}
	return kpiMetricMetas[0]
}

func kpiWindowLabel(w string) string {
	switch w {
	case kpi.Window7d:
		return "last 7 days"
	case kpi.Window14d:
		return "last 14 days"
	case kpi.Window30d, "":
		return "last 30 days"
	case kpi.Window90d:
		return "last 90 days"
	case kpi.Window6m:
		return "last 6 months"
	}
	return "last " + w
}

func kpiNum1(v float64) string {
	r := math.Round(v*10) / 10
	if r == 0 {
		r = 0
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

func kpiFinite(p *float64) (float64, bool) {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return 0, false
	}
	return *p, true
}

func kpiInt(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

func kpiIf(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func kpiDuration(v *float64) string {
	f, ok := kpiFinite(v)
	if !ok {
		return kpiDash
	}
	if math.Round(math.Abs(f)) == 0 {
		return "0s"
	}
	return formatDurationPrecise(int64(math.Round(math.Abs(f))))
}

func kpiGradeValue(g kpi.GradeResult, unit string) string {
	if _, ok := kpiFinite(g.Value); !ok {
		return kpiDash
	}
	if unit == kpi.UnitMs {
		return kpiDuration(g.Value)
	}
	return kpiNum1(*g.Value) + "%"
}

func kpiNormalizeDisplay(display string, v *float64) string {
	if v == nil {
		return kpiDash
	}
	if _, ok := kpiFinite(v); !ok {
		return kpiDash
	}
	t := strings.TrimSpace(display)
	if t == "" || strings.EqualFold(t, "n/a") {
		return kpiDash
	}
	if strings.HasSuffix(t, "%") {
		return kpiNum1(*v) + "%"
	}
	return t
}

func kpiGapText(s string) string {
	if s == "" {
		return ""
	}
	return kpiZeroBelowRe.ReplaceAllString(s, "at limit")
}

func kpiTileSample(label string) string {
	t := strings.TrimSpace(label)
	if t == "" {
		return ""
	}
	if m := kpiTileWrapRe.FindStringSubmatch(t); m != nil {
		t = strings.TrimSpace(m[1])
	}
	return kpiTileCountRe.ReplaceAllStringFunc(t, func(s string) string {
		m := kpiTileCountRe.FindStringSubmatch(s)
		n, err := strconv.Atoi(m[2])
		if err != nil {
			return s
		}
		return m[1] + kpiInt(n) + m[3]
	})
}

func kpiTargetText(t kpi.TargetSpec) string {
	if math.IsNaN(t.Threshold) || math.IsInf(t.Threshold, 0) {
		return kpiDash
	}
	suffix := " or less"
	if t.Direction == kpi.DirectionGTE {
		suffix = " or more"
	}
	if t.Unit == kpi.UnitMs {
		th := t.Threshold
		if th >= 60_000 && math.Mod(th, 60_000) == 0 {
			return strconv.Itoa(int(th/60_000)) + " min" + suffix
		}
		return kpiDuration(&th) + suffix
	}
	return strconv.FormatFloat(t.Threshold, 'f', -1, 64) + "%" + suffix
}

func kpiBarLayout(value *float64, t kpi.TargetSpec, metric string) (fill, target float64) {
	clamp := func(v float64) float64 {
		if math.IsNaN(v) || v <= 0 {
			return 0
		}
		return math.Min(100, math.Round(v*10)/10)
	}
	scaleMax := 100.0
	if t.Unit == kpi.UnitMs {
		th := t.Threshold
		if th <= 0 {
			th = 1
		}
		scaleMax = math.Max(1_200_000, th)
	} else {
		switch metric {
		case kpi.MetricPRFalseRedRate:
			scaleMax = math.Max(20, t.Threshold)
		case kpi.MetricFlakyTestRate:
			scaleMax = math.Max(8, t.Threshold)
		}
	}
	th := t.Threshold
	if t.Unit == kpi.UnitMs && th <= 0 {
		th = 1
	}
	if v, ok := kpiFinite(value); ok {
		fill = clamp(v / scaleMax * 100)
	}
	return fill, clamp(th / scaleMax * 100)
}

func kpiDirectionClass(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "improving", "faster":
		return "kpi-delta kpi-delta-good"
	case "worsening", "slower":
		return "kpi-delta kpi-delta-bad"
	}
	return "kpi-muted-text"
}

func kpiFillClass(s kpi.GradeStatus) string {
	switch s {
	case kpi.GradeOnTrack:
		return "kpi-fill-good"
	case kpi.GradeAtRisk:
		return "kpi-fill-warn"
	case kpi.GradeOffTrack:
		return "kpi-fill-bad"
	}
	return "kpi-fill-na"
}

func kpiPanelErr(title string, e *kpi.PanelError, retry string) *KPIPanelErr {
	if e == nil {
		return nil
	}
	return &KPIPanelErr{Title: title, Message: nonEmpty(e.Message, "Unable to load this section."), TimedOut: e.TimedOut, RetryHref: retry}
}

func kpiMergeHref(raw string, persist url.Values) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/kpi") || strings.HasPrefix(u.Path, "//") {
		return ""
	}
	q := url.Values{}
	for k, v := range persist {
		q[k] = slices.Clone(v)
	}
	for k, v := range u.Query() {
		q[k] = v
	}
	if len(q) == 0 {
		return u.Path
	}
	return u.Path + "?" + q.Encode()
}

func kpiScoreCell(g kpi.GradeResult, unit string) KPIScoreCell {
	display := kpiGradeValue(g, unit)
	gap := kpiGapText(g.GapText)
	if g.Status == kpi.GradeNotApplicable {
		return KPIScoreCell{Plain: true, Value: display, Note: nonEmpty(gap, g.Label)}
	}
	return KPIScoreCell{Grade: kpiGradePill(kpi.GradeResult{Status: g.Status, Label: display}), Note: gap}
}

func buildOverviewCard(c kpi.OverviewKpiCard, persist url.Values) KPIOverviewCard {
	notTracked := c.Grade.Status == kpi.GradeNotApplicable && c.Value == nil
	out := KPIOverviewCard{
		Title:      c.Title,
		Grade:      kpiGradePill(c.Grade),
		Value:      kpiNormalizeDisplay(c.DisplayValue, c.Value),
		Sample:     kpiTileSample(c.SampleLabel),
		NotTracked: notTracked,
		TargetText: kpiTargetText(c.Target),
		FillClass:  kpiFillClass(c.Grade.Status),
	}
	out.FillW, out.TargetX = kpiBarLayout(c.Value, c.Target, c.Metric)
	finite := 0
	for _, p := range c.Sparkline {
		if _, ok := kpiFinite(p); ok {
			finite++
		}
	}
	if finite >= kpiSparkMinPoints {
		out.Spark = Sparkline(c.Sparkline)
		out.Spark.Title = c.Title + " trend"
		out.HasSpark = true
	}
	if !notTracked {
		out.Href = kpiMergeHref(c.Href, persist)
		gl := strings.TrimSpace(strings.ToLower(c.Grade.Label))
		if ct := strings.TrimSpace(c.ComparisonText); ct != "" && strings.ToLower(ct) != gl {
			out.Comparison = ct
		}
		if d := strings.TrimSpace(c.DirectionLabel); d != "" && !strings.EqualFold(d, "unknown") && !strings.EqualFold(d, "no data") {
			out.Direction, out.DirectionClass = c.DirectionLabel, kpiDirectionClass(c.DirectionLabel)
		}
		out.GapText = kpiGapText(c.Grade.GapText)
	} else if g := kpiGapText(c.Grade.GapText); g != "" && !strings.EqualFold(strings.TrimSpace(g), strings.TrimSpace(c.Grade.Label)) {
		out.GapText = g
	}
	return out
}

func buildOverviewRollup(p *kpi.OverviewCardsPanel, window string) KPIRollup {
	var r kpi.OverviewHealthRollup
	if p != nil {
		r = p.HealthRollup
	}
	out := KPIRollup{Period: nonEmpty(r.PeriodLabel, kpiWindowLabel(window))}
	if r.OnTrack+r.AtRisk+r.OffTrack+r.NotApplicable == 0 {
		out.Empty = true
		out.Pills = []KPIGradePill{kpiGradePill(kpi.GradeResult{Status: kpi.GradeNotApplicable, Label: "No data yet"})}
		return out
	}
	out.Pills = []KPIGradePill{
		kpiGradePill(kpi.GradeResult{Status: kpi.GradeOnTrack, Label: strconv.Itoa(r.OnTrack) + " on track"}),
		kpiGradePill(kpi.GradeResult{Status: kpi.GradeAtRisk, Label: strconv.Itoa(r.AtRisk) + " at risk"}),
		kpiGradePill(kpi.GradeResult{Status: kpi.GradeOffTrack, Label: strconv.Itoa(r.OffTrack) + " off track"}),
	}
	if r.NotApplicable > 0 {
		out.Pills = append(out.Pills, kpiGradePill(kpi.GradeResult{Status: kpi.GradeNotApplicable, Label: strconv.Itoa(r.NotApplicable) + " not tracked"}))
	}
	return out
}

func kpiWeeklyValue(pt kpi.WeeklyTrendPoint, metric string) *float64 {
	switch metric {
	case kpi.MetricFirstTryTestRate:
		return pt.FirstTryTestRate
	case kpi.MetricPRFalseRedRate:
		return pt.PRFalseRedRate
	case kpi.MetricFlakyTestRate:
		return pt.FlakyTestRate
	case kpi.MetricPRRunTimeP50Ms:
		if v, ok := kpiFinite(pt.E2EP50Ms); ok {
			m := v / 60_000
			return &m
		}
		return nil
	}
	return pt.MainPassRate
}

func kpiWeeklyLabel(pt kpi.WeeklyTrendPoint) string {
	b := strings.TrimSpace(pt.BucketLabel)
	if b != "" && !strings.Contains(strings.ToLower(b), "partial") && !kpiISODateRe.MatchString(b) {
		return b
	}
	return ChartDateLabel(pt.WeekStart)
}

func kpiHasValue(pts []kpi.WeeklyTrendPoint, metric string) bool {
	return slices.ContainsFunc(pts, func(pt kpi.WeeklyTrendPoint) bool {
		_, ok := kpiFinite(kpiWeeklyValue(pt, metric))
		return ok
	})
}

type kpiTrendSeries struct {
	label  string
	byWeek map[string]*float64
}

func buildOverviewTrend(p *kpi.OverviewWeeklyTrendsPanel, meta kpiMetricMeta, repo string, target kpi.TargetSpec) (LineChartData, KPITrendTable) {
	unitSuffix := "%"
	if meta.Unit == kpi.UnitMs {
		unitSuffix = " min"
	}
	var tgt *float64
	if !math.IsNaN(target.Threshold) && !math.IsInf(target.Threshold, 0) {
		t := target.Threshold
		if meta.Unit == kpi.UnitMs {
			t /= 60_000
		}
		tgt = &t
	}
	if p == nil {
		return LineChart(nil, nil, nil, unitSuffix), KPITrendTable{}
	}

	var all []kpi.WeeklyTrendPoint
	var series []kpiTrendSeries
	add := func(label string, pts []kpi.WeeklyTrendPoint) {
		all = append(all, pts...)
		s := kpiTrendSeries{label: label, byWeek: map[string]*float64{}}
		for _, pt := range pts {
			s.byWeek[pt.WeekStart] = kpiWeeklyValue(pt, meta.Key)
		}
		series = append(series, s)
	}
	single := func(pts []kpi.WeeklyTrendPoint, label string) {
		if kpiHasValue(pts, meta.Key) {
			add(label, pts)
		}
	}

	if repo != "" || len(p.ByRepo) == 0 {
		pts, label := p.Overall, meta.Title
		if repo != "" {
			if i := slices.IndexFunc(p.ByRepo, func(r kpi.RepoWeeklyTrendSeries) bool { return repoMatchesParam(r.Repository, repo) }); i >= 0 {
				pts, label = p.ByRepo[i].Series, nonEmpty(p.ByRepo[i].DisplayName, meta.Title)
			}
		}
		single(pts, label)
	} else {
		var active []kpi.RepoWeeklyTrendSeries
		for _, r := range p.ByRepo {
			if kpiHasValue(r.Series, meta.Key) {
				active = append(active, r)
			}
		}
		if len(active) == 0 {
			single(p.Overall, meta.Title)
		} else {
			if len(p.Overall) > 0 {
				all = append(all, p.Overall...)
			} else {
				all = append(all, active[0].Series...)
			}
			for _, r := range active {
				name := nonEmpty(r.DisplayName, friendlyRepoName(r.Repository))
				add(name, r.Series)
			}
		}
	}
	if len(series) == 0 {
		return LineChart(nil, nil, nil, unitSuffix), KPITrendTable{}
	}

	labels := map[string]string{}
	var weeks []string
	for _, pt := range all {
		if _, ok := labels[pt.WeekStart]; !ok {
			weeks = append(weeks, pt.WeekStart)
			labels[pt.WeekStart] = kpiWeeklyLabel(pt)
		}
	}
	sort.Strings(weeks)

	xLabels := make([]string, len(weeks))
	for i, w := range weeks {
		xLabels[i] = labels[w]
	}
	chartSeries := make([]ChartSeries, len(series))
	tbl := KPITrendTable{Headers: []string{"Week"}}
	for i, s := range series {
		vals := make([]*float64, len(weeks))
		for j, w := range weeks {
			vals[j] = s.byWeek[w]
		}
		chartSeries[i] = ChartSeries{Label: s.label, Class: "kpi-series-" + strconv.Itoa(i%4+1), Values: vals}
		tbl.Headers = append(tbl.Headers, s.label)
	}
	for j := range weeks {
		row := KPITrendRow{Label: xLabels[j]}
		for _, s := range chartSeries {
			cell := kpiDash
			if v, ok := kpiFinite(s.Values[j]); ok {
				cell = kpiNum1(v) + unitSuffix
			}
			row.Cells = append(row.Cells, cell)
		}
		tbl.Rows = append(tbl.Rows, row)
	}
	return LineChart(xLabels, chartSeries, tgt, unitSuffix), tbl
}

func kpiMoMSampleUnit(metric string, n int) string {
	switch metric {
	case kpi.MetricFirstTryTestRate, kpi.MetricFlakyTestRate:
		return pluralWord(n, "test", "tests")
	}
	return pluralWord(n, "run", "runs")
}

func kpiMoMDirection(metric string, cur, prior *kpi.OverviewMoMCell) string {
	if prior == nil || prior.SampleSize <= 0 || prior.Value == nil {
		return "No prior period"
	}
	if cur == nil || cur.SampleSize < kpi.DefaultMinSampleSize || prior.SampleSize < kpi.DefaultMinSampleSize {
		return "Not enough data"
	}
	c, ok1 := kpiFinite(cur.Value)
	p, ok2 := kpiFinite(prior.Value)
	if !ok1 || !ok2 {
		return "No prior period"
	}
	if math.Abs(c-p) <= 1e-6 {
		return "Steady"
	}
	switch metric {
	case kpi.MetricPRRunTimeP50Ms:
		return kpiIf(c < p, "Faster", "Slower")
	case kpi.MetricPRFalseRedRate, kpi.MetricFlakyTestRate:
		return kpiIf(c < p, "Improving", "Worsening")
	}
	return kpiIf(c > p, "Improving", "Worsening")
}

func buildOverviewMoM(months []kpi.OverviewMoMRow, cards []kpi.OverviewKpiCard) ([]KPIMoMHeader, string, []KPIMoMRow) {
	if len(months) == 0 {
		return nil, kpiMoMComparisonLabel, nil
	}
	sorted := slices.Clone(months)
	slices.SortStableFunc(sorted, func(a, b kpi.OverviewMoMRow) int { return cmp.Compare(a.MonthKey, b.MonthKey) })
	headers := make([]KPIMoMHeader, len(sorted))
	var complete []int
	for i, m := range sorted {
		headers[i] = KPIMoMHeader{Label: m.MonthLabel, Partial: m.IsPartial}
		if !m.IsPartial {
			complete = append(complete, i)
		}
	}
	latest, prev := -1, -1
	if n := len(complete); n >= 1 {
		latest = complete[n-1]
	}
	if n := len(complete); n >= 2 {
		prev = complete[n-2]
	}
	compare := kpiMoMComparisonLabel
	if latest >= 0 && prev >= 0 {
		compare = sorted[prev].MonthLabel + " → " + sorted[latest].MonthLabel
	}
	defaults := kpi.DefaultTargets()
	cell := func(m kpi.OverviewMoMRow, key string) *kpi.OverviewMoMCell {
		for i := range m.Metrics {
			if m.Metrics[i].Metric == key {
				return &m.Metrics[i]
			}
		}
		return nil
	}
	rows := make([]KPIMoMRow, 0, len(kpiMetricMetas))
	for _, meta := range kpiMetricMetas {
		target, title := defaults[meta.Key], meta.Title
		for _, c := range cards {
			if c.Metric == meta.Key {
				target, title = c.Target, nonEmpty(c.Title, meta.Title)
			}
		}
		row := KPIMoMRow{Title: title, Subtext: meta.Subtext, Target: kpiTargetText(target)}
		for _, m := range sorted {
			c := cell(m, meta.Key)
			v := KPIMoMCell{Value: kpiDash}
			if c != nil {
				v.Value = kpiNormalizeDisplay(c.DisplayValue, c.Value)
				if c.SampleSize > 0 {
					v.Samples = kpiInt(c.SampleSize) + " " + kpiMoMSampleUnit(meta.Key, c.SampleSize)
				}
			}
			switch {
			case m.IsPartial:
				v.Class = "kpi-mom-partial"
			case m.IsCurrent:
				v.Class = "kpi-mom-current"
			}
			row.Cells = append(row.Cells, v)
		}
		var latestCell, priorCell *kpi.OverviewMoMCell
		if latest >= 0 {
			latestCell = cell(sorted[latest], meta.Key)
		}
		if prev >= 0 {
			priorCell = cell(sorted[prev], meta.Key)
		}
		row.Direction = kpiMoMDirection(meta.Key, latestCell, priorCell)
		row.DirectionClass = kpiDirectionClass(row.Direction)
		status := kpi.GradeResult{Status: kpi.GradeNotApplicable, Label: "No data"}
		if latestCell != nil {
			status = latestCell.Grade
		}
		row.Status = kpiGradePill(status)
		rows = append(rows, row)
	}
	return headers, compare, rows
}

func kpiAffectedPct(affected, rate *float64) string {
	if v, ok := kpiFinite(affected); ok {
		return kpiNum1(v) + "% of test runs"
	}
	if v, ok := kpiFinite(rate); ok {
		return kpiNum1(v/10) + "% of test runs"
	}
	return kpiDash
}

func kpiTriageReason(r string) string {
	t := strings.TrimSpace(r)
	switch l := strings.ToLower(t); {
	case t == "", l == "ai":
		return "AI"
	case l == "rules":
		return "Rules"
	case l == "rules+ai", l == "rules + ai":
		return "Rules + AI"
	case kpiRuleIDRe.MatchString(t):
		return "Rule " + strings.ToUpper(t)
	}
	return t
}

func buildOverviewTriage(d *kpi.OverviewTriagePanel, link string) KPITriageView {
	v := KPITriageView{Subtitle: "Automated PR failure verdicts", DetailHref: link}
	if d == nil {
		return v
	}
	v.Subtitle = kpiInt(d.TriagedPRs) + " " + pluralWord(d.TriagedPRs, "PR", "PRs") + " triaged · " + kpiInt(d.TotalVerdicts) + " " + pluralWord(d.TotalVerdicts, "verdict", "verdicts")
	if d.TotalVerdicts == 0 {
		return v
	}
	v.HasData = true
	v.Unblocked = kpiInt(d.UnblockedCount) + " " + pluralWord(d.UnblockedCount, "run", "runs")
	v.Blocked = kpiInt(d.BlockedCount) + " " + pluralWord(d.BlockedCount, "run", "runs")
	var attn []string
	if d.NeedsReviewCount > 0 {
		attn = append(attn, kpiInt(d.NeedsReviewCount)+" "+pluralWord(d.NeedsReviewCount, "needs", "need")+" review (low confidence, conflicting verdicts, or an unclear outcome)")
	}
	if d.ConflictCount > 0 {
		attn = append(attn, kpiInt(d.ConflictCount)+" "+pluralWord(d.ConflictCount, "conflict", "conflicts"))
	}
	v.Attention = strings.Join(attn, " · ")
	reasons := d.Reasons
	if len(reasons) == 0 {
		counts := map[string]int{}
		for _, r := range slices.Concat(d.UnblockReasons, d.BlockReasons) {
			counts[r.Reason] += r.Count
		}
		for k, n := range counts {
			reasons = append(reasons, kpi.TriageReasonCount{Reason: k, Count: n})
		}
		slices.SortFunc(reasons, func(a, b kpi.TriageReasonCount) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Reason, b.Reason))
		})
	}
	if len(reasons) > 4 {
		reasons = reasons[:4]
	}
	parts := make([]string, len(reasons))
	for i, r := range reasons {
		parts[i] = fmt.Sprintf("%s (%d)", kpiTriageReason(r.Reason), r.Count)
	}
	v.DecidedBy = strings.Join(parts, " · ")
	return v
}

// BuildKPIOverviewPage maps an OverviewResponse into the page view model. q is the sanitized
// request query; retry is the same-page URL used by the panel error boxes.
func BuildKPIOverviewPage(site SiteInfo, resp kpi.OverviewResponse, q url.Values, notices []string, now time.Time) KPIOverviewPage {
	persist := kpiPersistentQuery(q)
	retry := kpiQueryWith(kpiOverviewPath, q)
	window := resp.Filters.Window
	if persist.Get("window") == "" {
		persist.Set("window", nonEmpty(window, kpi.Window30d))
	}
	meta := kpiMetricMetaFor(resp.HighlightedMetric)
	defaults := kpi.DefaultTargets()

	var cards []kpi.OverviewKpiCard
	if resp.Cards.Data != nil {
		cards = resp.Cards.Data.Cards
	}
	target := defaults[meta.Key]
	for _, c := range cards {
		if c.Metric == meta.Key {
			target = c.Target
		}
	}

	page := KPIOverviewPage{
		Site:      site,
		Title:     "KPIs · Test System IO",
		Chrome:    buildKPIChrome(kpiOverviewPath, q, resp.FilterOptions.Repos, resp.FilterOptions.Platforms, resp.ComputedAt, now),
		Notices:   notices,
		WindowLbl: kpiWindowLabel(window),
		Subtitle:  "Five KPIs, each graded against a target.",
		CardsErr:  kpiPanelErr("KPI Summary Cards", resp.Cards.Error, retry),
		Rollup:    buildOverviewRollup(resp.Cards.Data, window),
	}
	if resp.SampleSize > 0 {
		page.Subtitle += " Based on " + kpiInt(resp.SampleSize) + " " + pluralWord(resp.SampleSize, "run", "runs") + " in the " + page.WindowLbl + "."
	}
	for _, c := range cards {
		page.Cards = append(page.Cards, buildOverviewCard(c, persist))
	}
	page.CardsEmpty = len(cards) == 0

	for _, m := range kpiMetricMetas {
		page.MetricTabs = append(page.MetricTabs, KPINavLink{Label: m.Short, Href: kpiQueryWith(kpiOverviewPath, q, "metric", m.Slug), Active: m.Key == meta.Key})
	}
	page.TrendErr = kpiPanelErr("Weekly KPI Trends", resp.WeeklyTrends.Error, retry)
	page.TrendTitle = meta.Title + " · " + page.WindowLbl
	page.TrendDef = meta.Definition
	page.Chart, page.TrendTable = buildOverviewTrend(resp.WeeklyTrends.Data, meta, resp.Filters.Repo, target)
	page.Chart.Title = meta.Title + " weekly trend across repositories, " + page.WindowLbl
	if !page.Chart.Empty {
		page.TrendTable.Caption = meta.Title + " weekly values by repository"
		page.HasTrendTbl = true
	}

	page.MoMErr = kpiPanelErr("Month over month", resp.MoMTable.Error, retry)
	if resp.MoMTable.Data != nil {
		page.MoMMonths, page.MoMCompare, page.MoMRows = buildOverviewMoM(resp.MoMTable.Data.Months, cards)
	}

	page.ScoreErr = kpiPanelErr("Repository scorecard", resp.Scorecard.Error, retry)
	if resp.Scorecard.Data != nil {
		for _, r := range resp.Scorecard.Data.Repos {
			row := KPIScorecardRow{
				Name:         nonEmpty(r.DisplayName, friendlyRepoName(r.Repository)),
				Href:         kpiQueryWith(kpiOverviewPath, persist, "repo", r.Repository, "platform", "", "lane", ""),
				Meta:         r.Repository + " · " + kpiIf(r.IsOrchestrated, "orchestrated", "test results only") + " · " + kpiInt(r.RunsCount) + " " + pluralWord(r.RunsCount, "run", "runs"),
				Main:         kpiScoreCell(r.MainPassRate, kpi.UnitPercent),
				FirstTry:     kpiScoreCell(r.FirstTryTestRate, kpi.UnitPercent),
				FalseRed:     kpiScoreCell(r.PRFalseRedRate, kpi.UnitPercent),
				Flaky:        kpiScoreCell(r.FlakyTestRate, kpi.UnitPercent),
				RunTime:      kpiScoreCell(r.PRRunTimeP50Ms, kpi.UnitMs),
				NotOrchestra: !r.IsOrchestrated && r.PRRunTimeP50Ms.Status == kpi.GradeNotApplicable,
			}
			page.Scorecard = append(page.Scorecard, row)
		}
	}

	var platforms []kpi.RepoPlatformRow
	if resp.PlatformComparison.Data != nil {
		platforms = *resp.PlatformComparison.Data
	}
	repo := resp.Filters.Repo
	page.ShowPlatforms = repo != "" && (resp.PlatformComparison.Error != nil || len(platforms) >= 2)
	if page.ShowPlatforms {
		page.PlatformRepo = friendlyRepoName(repo)
		page.PlatformErr = kpiPanelErr("Platform comparison", resp.PlatformComparison.Error, retry)
		for _, p := range platforms {
			selected := persist.Get("platform") == p.Platform
			next := p.Platform
			if selected {
				next = ""
			}
			page.Platforms = append(page.Platforms, KPIPlatformRow{
				Name:     formatPlatformLabel(p.Platform),
				Href:     kpiQueryWith(kpiOverviewPath, persist, "platform", next),
				Selected: selected,
				Runs:     kpiInt(p.RunsCount),
				Main:     kpiScoreCell(p.MainPassRate, kpi.UnitPercent),
				FirstTry: kpiScoreCell(p.FirstTryTestRate, kpi.UnitPercent),
				FalseRed: kpiScoreCell(p.PRFalseRedRate, kpi.UnitPercent),
				Flaky:    kpiScoreCell(p.FlakyTestRate, kpi.UnitPercent),
			})
		}
	}

	page.FailuresErr = kpiPanelErr("Where to act: failure patterns", resp.TopFailures.Error, retry)
	page.FailuresLink = kpiQueryWith("/kpi/failures", persist)
	page.FailuresLabel = "All 0 active patterns"
	if d := resp.TopFailures.Data; d != nil {
		page.FailuresLabel = "All " + kpiInt(d.TotalCount) + " active " + pluralWord(d.TotalCount, "pattern", "patterns")
		for _, it := range d.Items {
			spread := kpiAffectedPct(it.AffectedRunPct, it.RatePer1k)
			if it.TrendDirection != "" {
				spread += " · " + it.TrendDirection
			}
			page.Failures = append(page.Failures, KPIFailureItem{
				Category: nonEmpty(it.Category, "Failure"),
				State:    it.State,
				Summary:  it.ShortSummary,
				Href:     kpiQueryWith("/kpi/failures/"+url.PathEscape(it.SignatureID), persist),
				Hits:     kpiInt(it.OccurrenceCount),
				Spread:   spread,
			})
		}
	}

	page.FlakyErr = kpiPanelErr("Where to act: flaky tests", resp.TopFlaky.Error, retry)
	page.FlakyLink = kpiQueryWith("/kpi/flaky", persist)
	page.FlakyLabel = "All 0 flaky tests"
	if d := resp.TopFlaky.Data; d != nil {
		page.FlakyLabel = "All " + kpiInt(d.TotalCount) + " flaky " + pluralWord(d.TotalCount, "test", "tests")
		for _, it := range d.Items {
			page.Flaky = append(page.Flaky, KPIFlakyItem{
				Title:   it.FullTitle,
				Href:    kpiQueryWith("/kpi/tests/"+url.PathEscape(it.TestID), persist),
				Commits: kpiInt(it.FlakyCommitCount) + " of " + kpiInt(it.TotalCommitCount) + " " + pluralWord(it.TotalCommitCount, "commit", "commits"),
				Rate:    kpiNum1(it.FlakeRate) + "% flake rate · impact score " + kpiInt(it.ImpactScore),
				Repo:    friendlyRepoName(it.Repository),
			})
		}
	}

	page.TriageErr = kpiPanelErr("AI triage verdicts", resp.TriageSummary.Error, retry)
	page.TriageLink = kpiQueryWith("/kpi/triage", persist)
	page.Triage = buildOverviewTriage(resp.TriageSummary.Data, page.TriageLink)
	return page
}
