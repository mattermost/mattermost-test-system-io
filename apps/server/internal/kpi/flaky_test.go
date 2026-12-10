package kpi

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type mockRows struct {
	data [][]any
	idx  int
	err  error
}

func (m *mockRows) Close()                                       {}
func (m *mockRows) Err() error                                   { return m.err }
func (m *mockRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (m *mockRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (m *mockRows) RawValues() [][]byte                          { return nil }
func (m *mockRows) Conn() *pgx.Conn                              { return nil }
func (m *mockRows) Values() ([]any, error)                       { return nil, nil }
func (m *mockRows) Next() bool {
	if m.idx >= len(m.data) {
		return false
	}
	m.idx++
	return true
}
func (m *mockRows) Scan(dest ...any) error {
	row := m.data[m.idx-1]
	for i := range dest {
		switch d := dest[i].(type) {
		case *string:
			*d = row[i].(string)
		case *time.Time:
			*d = row[i].(time.Time)
		case *int:
			*d = row[i].(int)
		case *bool:
			*d = row[i].(bool)
		case **float64:
			*d = row[i].(*float64)
		}
	}
	return nil
}

type mockRow struct {
	err error
}

func (r mockRow) Scan(...any) error { return r.err }

type mockQuerier struct {
	lastSQL  string
	lastArgs []any
	rows     pgx.Rows
	queryErr error
	rowErr   error
}

func (m *mockQuerier) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	m.lastSQL = sql
	m.lastArgs = args
	if m.queryErr != nil {
		return nil, m.queryErr
	}
	return m.rows, nil
}

func (m *mockQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	m.lastSQL = sql
	m.lastArgs = args
	return mockRow{err: m.rowErr}
}

func TestPopulateFlakyLastRunURLs_FiltersFailingGroupAndPropagatesError(t *testing.T) {
	id1 := uuid.New().String()
	id2 := uuid.New().String()
	rg1 := uuid.New().String()
	rg2 := uuid.New().String()
	rgOlder := uuid.New().String()
	rgNewer := uuid.New().String()
	projA := "chromium"
	projB := "firefox"
	plat := "linux"
	t10 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	t11 := time.Date(2026, 11, 10, 11, 0, 0, 0, time.UTC)

	q := &mockQuerier{
		rows: &mockRows{
			data: [][]any{
				{id1, projA, plat, rg1, "mattermost/mattermost", "abc1234", "main", "lane-e2e", "", "101", "1", t10},
				{id2, projB, "", rgOlder, "mattermost/mattermost", "abc1234", "main", "lane-a", "", "102", "1", t10},
				{id2, projB, "", rgNewer, "mattermost/mattermost", "abc1234", "main", "lane-z", "", "103", "1", t11},
				{id2, projB, "", rg2, "mattermost/mattermost", "abc1234", "main", "lane-other", "", "104", "1", t11.Add(time.Hour)},
			},
		},
	}

	s := &Store{}
	f := FilterParams{
		CurFromDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		CurToDate:   time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC),
	}
	rows := []FlakyTestRow{
		{TestID: id1, Project: &projA, Platform: &plat, Repository: "mattermost/mattermost", LastCommitSHA: "abc1234", Lanes: []string{"lane-e2e"}},
		{TestID: id2, Project: &projB, Repository: "mattermost/mattermost", LastCommitSHA: "abc1234", Lanes: []string{"lane-a", "lane-z"}},
	}

	if err := s.populateFlakyLastRunURLs(t.Context(), q, f, rows, [][]string{{"lane-e2e"}, {"lane-a", "lane-z"}}); err != nil {
		t.Fatalf("populateFlakyLastRunURLs err = %v", err)
	}

	for _, wantSQL := range []string{
		"gr.test_counts ? u.test_id::text",
		"COALESCE(tc.project, '') = u.project",
		"COALESCE(tc.status, '') NOT IN ('passed', 'skipped', 'pending', '')",
	} {
		if !strings.Contains(q.lastSQL, wantSQL) {
			t.Fatalf("SQL missing %q", wantSQL)
		}
	}

	want0 := "/reports/mattermost/main/abc1234/lane-e2e?gh_run_id=101&gh_run_attempt=1&gid=" + rg1
	if rows[0].LastRunURL != want0 {
		t.Fatalf("rows[0].LastRunURL = %q, want %q", rows[0].LastRunURL, want0)
	}
	want1 := "/reports/mattermost/main/abc1234/lane-z?gh_run_id=103&gh_run_attempt=1&gid=" + rgNewer
	if rows[1].LastRunURL != want1 {
		t.Fatalf("rows[1].LastRunURL = %q, want latest matching lane %q", rows[1].LastRunURL, want1)
	}

	errQ := &mockQuerier{queryErr: errors.New("db timeout")}
	if err := s.populateFlakyLastRunURLs(t.Context(), errQ, f, rows, nil); err == nil {
		t.Fatal("expected error from populateFlakyLastRunURLs when query fails")
	}
}
