package kpi

import (
	"net/url"
	"strings"
)

type e2eLaneEntry struct {
	repo string
	lane string
}

func parseConfiguredE2ELanes(raw []string) []e2eLaneEntry {
	if len(raw) == 0 {
		return nil
	}
	seen := map[e2eLaneEntry]struct{}{}
	wildcards := map[string]struct{}{}
	deduped := make([]e2eLaneEntry, 0, len(raw))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		var entry e2eLaneEntry
		if idx := strings.Index(trimmed, ":"); idx >= 0 {
			entry.repo = strings.TrimSpace(trimmed[:idx])
			if entry.repo == "*" {
				entry.repo = ""
			}
			entry.lane = strings.TrimSpace(trimmed[idx+1:])
		} else {
			entry.lane = trimmed
		}
		if entry.lane == "" {
			continue
		}
		key := e2eLaneEntry{repo: strings.ToLower(entry.repo), lane: entry.lane}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if entry.repo == "" {
			wildcards[entry.lane] = struct{}{}
		}
		deduped = append(deduped, entry)
	}
	if len(deduped) == 0 {
		return nil
	}
	if len(wildcards) == 0 {
		return deduped
	}
	out := make([]e2eLaneEntry, 0, len(deduped))
	for _, entry := range deduped {
		if entry.repo != "" {
			if _, subsumed := wildcards[entry.lane]; subsumed {
				continue
			}
		}
		out = append(out, entry)
	}
	return out
}

func stripBranchRefPrefix(b string) string {
	for _, p := range []string{"refs/heads/", "refs/tags/"} {
		if strings.HasPrefix(b, p) {
			return b[len(p):]
		}
	}
	return b
}

func buildRunURL(repository, branch, commitSHA, lane, runGroup, ghRunID, ghRunAttempt string) string {
	repoName := repository
	if i := strings.LastIndex(repository, "/"); i >= 0 && i < len(repository)-1 {
		repoName = repository[i+1:]
	}
	bSeg := strings.ReplaceAll(stripBranchRefPrefix(branch), "/", "~")
	sha := commitSHA
	if len(sha) > 7 {
		sha = sha[:7]
	}
	runName := lane
	if runGroup != "" {
		runName = runGroup
	}
	if repoName == "" || bSeg == "" || sha == "" || runName == "" {
		return "/"
	}
	u := "/reports/" +
		url.PathEscape(repoName) + "/" +
		url.PathEscape(bSeg) + "/" +
		url.PathEscape(sha) + "/" +
		url.PathEscape(runName)
	if ghRunID != "" {
		att := ghRunAttempt
		if att == "" {
			att = "1"
		}
		u += "?gh_run_id=" + url.QueryEscape(ghRunID) + "&gh_run_attempt=" + url.QueryEscape(att) + "&run_attempt=" + url.QueryEscape(att)
	}
	return u
}

func appendGroupIDParam(rawURL, groupID string) string {
	if rawURL == "" || rawURL == "/" || groupID == "" {
		return rawURL
	}
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return rawURL + sep + "gid=" + url.QueryEscape(groupID)
}
