package orchestration

import (
	"sync"
	"testing"
	"time"

	orchdomain "github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
)

func TestProjectionRefresherCollapsesRequests(t *testing.T) {
	var mu sync.Mutex
	got := map[string]int{}
	done := make(chan struct{}, 10)
	p := &ProjectionRefresher{
		Interval: 50 * time.Millisecond,
		refresh: func(i orchdomain.CompositeIdentity) {
			mu.Lock()
			got[i.GHRunID]++
			mu.Unlock()
			done <- struct{}{}
		},
	}

	a := orchdomain.CompositeIdentity{Repository: "o/r", CommitSHA: "abc", GHRunID: "1", Name: "n", GHRunAttempt: "1"}
	b := a
	b.GHRunID = "2"
	for range 20 {
		p.Request(a)
	}
	p.Request(b)

	for range 2 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("refresh did not run")
		}
	}
	mu.Lock()
	first, second := got["1"], got["2"]
	mu.Unlock()
	if first != 1 || second != 1 {
		t.Fatalf("refreshes = %d/%d, want one per run", first, second)
	}

	// A request after the flush schedules a new one.
	p.Request(a)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("second refresh did not run")
	}
	mu.Lock()
	again := got["1"]
	mu.Unlock()
	if again != 2 {
		t.Fatalf("refreshes of run 1 = %d, want 2", again)
	}
}

func TestProjectionRefresherCloseRunsPending(t *testing.T) {
	var got []string
	p := &ProjectionRefresher{
		Interval: time.Hour,
		refresh:  func(i orchdomain.CompositeIdentity) { got = append(got, i.GHRunID) },
	}
	p.Request(orchdomain.CompositeIdentity{GHRunID: "1"})
	p.Close()
	if len(got) != 1 || got[0] != "1" {
		t.Fatalf("refreshes after Close = %v, want [1]", got)
	}
	p.Request(orchdomain.CompositeIdentity{GHRunID: "2"})
	time.Sleep(20 * time.Millisecond)
	if len(got) != 1 {
		t.Fatalf("request after Close ran: %v", got)
	}
}
