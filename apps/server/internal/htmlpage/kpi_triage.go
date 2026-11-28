package htmlpage

import (
	"html/template"
	"net/url"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

// KPITriageDetailPage is the view model for GET /kpi/triage/{report_group_id}.
type KPITriageDetailPage struct {
	Title              string
	Site               SiteInfo
	Breadcrumbs        []Crumb
	PRsHref            string
	Repository         string
	Branch             string
	ShortSHA           string
	CommitSHA          string
	Lane               string
	Framework          string
	Stage              string
	Status             string
	PRNumber           int
	GitHubPRURL        string
	GitHubCommitURL    string
	RunURL             string
	TriageURL          string
	CreatedISO         string
	CreatedRel         string
	HasWorkflowSummary bool
	RenderedSummary    template.HTML
	UnblockedCount     int
	BlockedCount       int
	OtherCount         int
	Verdicts           []KPITriageVerdictView
}

// BuildKPITriageDetailPage converts kpi.TriageGroupDetail into KPITriageDetailPage.
func BuildKPITriageDetailPage(
	site SiteInfo,
	detail kpi.TriageGroupDetail,
	now time.Time,
) KPITriageDetailPage {
	prsState := KPIFilterState{Repo: detail.Repository}
	prsHref := kpiHref("/kpi/prs", prsState, 1, "", false) + "#ai-triage"
	overviewHref := kpiHref("/kpi", KPIFilterState{}, 1, "", false)
	repoHref := kpiHref("/kpi/prs", prsState, 1, "", false)

	prNum := 0
	if detail.PRNumber != nil {
		prNum = *detail.PRNumber
	}

	crumbs := []Crumb{
		{Label: "KPIs", Href: overviewHref},
		{Label: "PR E2E", Href: repoHref},
	}
	if detail.Lane != "" {
		crumbs = append(crumbs, Crumb{Label: detail.Lane})
	} else {
		crumbs = append(crumbs, Crumb{Label: "Triage Summary"})
	}

	createdISO, createdRel := formatKPITimestamp(detail.CreatedAt, now)
	verdictViews := buildKPITriageVerdictViews(prsState, detail.Verdicts, now)

	var unblocked, blocked, other int
	for _, v := range detail.Verdicts {
		switch v.Outcome {
		case kpiTriageUnblocked:
			unblocked++
		case kpiTriageBlocked:
			blocked++
		default:
			other++
		}
	}

	triageURL := detail.TriageURL
	return KPITriageDetailPage{
		Title:              detail.Lane + " · Triage Summary · Test System IO",
		Site:               site,
		Breadcrumbs:        crumbs,
		PRsHref:            prsHref,
		Repository:         detail.Repository,
		Branch:             detail.Branch,
		ShortSHA:           shortSHA(detail.CommitSHA),
		CommitSHA:          detail.CommitSHA,
		Lane:               detail.Lane,
		Framework:          capitalizeFramework(detail.Framework),
		Stage:              detail.Stage,
		Status:             detail.Status,
		PRNumber:           prNum,
		GitHubPRURL:        githubPRURL(detail.Repository, prNum),
		GitHubCommitURL:    githubCommitURL(detail.Repository, detail.CommitSHA),
		RunURL:             safeRunHref(detail.RunURL),
		TriageURL:          safeExternalURL(&triageURL),
		CreatedISO:         createdISO,
		CreatedRel:         createdRel,
		HasWorkflowSummary: strings.TrimSpace(detail.TriageSummary) != "",
		RenderedSummary:    renderSafeTriageMarkdown(detail.TriageSummary),
		UnblockedCount:     unblocked,
		BlockedCount:       blocked,
		OtherCount:         other,
		Verdicts:           verdictViews,
	}
}

func kpiTriageDetailHref(reportGroupID string) string {
	id := strings.TrimSpace(reportGroupID)
	if id == "" {
		return ""
	}
	return "/kpi/triage/" + url.PathEscape(id)
}
