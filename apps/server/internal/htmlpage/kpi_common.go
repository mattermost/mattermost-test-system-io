package htmlpage

import (
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const (
	kpiNotAvailable       = "N/A"
	kpiDash               = "—"
	kpiBadgeGood          = "kpi-badge kpi-state-quiet"
	kpiBadgeWarn          = "kpi-badge kpi-reason-elsewhere"
	kpiBadgeBad           = "kpi-badge kpi-state-active"
	kpiBadgeNeutral       = "kpi-badge kpi-badge-neutral"
	kpiMinRunsForPer1k    = 50
	repoMattermostWeb     = "mattermost/mattermost"
	repoMattermostMobile  = "mattermost/mattermost-mobile"
	repoMattermostDesktop = "mattermost/desktop"
	appMattermost         = "mattermost"
	appMobile             = "mobile"
	appDesktop            = "desktop"
	kpiPathOverview       = "/kpi"
)

// KPIFilterOption represents one <option> in a KPI filter or sort dropdown.
type KPIFilterOption struct {
	Value    string
	Label    string
	Selected bool
}

// KPIChartBar represents a single vertical bar in an inline SVG chart.
type KPIChartBar struct {
	Label      string
	FullDate   string
	ValueText  string
	TestRuns   int
	RateText   string
	Tooltip    string
	X          int
	Y          int
	Width      int
	Height     int
	ColorClass string
}

func repoMatchesParam(repo, param string) bool {
	if param == "" {
		return false
	}
	if strings.EqualFold(repo, param) {
		return true
	}
	if !strings.Contains(param, "/") {
		return strings.HasSuffix(strings.ToLower(repo), "/"+strings.ToLower(param))
	}
	return false
}

func friendlyRepoName(repo string) string {
	switch repo {
	case repoMattermostWeb:
		return "Web & Server"
	case repoMattermostMobile:
		return "Mobile"
	case repoMattermostDesktop:
		return "Desktop"
	default:
		if idx := strings.LastIndex(repo, "/"); idx >= 0 && idx+1 < len(repo) {
			return repo[idx+1:]
		}
		return repo
	}
}

func friendlyAppName(app string) string {
	switch app {
	case appMattermost:
		return friendlyRepoName(repoMattermostWeb)
	case appMobile:
		return friendlyRepoName(repoMattermostMobile)
	case appDesktop:
		return friendlyRepoName(repoMattermostDesktop)
	default:
		return friendlyRepoName(app)
	}
}

func formatPlatformLabel(p string) string {
	switch strings.ToLower(p) {
	case "ios":
		return "iOS"
	case "android":
		return "Android"
	default:
		return p
	}
}

func buildStringFilterOptions(values []string, selected string) []KPIFilterOption {
	out := make([]KPIFilterOption, 0, len(values)+1)
	seenSelected := selected == ""
	for _, v := range values {
		if v == "" {
			continue
		}
		isSel := v == selected
		if isSel {
			seenSelected = true
		}
		out = append(out, KPIFilterOption{
			Value:    v,
			Label:    v,
			Selected: isSel,
		})
	}
	if !seenSelected {
		out = append(out, KPIFilterOption{
			Value:    selected,
			Label:    selected,
			Selected: true,
		})
	}
	return out
}

func safeRunHref(raw string) string {
	u := strings.TrimSpace(raw)
	if !isSafeLocalReportHref(u) || u == "/" {
		return ""
	}
	return u
}

// KPILink is a simple label + href pair for cross-page navigation chips.
type KPILink struct {
	Label string
	Href  string
}

func isRepoSlugChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
}

func isHexChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isSafeRepoSlug(repo string) bool {
	if repo == "" || hasASCIIControl(repo) {
		return false
	}
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	for _, seg := range parts {
		if seg == "." || seg == ".." {
			return false
		}
		for i := 0; i < len(seg); i++ {
			if !isRepoSlugChar(seg[i]) {
				return false
			}
		}
	}
	return true
}

func isValidHexSHA(sha string) bool {
	if len(sha) < 7 || len(sha) > 40 {
		return false
	}
	for i := 0; i < len(sha); i++ {
		if !isHexChar(sha[i]) {
			return false
		}
	}
	return true
}

func githubPRURL(repo string, prNum int) string {
	if prNum <= 0 || !isSafeRepoSlug(repo) {
		return ""
	}
	return fmt.Sprintf("https://github.com/%s/pull/%d", repo, prNum)
}

func githubCommitURL(repo, sha string) string {
	sha = strings.TrimSpace(sha)
	if !isSafeRepoSlug(repo) || !isValidHexSHA(sha) {
		return ""
	}
	return "https://github.com/" + repo + "/commit/" + sha
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 || n == -1 {
		return singular
	}
	return plural
}

// formatFailureRate avoids extrapolating small samples (<50 runs) into misleading per-1k rates.
func formatFailureRate(ratePer1k *float64, occurrences, affectedRuns int) (text string, isLowSample bool) {
	if ratePer1k == nil || affectedRuns <= 0 {
		return kpiNotAvailable, false
	}
	if affectedRuns >= kpiMinRunsForPer1k {
		return formatRatePer1k(ratePer1k), false
	}
	pct := *ratePer1k / 10.0
	if math.Abs(pct-math.Round(pct)) < 0.05 {
		return fmt.Sprintf("%.0f%% (%d of %d)", pct, occurrences, affectedRuns), true
	}
	return fmt.Sprintf("%.1f%% (%d of %d)", pct, occurrences, affectedRuns), true
}

func formatRatePer1k(v *float64) string {
	if v == nil {
		return kpiNotAvailable
	}
	return fmt.Sprintf("%.1f / 1k", *v)
}

const (
	verdictLabelCleared = "cleared"
	verdictLabelKeptRed = "kept_red"
)

func humanizeVerdictLabel(raw string) string {
	switch raw {
	case verdictLabelCleared:
		return "Cleared"
	case verdictLabelKeptRed:
		return "Kept red"
	default:
		return raw
	}
}

// mapFailureStateBadge guarantees we NEVER render "Fixed" and always pair text + color class.
func mapFailureStateBadge(state string, quietDays *int) (label, cssClass string) {
	switch state {
	case kpi.FailureStateActive:
		return kpi.FailureStateActive, kpiBadgeBad
	case kpi.FailureStateResurfaced:
		return kpi.FailureStateResurfaced, "kpi-badge kpi-state-resurfaced"
	case kpi.FailureStateQuiet:
		if quietDays != nil && *quietDays >= 0 {
			return fmt.Sprintf("%s (%dd)", kpi.FailureStateQuiet, *quietDays), kpiBadgeGood
		}
		return kpi.FailureStateQuiet, kpiBadgeGood
	default:
		return "Dormant", "kpi-badge kpi-state-not-enough-runs"
	}
}

func safeExternalURL(raw *string) string {
	if raw == nil {
		return ""
	}
	u := strings.TrimSpace(*raw)
	if u == "" || hasASCIIControl(u) {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		return ""
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return ""
	}
	return u
}

func isSafeLocalReportHref(raw string) bool {
	if raw == "" || hasASCIIControl(raw) {
		return false
	}
	if raw != "/" && !strings.HasPrefix(raw, "/reports/") {
		return false
	}
	return !strings.HasPrefix(raw, "//") && !strings.HasPrefix(raw, "/\\")
}

func hasASCIIControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func formatKPITimestamp(t time.Time, now time.Time) (iso, rel string) {
	if t.IsZero() {
		return "", kpiNotAvailable
	}
	u := t.UTC()
	iso = u.Format(time.RFC3339)
	diff := now.UTC().Sub(u)
	if diff < time.Minute {
		return iso, "just now"
	}
	if diff < time.Hour {
		return iso, fmt.Sprintf("%dm ago", int(diff.Minutes()))
	}
	if diff < 24*time.Hour {
		return iso, fmt.Sprintf("%dh ago", int(diff.Hours()))
	}
	days := int(diff.Hours() / 24)
	if days < 30 {
		return iso, fmt.Sprintf("%dd ago", days)
	}
	return iso, u.Format("2006-01-02")
}

func shortSignatureLabel(errorClass *string, normalizedMsg string) string {
	if errorClass != nil && strings.TrimSpace(*errorClass) != "" {
		return strings.TrimSpace(*errorClass)
	}
	msg := strings.TrimSpace(normalizedMsg)
	if msg == "" {
		return "Failure signature"
	}
	runes := []rune(msg)
	if len(runes) > 64 {
		return string(runes[:61]) + "..."
	}
	return msg
}
