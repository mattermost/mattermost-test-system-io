package kpi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestBuildGitHubFileURL_EscapesPathSegments(t *testing.T) {
	got := buildGitHubFileURL("mattermost/mattermost", "/tests/cart#retry.spec.ts")
	want := "https://github.com/mattermost/mattermost/blob/main/tests/cart%23retry.spec.ts"
	if got != want {
		t.Fatalf("buildGitHubFileURL = %q, want %q", got, want)
	}
	if empty := buildGitHubFileURL("mattermost/mattermost", "/"); empty != "" {
		t.Fatalf("expected empty URL for slash-only file, got %q", empty)
	}
}

func TestBuildTestDetailRunPoint_PlatformFilterOverridesGroupPlatform(t *testing.T) {
	gm := testGroupMeta{
		id:        uuid.New(),
		repo:      "mattermost/mattermost-mobile",
		stage:     "main",
		lane:      "detox-e2e",
		platform:  "android",
		commitSHA: "abcdef1234567890",
		rawBranch: "refs/heads/main",
		ghRunID:   "12345",
		ghAttempt: "1",
		createdAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
	}
	atts := []testAttemptRec{{platform: "ios", status: testOutcomePassed, retry: 0}}

	pt, _ := buildTestDetailRunPoint(gm, atts, "ios")
	if pt.Platform != "ios" {
		t.Fatalf("Platform under ios filter = %q, want ios", pt.Platform)
	}
	wantURL := "/reports/mattermost-mobile/main/abcdef1/detox-e2e?gh_run_id=12345&gh_run_attempt=1&run_attempt=1&platform=ios"
	if pt.ReportURL != wantURL {
		t.Fatalf("ReportURL under ios filter = %q, want %q", pt.ReportURL, wantURL)
	}

	unfiltered, _ := buildTestDetailRunPoint(gm, atts, "")
	if unfiltered.Platform != "android" {
		t.Fatalf("unfiltered Platform = %q, want android", unfiltered.Platform)
	}
	if unfiltered.ReportURL != wantURL {
		t.Fatalf("unfiltered ReportURL = %q, want the attempts' platform %q", unfiltered.ReportURL, wantURL)
	}

	mixed, _ := buildTestDetailRunPoint(gm, append(atts, testAttemptRec{platform: "android", status: testOutcomePassed}), "")
	if strings.Contains(mixed.ReportURL, "platform=") {
		t.Fatalf("ReportURL across platforms = %q, want no platform filter", mixed.ReportURL)
	}
}

func TestBuildTestDetailRunPoint_ClassifiesEachProjectAndPlatform(t *testing.T) {
	rec := func(project, platform, status string, retry int) testAttemptRec {
		return testAttemptRec{project: project, platform: platform, status: status, retry: retry}
	}
	for _, tc := range []struct {
		name string
		atts []testAttemptRec
		want string
	}{
		{"projects disagree", []testAttemptRec{rec("chromium", "linux", "passed", 0), rec("firefox", "linux", "failed", 0)}, testOutcomeFailed},
		{"platforms disagree", []testAttemptRec{rec("e2e", "ios", "passed", 0), rec("e2e", "android", "timedOut", 0)}, testOutcomeFailed},
		{"retry passes in one project", []testAttemptRec{rec("chromium", "linux", "failed", 0), rec("chromium", "linux", "passed", 1), rec("firefox", "linux", "passed", 0)}, TestStateFlaky},
		{"skipped beside passed", []testAttemptRec{rec("chromium", "linux", "passed", 0), rec("firefox", "linux", "skipped", 0)}, testOutcomePassed},
	} {
		pt, affected := buildTestDetailRunPoint(testGroupMeta{id: uuid.New()}, tc.atts, "")
		if wantAffected := tc.want != testOutcomePassed; pt.Outcome != tc.want || affected != wantAffected {
			t.Errorf("%s: outcome = %q affected = %v, want %q %v", tc.name, pt.Outcome, affected, tc.want, wantAffected)
		}
	}
}

func TestBuildTestDetailRunPoint_AttemptChainsOnlyAcrossProjects(t *testing.T) {
	failed := testAttemptRec{project: "chromium", platform: "linux", status: "failed"}
	retried := testAttemptRec{project: "chromium", platform: "linux", status: "passed", retry: 1}
	other := testAttemptRec{project: "firefox", platform: "linux", status: "passed"}

	retry, _ := buildTestDetailRunPoint(testGroupMeta{id: uuid.New()}, []testAttemptRec{failed, retried}, "")
	if retry.AttemptChains != nil {
		t.Errorf("one retry chain = %+v, want none listed", retry.AttemptChains)
	}
	mixed, _ := buildTestDetailRunPoint(testGroupMeta{id: uuid.New()}, []testAttemptRec{failed, other, retried}, "")
	want := []TestDetailAttemptChain{
		{Project: "chromium", Platform: "linux", AttemptsSummary: "a1:failed, a2:passed"},
		{Project: "firefox", Platform: "linux", AttemptsSummary: "a1:passed"},
	}
	if !slices.Equal(mixed.AttemptChains, want) {
		t.Errorf("chains = %+v, want %+v", mixed.AttemptChains, want)
	}
}

type testDetailFakeRows struct {
	data [][]any
	idx  int
}

func (r *testDetailFakeRows) Close()                                       {}
func (r *testDetailFakeRows) Err() error                                   { return nil }
func (r *testDetailFakeRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *testDetailFakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *testDetailFakeRows) Values() ([]any, error)                       { return nil, nil }
func (r *testDetailFakeRows) RawValues() [][]byte                          { return nil }
func (r *testDetailFakeRows) Conn() *pgx.Conn                              { return nil }
func (r *testDetailFakeRows) Next() bool {
	if r.idx >= len(r.data) {
		return false
	}
	r.idx++
	return true
}
func (r *testDetailFakeRows) Scan(dest ...any) error {
	row := r.data[r.idx-1]
	if len(dest) != len(row) {
		return fmt.Errorf("scan dest len %d != row len %d", len(dest), len(row))
	}
	for i, val := range row {
		switch d := dest[i].(type) {
		case *uuid.UUID:
			*d = val.(uuid.UUID)
		case *string:
			*d = val.(string)
		case *int:
			*d = val.(int)
		case **uuid.UUID:
			*d = val.(*uuid.UUID)
		default:
			return fmt.Errorf("unsupported scan type %T", dest[i])
		}
	}
	return nil
}

type testDetailMockQuerier struct {
	lastSQL  string
	lastArgs []any
	rows     pgx.Rows
}

func (m *testDetailMockQuerier) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	m.lastSQL = sql
	m.lastArgs = append([]any(nil), args...)
	return m.rows, nil
}

func (m *testDetailMockQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

func TestTestDetailPlatformScoping_EffectivePlatformRule(t *testing.T) {
	s := &Store{}
	testID := uuid.New()
	curFrom := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	curTo := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	const wantPlat = "macos"
	const otherPlat = "linux"

	t.Run("recent groups query scopes via kpi_group_rollups platform", func(t *testing.T) {
		q := &testDetailMockQuerier{rows: &testDetailFakeRows{}}
		f := FilterParams{CurFromDate: curFrom, CurToDate: curTo, Platform: wantPlat}
		_, err := s.loadTestRecentGroupsQ(t.Context(), q, testID, []string{"mattermost/mattermost-mobile"}, []string{"abc"}, []string{"detox"}, f)
		if err != nil {
			t.Fatalf("loadTestRecentGroupsQ: %v", err)
		}
		wantExpr := "gr.is_all_platforms = false AND gr.platform = $"
		if !strings.Contains(q.lastSQL, wantExpr) {
			t.Fatalf("recent groups SQL missing rollup platform filter %q:\n%s", wantExpr, q.lastSQL)
		}
		if strings.Contains(q.lastSQL, "JOIN test_cases") {
			t.Fatalf("recent groups SQL must not scan test_cases:\n%s", q.lastSQL)
		}
		if len(q.lastArgs) == 0 || q.lastArgs[len(q.lastArgs)-1] != wantPlat {
			t.Fatalf("expected last arg %q, got %v", wantPlat, q.lastArgs)
		}
	})

	t.Run("attempts query uses effective platform and excludes blank or mismatched sibling platforms", func(t *testing.T) {
		matchGroup := uuid.New()
		otherGroup := uuid.New()
		sigMatch := uuid.New()
		sigMismatch := uuid.New()
		q := &testDetailMockQuerier{
			rows: &testDetailFakeRows{
				data: [][]any{
					{matchGroup, wantPlat, "chromium", testOutcomePassed, 0, (*uuid.UUID)(nil)},
					{matchGroup, wantPlat, "chromium", testOutcomeFailed, 1, &sigMatch},
					// Even if a mock/driver returned a blank or different effective platform row,
					// Go filtering must also exclude it under platformFilter=wantPlat.
					{otherGroup, otherPlat, "chromium", testOutcomeFailed, 0, &sigMismatch},
					{otherGroup, "", "chromium", testOutcomeFailed, 0, &sigMismatch},
				},
			},
		}
		groups := []testGroupMeta{{id: matchGroup, platform: wantPlat}, {id: otherGroup, platform: otherPlat}}
		attsByGroup, sigOcc, err := s.loadTestScopedAttemptsQ(t.Context(), q, testID, groups, wantPlat)
		if err != nil {
			t.Fatalf("loadTestScopedAttemptsQ: %v", err)
		}
		if !strings.Contains(q.lastSQL, "JOIN report_groups rg ON rg.id = r.report_group_id") {
			t.Fatalf("attempts SQL missing report_groups join:\n%s", q.lastSQL)
		}
		wantExpr := "COALESCE(NULLIF(r.platform, ''), NULLIF(rg.platform, ''), '') = $"
		if !strings.Contains(q.lastSQL, wantExpr) {
			t.Fatalf("attempts SQL missing effective platform filter %q:\n%s", wantExpr, q.lastSQL)
		}
		if len(attsByGroup[matchGroup]) != 2 || len(attsByGroup[otherGroup]) != 0 {
			t.Fatalf("unexpected attemptsByGroup: match=%d other=%d", len(attsByGroup[matchGroup]), len(attsByGroup[otherGroup]))
		}
		if sigOcc[sigMatch] != 1 || sigOcc[sigMismatch] != 0 {
			t.Fatalf("unexpected sigOcc: match=%d mismatch=%d", sigOcc[sigMatch], sigOcc[sigMismatch])
		}
	})
}
