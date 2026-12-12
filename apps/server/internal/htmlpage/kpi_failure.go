package htmlpage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

// KPIFailureHero is the metadata card at the top of the failure detail page.
type KPIFailureHero struct {
	StateLabel    string
	StateClass    string
	Category      string
	LastISO       string
	LastRel       string
	Title         string
	Message       string
	Meta          string
	Sample        string
	LatestRunHref string
}

// KPIFailureImpact is the impact card.
type KPIFailureImpact struct {
	Hits      string
	Spread    string
	Trailing  string
	Rate      string
	LowSample bool
}

// KPIFailureFirstSeenView describes where a failure signature was first observed (no author names).
type KPIFailureFirstSeenView struct {
	HasData   bool
	ISO       string
	Rel       string
	Repo      string
	Lane      string
	Branch    string
	ShortSHA  string
	CommitURL string
	RunHref   string
	PRNumber  int
	PRURL     string
	PRLinks   []KPILink
}

// KPIFailureVerdictView holds non-sensitive latest triage metadata.
type KPIFailureVerdictView struct {
	Label     string
	Class     string
	Summary   string
	Meta      string
	TriageURL string
	ISO       string
	Rel       string
}

// KPIFailureTestRow summarizes one affected test.
type KPIFailureTestRow struct {
	Title     string
	Href      string
	Meta      string
	Repo      string
	Framework string
	Fails     string
	Runs      string
	LastISO   string
	LastRel   string
}

// KPIFailureRepoRow summarizes one affected repository.
type KPIFailureRepoRow struct {
	Repo   string
	App    string
	Lanes  []string
	Hits   string
	CIRuns string
	Runs   string
	Rate   string
}

// KPIFailureDetailPage is the view model for GET /kpi/failures/{id}.
type KPIFailureDetailPage struct {
	Site  SiteInfo
	Title string

	Chrome   KPIChrome
	Notices  []string
	BackHref string

	Hero      KPIFailureHero
	Impact    KPIFailureImpact
	FirstSeen KPIFailureFirstSeenView
	Verdict   *KPIFailureVerdictView

	Chart         BarChartData
	ChartTable    KPITrendTable
	HasChartTable bool
	ChartSub      string

	Tests          []KPIFailureTestRow
	TestsSub       string
	TestsTruncated string
	Repos          []KPIFailureRepoRow
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func kpiFailureDaily(series []kpi.FailureDailyPoint, label, windowLbl string) (BarChartData, KPITrendTable) {
	tbl := KPITrendTable{Caption: "Daily failure activity counts", Headers: []string{"Date", "Occurrences", "Test runs"}}
	observed := slices.ContainsFunc(series, func(p kpi.FailureDailyPoint) bool { return p.OccurrenceCount > 0 || p.AffectedTestRuns > 0 })
	if !observed {
		return BarChart(nil, nil, false, ""), tbl
	}
	labels := make([]string, len(series))
	vals := make([]*float64, len(series))
	for i, p := range series {
		labels[i] = ChartDateLabel(p.Date)
		v := float64(p.OccurrenceCount)
		vals[i] = &v
		tbl.Rows = append(tbl.Rows, KPITrendRow{Label: labels[i], Cells: []string{kpiInt(p.OccurrenceCount), kpiInt(p.AffectedTestRuns)}})
	}
	chart := BarChart(labels, []ChartSeries{{Label: "Occurrences", Class: "kpi-series-1", Values: vals}}, false, "")
	chart.Title = "Daily failure occurrences for " + label + ", " + windowLbl
	return chart, tbl
}

func kpiFailureFirstSeen(fs kpi.FailureFirstSeen, prs []int, singleRepo string, now time.Time) KPIFailureFirstSeenView {
	repo, sha := derefString(fs.Repository), derefString(fs.CommitSHA)
	v := KPIFailureFirstSeenView{
		HasData:   !fs.FirstSeenAt.IsZero(),
		Repo:      friendlyRepoName(repo),
		Lane:      derefString(fs.Lane),
		Branch:    derefString(fs.Branch),
		ShortSHA:  shortSHA(sha),
		CommitURL: githubCommitURL(repo, sha),
		RunHref:   safeRunHref(fs.RunURL),
	}
	v.ISO, v.Rel = formatKPITimestamp(fs.FirstSeenAt, now)
	if fs.GHPRNumber != nil && *fs.GHPRNumber > 0 {
		v.PRNumber = *fs.GHPRNumber
		v.PRURL = githubPRURL(repo, v.PRNumber)
	}
	for _, n := range prs {
		if n == v.PRNumber {
			continue
		}
		v.PRLinks = append(v.PRLinks, KPILink{Label: fmt.Sprintf("PR #%d", n), Href: githubPRURL(singleRepo, n)})
	}
	return v
}

func kpiFailureVerdict(v *kpi.FailureVerdict, now time.Time) *KPIFailureVerdictView {
	if v == nil {
		return nil
	}
	out := &KPIFailureVerdictView{
		Summary:   verdicts.RedactString(derefString(v.Summary)),
		TriageURL: safeExternalURL(v.TriageURL),
	}
	out.Class, out.Label = kpiTestVerdict(v.Label)
	var meta []string
	for _, s := range []string{derefString(v.Rule), humanizeDecidedBy(derefString(v.DecidedBy)), derefString(v.Model)} {
		if s != "" {
			meta = append(meta, s)
		}
	}
	if v.Confidence != nil {
		pct := *v.Confidence * 100
		if *v.Confidence > 1 {
			pct = *v.Confidence
		}
		meta = append(meta, fmt.Sprintf("%.0f%%", pct))
	}
	out.Meta = strings.Join(meta, " · ")
	out.ISO, out.Rel = formatKPITimestamp(v.CreatedAt, now)
	return out
}

func kpiFailureTests(src []kpi.FailureAffectedTest, persist url.Values, now time.Time) []KPIFailureTestRow {
	rows := make([]KPIFailureTestRow, 0, len(src))
	for _, t := range src {
		meta := t.File
		if z := derefString(t.ZephyrKey); z != "" {
			meta += kpiIf(meta != "", " · ", "") + z
		}
		row := KPIFailureTestRow{
			Title:     verdicts.RedactString(nonEmpty(t.FullTitle, t.TestKey)),
			Meta:      meta,
			Repo:      friendlyRepoName(t.Repository),
			Framework: t.Framework,
			Fails:     kpiInt(t.FailCount),
			Runs:      kpiInt(t.RunCount),
		}
		if t.TestID != "" {
			row.Href = kpiQueryWith(kpiTestDetailPath+url.PathEscape(t.TestID), persist)
		}
		row.LastISO, row.LastRel = formatKPITimestamp(t.LastSeenAt, now)
		rows = append(rows, row)
	}
	return rows
}

func kpiFailureRepos(src []kpi.FailureAffectedRepo) []KPIFailureRepoRow {
	rows := make([]KPIFailureRepoRow, 0, len(src))
	for _, r := range src {
		row := KPIFailureRepoRow{
			Repo:   friendlyRepoName(r.Repository),
			Lanes:  r.Lanes,
			Hits:   kpiInt(r.OccurrenceCount),
			CIRuns: kpiInt(r.GroupCount),
			Runs:   kpiInt(r.AffectedRuns),
			Rate:   kpiAffectedPct(r.AffectedRunPct, r.RatePer1k),
		}
		if r.App != "" && friendlyAppName(r.App) != row.Repo {
			row.App = friendlyAppName(r.App)
		}
		rows = append(rows, row)
	}
	return rows
}

// BuildKPIFailureDetailPage maps a FailureDetailResponse into the page view model. q is the
// request query already synced to the sanitized scope filters.
func BuildKPIFailureDetailPage(site SiteInfo, resp kpi.FailureDetailResponse, q url.Values, notices []string, now time.Time) KPIFailureDetailPage {
	qq := url.Values{}
	for k, v := range q {
		qq[k] = slices.Clone(v)
	}
	window := nonEmpty(resp.Filters.Window, kpi.Window30d)
	qq.Set("window", window)
	persist := kpiPersistentQuery(qq)
	windowLbl := kpiWindowLabel(window)
	path := kpiFailuresPath + "/" + url.PathEscape(nonEmpty(resp.CanonicalSignatureID, resp.RequestedSignatureID))

	summary := kpiFailureSummaryText(resp.ShortSummary, resp.NormalizedMessage)
	page := KPIFailureDetailPage{
		Site:     site,
		Title:    summary + " · KPIs · Test System IO",
		Chrome:   buildKPIChrome(path, qq, nil, nil, resp.ComputedAt, now),
		Notices:  slices.Clone(notices),
		BackHref: kpiQueryWith(kpiFailuresPath, persist),
		Tests:    kpiFailureTests(resp.AffectedTests, persist, now),
		Repos:    kpiFailureRepos(resp.AffectedRepos),
		TestsSub: "Tests that hit this failure signature, " + windowLbl,
	}
	if len(resp.MergedSignatureIDs) > 1 {
		page.Notices = append(page.Notices, fmt.Sprintf("This pattern combines %d merged error signatures into one canonical group.", len(resp.MergedSignatureIDs)))
	}
	if resp.AffectedTestsTruncated {
		page.TestsTruncated = fmt.Sprintf("Showing top %s of %s affected %s in this window.",
			kpiInt(resp.AffectedTestsLimit), kpiInt(resp.AffectedTestCount), pluralWord(resp.AffectedTestCount, "test", "tests"))
	}

	hero := KPIFailureHero{
		Category:      resp.Category,
		Title:         summary,
		Message:       kpi.StripLastLogLines(verdicts.RedactString(resp.NormalizedMessage)),
		LatestRunHref: safeRunHref(resp.LatestRunURL),
	}
	hero.StateLabel, hero.StateClass = mapFailureStateBadge(resp.State, resp.QuietDays)
	if resp.LastSeenAt != nil {
		hero.LastISO, hero.LastRel = formatKPITimestamp(*resp.LastSeenAt, now)
	} else {
		hero.LastRel = kpiNotAvailable
	}
	var meta []string
	for _, s := range []string{derefString(resp.ErrorClass), derefString(resp.TopFrame)} {
		if s != "" {
			meta = append(meta, verdicts.RedactString(s))
		}
	}
	hero.Meta = strings.Join(meta, " · ")
	if sm := strings.TrimSpace(derefString(resp.SampleMessage)); sm != "" && sm != strings.TrimSpace(resp.NormalizedMessage) {
		hero.Sample = verdicts.RedactString(kpi.StripLastLogLines(sm))
	}
	page.Hero = hero

	rate, low := formatFailureRate(resp.RatePer1k, resp.OccurrenceCount, resp.AffectedTestRuns)
	page.Impact = KPIFailureImpact{
		Hits: kpiInt(resp.OccurrenceCount) + " " + pluralWord(resp.OccurrenceCount, "hit", "hits"),
		Spread: kpiInt(resp.GroupCount) + " CI " + pluralWord(resp.GroupCount, "run", "runs") + " · " +
			kpiInt(resp.AffectedTestCount) + " " + pluralWord(resp.AffectedTestCount, "test", "tests") + " · " +
			kpiAffectedPct(resp.AffectedRunPct, resp.RatePer1k),
		Trailing: "Last 7 days: " + kpiInt(resp.Occurrences7d) + " " + pluralWord(resp.Occurrences7d, "hit", "hits") +
			" across " + kpiInt(resp.GroupCount7d) + " CI " + pluralWord(resp.GroupCount7d, "run", "runs") +
			" (" + kpiInt(resp.AffectedRuns7d) + " test " + pluralWord(resp.AffectedRuns7d, "run", "runs") + ")",
		Rate:      rate,
		LowSample: low,
	}
	singleRepo := ""
	if len(resp.AffectedRepos) == 1 {
		singleRepo = resp.AffectedRepos[0].Repository
	}
	page.FirstSeen = kpiFailureFirstSeen(resp.FirstSeen, resp.PRNumbers, singleRepo, now)
	page.Verdict = kpiFailureVerdict(resp.LatestVerdict, now)
	page.Chart, page.ChartTable = kpiFailureDaily(resp.DailySeries, summary, windowLbl)
	page.HasChartTable = !page.Chart.Empty
	page.ChartSub = "Daily failure occurrences, " + windowLbl + ". UTC days."
	return page
}

func writeKPIFailureDetailError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if errors.Is(err, kpi.ErrNotFound) {
		http.Error(w, "failure signature not found", http.StatusNotFound)
		return
	}
	handleKPIHTMLError(w, logger, "htmlpage kpi failure detail failed", "failed to load failure signature", err)
}

// ServeKPIFailureDetail serves GET /kpi/failures/{id}.
func (h *Handler) ServeKPIFailureDetail(w http.ResponseWriter, r *http.Request) {
	if h.KPI == nil || h.KPI.Pool == nil {
		http.Error(w, "kpi pages unavailable", http.StatusServiceUnavailable)
		return
	}
	sigID, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		http.Error(w, "invalid failure signature id", http.StatusBadRequest)
		return
	}
	q, err := parseRawQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	now := h.KPI.NowTime()
	sq := kpi.ParseKPIQuery(q, now, kpi.AllowlistOptions{DefaultWindow: kpi.Window30d})
	if sq.Filters.Repo != "" {
		h.KPI.ValidateRepoFilter(ctx, &sq.Filters, &sq.Notices)
	}
	kpiSyncQuery(q, sq.Filters)

	resp, err := h.KPI.QueryFailureDetail(ctx, sigID, sq.Filters)
	if err != nil {
		writeKPIFailureDetailError(w, h.Logger, err)
		return
	}
	notices := slices.Clone(sq.Notices)
	for _, n := range resp.Notices {
		kpi.AppendNoticeUnique(&notices, n)
	}
	html, err := RenderKPIFailureDetail(BuildKPIFailureDetailPage(h.Site, resp, q, notices, now))
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi failure detail render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeKPIHTML(w, html)
}
