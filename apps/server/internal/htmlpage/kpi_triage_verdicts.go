package htmlpage

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const (
	kpiTriageUnblocked = "unblocked"
	kpiTriageBlocked   = "blocked"

	kpiTriageLabelUnblocked = "Unblocked"
	kpiTriageLabelBlocked   = "Blocked"
)

// KPITriageVerdictView holds one AI-triage verdict row on the triage pages.
type KPITriageVerdictView struct {
	OutcomeLabel   string
	OutcomeClass   string
	NeedsReview    bool
	RawLabel       string
	ShowRawLabel   bool
	Reason         string
	DecidedBy      string
	ConfidenceText string
	Model          string
	Reused         bool
	PRNumber       int
	RepoShort      string
	Lane           string
	ShortSHA       string
	GitHubPRURL    string
	RunURL         string
	TestTitle      string
	ErrorText      string
	SignatureHref  string
	Summary        string
	TriageURL      string
	SummaryHref    string
	CreatedISO     string
	CreatedRel     string
}

func humanizeDecidedBy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ai":
		return "AI"
	case "rules+ai":
		return "Rules + AI"
	case "rules":
		return "Rules"
	default:
		return raw
	}
}

func kpiTriageDetailHref(reportGroupID string, persist url.Values) string {
	id := strings.TrimSpace(reportGroupID)
	if id == "" {
		return ""
	}
	return kpiQueryWith(kpiTriagePath+"/"+url.PathEscape(id), persist)
}

func buildKPITriageVerdictViews(
	persist url.Values,
	verdicts []kpi.PRTriageVerdictRow,
	now time.Time,
) []KPITriageVerdictView {
	views := make([]KPITriageVerdictView, 0, len(verdicts))
	for _, v := range verdicts {
		outcomeLabel, outcomeClass := humanizeVerdictLabel(v.Label), "kpi-badge kpi-verdict-badge"
		switch v.Outcome {
		case kpiTriageUnblocked:
			outcomeLabel = kpiTriageLabelUnblocked
			outcomeClass = kpiBadgeGood
		case kpiTriageBlocked:
			outcomeLabel = kpiTriageLabelBlocked
			outcomeClass = kpiBadgeBad
		}
		confText := ""
		if v.Confidence != nil {
			confText = fmt.Sprintf("%.0f%% confident", *v.Confidence*100)
		}
		var errClassPtr *string
		if v.ErrorClass != "" {
			ec := v.ErrorClass
			errClassPtr = &ec
		}
		errText := strings.TrimSpace(v.ErrorMessage)
		if errText != "" {
			_, _, errText = kpi.ClassifyAndSummarizeFailure(errClassPtr, errText)
		} else if errClassPtr != nil {
			errText = *errClassPtr
		}
		sigHref := ""
		if v.SignatureID != "" {
			sigHref = kpiQueryWith("/kpi/failures/"+url.PathEscape(v.SignatureID), persist)
		}
		triageURL := v.TriageURL
		createdISO, createdRel := formatKPITimestamp(v.CreatedAt, now)
		views = append(views, KPITriageVerdictView{
			OutcomeLabel:   outcomeLabel,
			OutcomeClass:   outcomeClass,
			NeedsReview:    v.NeedsReview,
			RawLabel:       v.Label,
			ShowRawLabel:   v.Label != verdictLabelCleared && v.Label != verdictLabelKeptRed && v.Label != "",
			Reason:         strings.TrimSpace(v.Rule),
			DecidedBy:      humanizeDecidedBy(v.DecidedBy),
			ConfidenceText: confText,
			Model:          v.Model,
			Reused:         v.Reused,
			PRNumber:       v.PRNumber,
			RepoShort:      friendlyRepoName(v.Repository),
			Lane:           v.Lane,
			ShortSHA:       shortSHA(v.CommitSHA),
			GitHubPRURL:    githubPRURL(v.Repository, v.PRNumber),
			RunURL:         safeRunHref(v.RunURL),
			TestTitle:      v.TestTitle,
			ErrorText:      errText,
			SignatureHref:  sigHref,
			Summary:        v.Summary,
			TriageURL:      safeExternalURL(&triageURL),
			SummaryHref:    kpiTriageDetailHref(v.ReportGroupID, persist),
			CreatedISO:     createdISO,
			CreatedRel:     createdRel,
		})
	}
	return views
}
