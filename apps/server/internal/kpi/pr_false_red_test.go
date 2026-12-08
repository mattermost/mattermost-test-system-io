package kpi

import (
	"net/url"
	"testing"
)

func TestFalseRedReportsHref_PreservesLaneAndFilters(t *testing.T) {
	f := FilterParams{
		Repo:   repoMattermost,
		Lane:   "smoke",
		Window: Window30d,
	}

	attrHref := falseRedReportsHref(f, f.Repo, CauseFlakyRerun)
	u, err := url.Parse(attrHref)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", attrHref, err)
	}
	q := u.Query()
	if q.Get("event") != "pr" || q.Get("status") != testOutcomeFailed || q.Get("cause") != CauseFlakyRerun ||
		q.Get("repository") != repoMattermost || q.Get("lane") != "smoke" ||
		q.Get("window") != Window30d || q.Get("settled") != "1" {
		t.Fatalf("unexpected attribution href query %q: %v", attrHref, q)
	}

	repoHref := falseRedReportsHref(f, "mattermost/desktop", "")
	ru, err := url.Parse(repoHref)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", repoHref, err)
	}
	rq := ru.Query()
	if rq.Get("repository") != "mattermost/desktop" || rq.Get("lane") != "smoke" || rq.Get("cause") != "" {
		t.Fatalf("unexpected repo href query %q: %v", repoHref, rq)
	}
}
