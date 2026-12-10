package htmlpage

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

const (
	kpiTestDetailPath = "/kpi/tests/"
	kpiJiraCreateURL  = "https://mattermost.atlassian.net/secure/CreateIssueDetails!init.jspa"
	kpiJiraMaxSigs    = 3
	kpiStripMax       = 30
	kpiLabelFlaky     = "Flaky"
	kpiLabelSkipped   = "Skipped"
)

// KPITestHero is the metadata card at the top of the test detail page.
type KPITestHero struct {
	StateClass   string
	StateLabel   string
	Where        string
	VerdictClass string
	VerdictLabel string
	Title        string
	Meta         string
	ReportHref   string
	FileURL      string
}

// KPITestTile is one of the four summary cards.
type KPITestTile struct {
	Title string
	Value string
	Hint  string
}

// KPITestSquare is one run in the history strip.
type KPITestSquare struct {
	Href      string
	Symbol    string
	Class     string
	AriaLabel string
	Title     string
}

// KPITestStrip is the run history strip.
type KPITestStrip struct {
	Title      string
	Items      []KPITestSquare
	HasSkipped bool
}

// KPITestFailure is one grouped failure signature.
type KPITestFailure struct {
	Category     string
	Hits         string
	RunsText     string
	VerdictClass string
	VerdictLabel string
	Href         string
	Summary      string
	Frame        string
}

// KPITestLane is one lane row of the where-it-flakes table.
type KPITestLane struct {
	Lane      string
	Where     string
	Runs      string
	Flaky     string
	FlakyWarn bool
	Rate      string
}

// KPITestRun is one recent run row.
type KPITestRun struct {
	WhenISO     string
	WhenRel     string
	Lane        string
	Platform    string
	PRLabel     string
	PRURL       string
	SHA         string
	ResultClass string
	ResultLabel string
	Attempts    string
	ReportHref  string
}

// KPITestJira is the prefilled Jira ticket shown in the dialog.
type KPITestJira struct {
	Summary string
	Body    string
	URL     string
}

// KPITestDetailPage is the view model for GET /kpi/tests/{id}.
type KPITestDetailPage struct {
	Site  SiteInfo
	Title string

	Chrome   KPIChrome
	Notices  []string
	BackHref string

	Hero      KPITestHero
	Tiles     []KPITestTile
	Strip     KPITestStrip
	Failures  []KPITestFailure
	Lanes     []KPITestLane
	Runs      []KPITestRun
	Jira      KPITestJira
	HasReport bool
}

func kpiTestState(state string, isFlaky bool) (class, label string) {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "new":
		return kpiBadgeBad, kpiIf(isFlaky, "New flaky", "New")
	case kpi.FlakyStateFixed:
		return kpiBadgeGood, "Fixed"
	case "flaky", "ongoing":
		return kpiBadgeWarn, kpiLabelFlaky
	case "known":
		return kpiBadgeNeutral, kpiIf(isFlaky, "Known flaky", "Known")
	}
	if isFlaky {
		return kpiBadgeWarn, kpiLabelFlaky
	}
	return kpiBadgeNeutral, nonEmpty(state, "Tracked")
}

func kpiTestVerdict(label string) (class, text string) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "unblocked", "cleared":
		return kpiBadgeGood, "Unblocked"
	case "blocked", "kept_red":
		return kpiBadgeBad, "Blocked"
	}
	return kpiBadgeWarn, nonEmpty(strings.TrimSpace(label), "Other")
}

func kpiTestOutcome(outcome string) (symbol, squareClass, badgeClass, label string) {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case statusPassed:
		return "✓", "kpi-run-sq kpi-run-ok", kpiBadgeGood, "Passed"
	case "flaky":
		return "↻", "kpi-run-sq kpi-run-flaky", kpiBadgeWarn, kpiLabelFlaky
	case "failed":
		return "✕", "kpi-run-sq kpi-run-bad", kpiBadgeBad, "Failed"
	}
	return "–", "kpi-run-sq kpi-run-skip", kpiBadgeNeutral, kpiLabelSkipped
}

func kpiAttemptsSummary(raw string) string {
	var statuses []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if i := strings.Index(p, ":"); i >= 0 {
			p = strings.TrimSpace(p[i+1:])
		}
		statuses = append(statuses, p)
	}
	n := len(statuses)
	if n == 0 {
		return kpiDash
	}
	if n == 1 {
		switch statuses[0] {
		case statusPassed:
			return "Passed first try"
		case "failed":
			return "Failed (1 attempt)"
		case "skipped":
			return kpiLabelSkipped
		}
	}
	last := statuses[n-1]
	if last == statusPassed && slices.Contains(statuses[:n-1], "failed") {
		return "Failed, then passed"
	}
	allAre := func(want string) bool {
		return !slices.ContainsFunc(statuses, func(s string) bool { return s != want })
	}
	if allAre("failed") {
		return kpiIf(n == 2, "Failed twice", "Failed all "+strconv.Itoa(n)+" attempts")
	}
	if allAre(statusPassed) {
		return "Passed"
	}
	parts := make([]string, n)
	for i, s := range statuses {
		parts[i] = "Attempt " + strconv.Itoa(i+1) + ": " + s
	}
	return strings.Join(parts, ", ")
}

func kpiShortMonthDay(t time.Time) string {
	if t.IsZero() {
		return kpiDash
	}
	return t.UTC().Format("Jan 2")
}

func kpiTestStrip(runs []kpi.TestDetailRunPoint) KPITestStrip {
	n := len(runs)
	s := KPITestStrip{Title: "Run history · last " + strconv.Itoa(kpiStripMax) + " runs"}
	switch {
	case n == 1:
		s.Title = "Run history · 1 run in window"
	case n > 1 && n < kpiStripMax:
		s.Title = "Run history · all " + strconv.Itoa(n) + " runs in window"
	}
	for i, r := range runs {
		symbol, class, _, label := kpiTestOutcome(r.Outcome)
		s.HasSkipped = s.HasSkipped || label == kpiLabelSkipped
		detail := label + " · " + r.Lane + " · " + r.ShortSHA
		if r.GHPRNumber != nil {
			detail += " · PR #" + strconv.Itoa(*r.GHPRNumber)
		}
		s.Items = append(s.Items, KPITestSquare{
			Href:      safeRunHref(r.ReportURL),
			Symbol:    symbol,
			Class:     class,
			AriaLabel: "Run " + strconv.Itoa(i+1) + " of " + strconv.Itoa(n) + ": " + detail,
			Title:     detail + " (" + kpiShortMonthDay(r.CreatedAt) + ")",
		})
	}
	return s
}

func kpiTestFailures(groups []kpi.TestDetailFailureGroup, persist url.Values) []KPITestFailure {
	out := make([]KPITestFailure, 0, len(groups))
	for _, g := range groups {
		f := KPITestFailure{
			Category: nonEmpty(g.Category, "Failure"),
			Hits:     kpiInt(g.OccurrenceCount) + " " + pluralWord(g.OccurrenceCount, "hit", "hits"),
			RunsText: kpiInt(g.OccurrenceCount) + " " + pluralWord(g.OccurrenceCount, "run", "runs"),
			Summary:  verdicts.RedactString(nonEmpty(g.ShortSummary, g.NormalizedMessage)),
			Frame:    verdicts.RedactString(nonEmpty(shortFrameLocation(derefString(g.TopFrame)), derefString(g.ErrorClass))),
		}
		if g.SignatureID != "" {
			f.Href = kpiQueryWith("/kpi/failures/"+url.PathEscape(g.SignatureID), persist)
		}
		if g.LatestVerdictLabel != nil && *g.LatestVerdictLabel != "" {
			f.VerdictClass, f.VerdictLabel = kpiTestVerdict(*g.LatestVerdictLabel)
		}
		out = append(out, f)
	}
	return out
}

func kpiTestLanes(rows []kpi.TestDetailLaneRow) []KPITestLane {
	out := make([]KPITestLane, 0, len(rows))
	for _, r := range rows {
		out = append(out, KPITestLane{
			Lane:      r.Lane,
			Where:     r.Stage + kpiIf(r.Platform != "", " · "+r.Platform, ""),
			Runs:      kpiInt(r.RunsCount),
			Flaky:     kpiInt(r.FlakyCount),
			FlakyWarn: r.FlakyCount > 0,
			Rate:      kpiGradeValue(kpi.GradeResult{Value: r.FlakeRate}, kpi.UnitPercent),
		})
	}
	return out
}

func kpiTestRuns(runs []kpi.TestDetailRunPoint, now time.Time) []KPITestRun {
	out := make([]KPITestRun, 0, len(runs))
	for _, r := range runs {
		_, _, class, label := kpiTestOutcome(r.Outcome)
		row := KPITestRun{
			Lane:        r.Lane,
			Platform:    r.Platform,
			PRLabel:     kpiIf(r.GHPRNumber != nil, "#"+strconv.Itoa(derefInt(r.GHPRNumber)), r.Branch),
			SHA:         r.ShortSHA,
			ResultClass: class,
			ResultLabel: label,
			Attempts:    kpiAttemptsSummary(r.AttemptsSummary),
			ReportHref:  safeRunHref(r.ReportURL),
		}
		if r.GHPRNumber != nil {
			row.PRURL = safeExternalURL(&r.GitHubPRURL)
		}
		row.WhenISO, row.WhenRel = formatKPITimestamp(r.CreatedAt, now)
		out = append(out, row)
	}
	return out
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func kpiJiraSummary(resp kpi.TestDetailResponse) string {
	prefix := ""
	if z := derefString(resp.ZephyrKey); z != "" {
		prefix = z + ": "
	}
	return "[Flaky E2E] " + prefix + resp.FullTitle
}

func kpiJiraBody(resp kpi.TestDetailResponse, failures []KPITestFailure, reportURL string) string {
	s := resp.Summary
	rate := "N/A"
	if v, ok := kpiFinite(s.FlakeRate); ok {
		rate = kpiNum1(v) + "%"
	}
	lines := []string{"Test: " + resp.FullTitle}
	if z := derefString(resp.ZephyrKey); z != "" {
		lines = append(lines, "Zephyr: "+z)
	}
	lines = append(lines,
		"Repository: "+friendlyRepoName(resp.Repository)+" ("+resp.Repository+")",
		"File: "+resp.File,
		"Framework: "+resp.Framework,
		"Flake rate: "+rate+" ("+kpiInt(s.FlakyCommits)+" of "+kpiInt(s.TotalCommits)+" "+pluralWord(s.TotalCommits, "commit", "commits")+", "+
			kpiInt(s.RunsAffected)+" "+pluralWord(s.RunsAffected, "run", "runs")+" affected)",
	)
	if len(failures) > 0 {
		lines = append(lines, "", "Top failure signatures:")
		for _, f := range failures[:min(len(failures), kpiJiraMaxSigs)] {
			lines = append(lines, "- ["+f.Category+"] "+f.Summary+" ("+f.RunsText+")")
		}
	}
	if reportURL != "" {
		lines = append(lines, "", "Latest report: "+reportURL)
	}
	lines = append(lines, "TSIO Test ID: "+resp.TestID)
	return strings.Join(lines, "\n")
}

func kpiJiraURL(summary, body string) string {
	v := url.Values{}
	v.Set("issuetype", "1")
	v.Set("summary", summary)
	v.Set("description", body)
	return kpiJiraCreateURL + "?" + v.Encode()
}

// BuildKPITestDetailPage maps a TestDetailResponse into the page view model. q is the request
// query already synced to the sanitized scope filters; origin prefixes the latest report path
// in the Jira description and may be empty.
func BuildKPITestDetailPage(site SiteInfo, resp kpi.TestDetailResponse, q url.Values, notices []string, origin string, now time.Time) KPITestDetailPage {
	qq := url.Values{}
	for k, v := range q {
		qq[k] = slices.Clone(v)
	}
	window := nonEmpty(resp.Filters.Window, kpi.Window30d)
	qq.Set("window", window)
	persist := kpiPersistentQuery(qq)
	path := kpiTestDetailPath + url.PathEscape(resp.TestID)
	s := resp.Summary

	title := nonEmpty(resp.FullTitle, resp.TestKey)
	page := KPITestDetailPage{
		Site:     site,
		Title:    title + " · KPIs · Test System IO",
		Chrome:   buildKPIChrome(path, qq, nil, nil, resp.ComputedAt, now),
		Notices:  slices.Clone(notices),
		BackHref: kpiQueryWith("/kpi/flaky", persist),
		Strip:    kpiTestStrip(resp.RunHistory),
		Failures: kpiTestFailures(resp.HowItFails, persist),
		Lanes:    kpiTestLanes(resp.WhereItFlakes),
		Runs:     kpiTestRuns(resp.RecentRuns, now),
	}

	where := friendlyRepoName(resp.Repository) + " · " + resp.Framework
	if resp.App != "" && resp.App != resp.Repository && friendlyAppName(resp.App) != friendlyRepoName(resp.Repository) {
		where += " · " + resp.App
	}
	hero := KPITestHero{
		Where:   where,
		Title:   title,
		FileURL: safeExternalURL(&resp.GitHubFileURL),
	}
	hero.StateClass, hero.StateLabel = kpiTestState(resp.State, resp.IsFlaky)
	if resp.LatestVerdictLabel != nil && *resp.LatestVerdictLabel != "" {
		hero.VerdictClass, hero.VerdictLabel = kpiTestVerdict(*resp.LatestVerdictLabel)
	}
	meta := []string{resp.File, resp.Repository}
	if z := derefString(resp.ZephyrKey); z != "" {
		meta = append(meta, z)
	}
	hero.Meta = strings.Join(slices.DeleteFunc(meta, func(m string) bool { return m == "" }), " · ")
	reportURL := ""
	if len(page.Runs) > 0 {
		hero.ReportHref = page.Runs[0].ReportHref
		if hero.ReportHref != "" {
			reportURL = origin + hero.ReportHref
		}
	}
	page.Hero = hero

	commits := kpiInt(s.FlakyCommits) + " of " + kpiInt(s.TotalCommits) + " " + pluralWord(s.TotalCommits, "commit", "commits") + " flaky (the test both passed and failed on the same commit)"
	first := KPITestTile{Title: "First flaky", Value: "None", Hint: "No flaky commits in window"}
	last := KPITestTile{Title: "Last flaky", Value: "None", Hint: "No flaky commits in window"}
	if s.FirstFlakyAt != nil {
		first.Value, first.Hint = kpiShortMonthDay(*s.FirstFlakyAt), "First flaky in window"
	}
	if s.LastFlakyAt != nil {
		_, last.Value = formatKPITimestamp(*s.LastFlakyAt, now)
		last.Hint = kpiInt(s.FlakyCount) + " flaky · " + kpiInt(s.FailCount) + " failed"
	}
	page.Tiles = []KPITestTile{
		{Title: "Flaky commit rate", Value: kpiGradeValue(kpi.GradeResult{Value: s.FlakeRate}, kpi.UnitPercent), Hint: commits},
		{Title: "CI runs affected", Value: kpiInt(s.RunsAffected), Hint: kpiInt(s.TotalRuns) + " total " + pluralWord(s.TotalRuns, "run", "runs") + " · " + kpiWindowLabel(window)},
		first,
		last,
	}

	page.Jira.Summary = kpiJiraSummary(resp)
	page.Jira.Body = kpiJiraBody(resp, page.Failures, reportURL)
	page.Jira.URL = kpiJiraURL(page.Jira.Summary, page.Jira.Body)
	return page
}

func kpiRequestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	if r.Host == "" {
		return ""
	}
	origin := (&url.URL{Scheme: scheme, Host: r.Host}).String()
	return safeExternalURL(&origin)
}

func writeKPITestDetailError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if errors.Is(err, kpi.ErrNotFound) {
		http.Error(w, "test not found", http.StatusNotFound)
		return
	}
	handleKPIHTMLError(w, logger, "htmlpage kpi test detail failed", "failed to load test detail", err)
}

// ServeKPITestDetail serves GET /kpi/tests/{id}.
func (h *Handler) ServeKPITestDetail(w http.ResponseWriter, r *http.Request) {
	if h.KPI == nil || h.KPI.Pool == nil {
		http.Error(w, "kpi pages unavailable", http.StatusServiceUnavailable)
		return
	}
	testID, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		http.Error(w, "invalid test id", http.StatusBadRequest)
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

	resp, err := h.KPI.QueryTestDetail(ctx, testID, sq.Filters)
	if err != nil {
		writeKPITestDetailError(w, h.Logger, err)
		return
	}
	notices := slices.Clone(sq.Notices)
	for _, n := range resp.Notices {
		kpi.AppendNoticeUnique(&notices, n)
	}
	html, err := RenderKPITestDetail(BuildKPITestDetailPage(h.Site, resp, q, notices, kpiRequestOrigin(r), now))
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi test detail render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	// The Jira body embeds the request origin; keep shared caches from serving one scheme's copy for another.
	w.Header().Set("Vary", "X-Forwarded-Proto")
	writeKPIHTML(w, html)
}
