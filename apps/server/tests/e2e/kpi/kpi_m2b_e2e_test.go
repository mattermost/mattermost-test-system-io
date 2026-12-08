//go:build e2e
// +build e2e

package kpie2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	kpiapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/server"
	kpiredesign "github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/kpi_redesign"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestM2b_EmptyAndSingleRunStates(t *testing.T) {
	t.Run("EmptyDB", func(t *testing.T) {
		env := testenv.Start(t, testenv.WithReaperDisabled())
		if _, err := kpiredesign.SeedEmpty(t.Context(), env.Pool); err != nil {
			t.Fatalf("SeedEmpty: %v", err)
		}

		ov := getJSON[kpi.OverviewResponse](t, env.ServerURL+"/api/v1/kpi/overview")
		if ov.Degraded || ov.Cards.Data == nil || len(ov.Cards.Data.Cards) != 5 {
			t.Fatalf("empty overview unexpected: %+v", ov)
		}
		if ov.Cards.Data.HealthRollup.NotApplicable != 5 {
			t.Fatalf("empty health_rollup.not_applicable = %d, want 5", ov.Cards.Data.HealthRollup.NotApplicable)
		}
		for _, c := range ov.Cards.Data.Cards {
			if c.Grade.Status != kpi.GradeNotApplicable || c.Value != nil {
				t.Fatalf("empty card %s = (%v, %+v), want nil/not_applicable", c.Metric, c.Value, c.Grade)
			}
		}
		if ov.WeeklyTrends.Data == nil || len(ov.WeeklyTrends.Data.Overall) == 0 {
			t.Fatalf("expected non-empty weekly grid even on empty DB")
		}
		hasPartial := false
		for _, w := range ov.WeeklyTrends.Data.Overall {
			if w.IsPartial {
				hasPartial = true
			}
			if w.MainPassRate != nil || w.FirstTryTestRate != nil {
				t.Fatalf("empty DB weekly point should have nil rates: %+v", w)
			}
		}
		if !hasPartial {
			t.Fatal("expected current partial week bucket with is_partial=true")
		}

		// Unknown ?repo=unknown/org clears filter cleanly with HTTP 200 and notice.
		unkFilter := getJSON[kpi.OverviewResponse](t, env.ServerURL+"/api/v1/kpi/overview?repo=unknown/org")
		if unkFilter.Filters.Repo != "" || len(unkFilter.Notices) == 0 {
			t.Fatalf("expected repo cleared and notice for unknown/org, got filters=%+v notices=%v", unkFilter.Filters, unkFilter.Notices)
		}

		// Unknown /repos/invalid%2Frepo returns HTTP 200 fallback with Proposed target metadata and unescaped notice.
		unkRepo := getJSON[kpi.RepoDetailResponse](t, env.ServerURL+"/api/v1/kpi/repos/invalid%2Frepo")
		if len(unkRepo.Notices) == 0 || !strings.Contains(unkRepo.Notices[0], "invalid/repo") || unkRepo.Tiles.Data == nil || len(*unkRepo.Tiles.Data) != 5 {
			t.Fatalf("unknown repo detail unexpected: notices=%v tiles=%+v", unkRepo.Notices, unkRepo.Tiles.Data)
		}
		for _, tile := range *unkRepo.Tiles.Data {
			if tile.Target.Label == "" || tile.Target.Threshold <= 0 {
				t.Fatalf("unknown repo fallback missing valid target metadata on tile %s: %+v", tile.Metric, tile.Target)
			}
		}

		// Metric detail route aliases return 200 cleanly.
		for _, alias := range []string{"/api/v1/kpi/main-pass", "/api/v1/kpi/first-try", "/api/v1/kpi/run-time"} {
			md := getJSON[kpi.MetricDetailResponse](t, env.ServerURL+alias)
			if md.Degraded || md.Hero.Data == nil {
				t.Fatalf("%s empty unexpected: %+v", alias, md)
			}
		}

		// /api/v1/reports/grouped supports filter params and emits notices on unknown inputs without poisoning cache.
		grpBogusRaw := getRaw(t, env.ServerURL+"/api/v1/reports/grouped?event=bogus&status=bogus&cause=bogus")
		var grpBogus struct {
			Notices []string `json:"notices"`
		}
		if err := json.Unmarshal([]byte(grpBogusRaw), &grpBogus); err != nil {
			t.Fatalf("decode bogus grouped: %v", err)
		}
		if len(grpBogus.Notices) != 3 {
			t.Fatalf("expected 3 fallback notices on grouped bogus query, got %v", grpBogus.Notices)
		}

		grpCleanRaw := getRaw(t, env.ServerURL+"/api/v1/reports/grouped")
		var grpClean struct {
			Notices []string `json:"notices"`
		}
		if err := json.Unmarshal([]byte(grpCleanRaw), &grpClean); err != nil {
			t.Fatalf("decode clean grouped: %v", err)
		}
		if len(grpClean.Notices) != 0 {
			t.Fatalf("expected clean grouped request to have 0 notices (no cache poisoning), got %v", grpClean.Notices)
		}

		grpRaw := getRaw(t, env.ServerURL+"/api/v1/reports/grouped?event=pr&status=failed&cause=flaky_rerun")
		var grp map[string]any
		if err := json.Unmarshal([]byte(grpRaw), &grp); err != nil {
			t.Fatalf("decode grouped: %v", err)
		}
		if _, ok := grp["notices"]; !ok {
			t.Fatalf("grouped response missing notices key: %s", grpRaw)
		}
		if _, ok := grp["groups"]; !ok {
			t.Fatalf("grouped response missing groups key: %s", grpRaw)
		}
	})

	t.Run("SingleRun", func(t *testing.T) {
		env := testenv.Start(t, testenv.WithReaperDisabled())
		now := time.Now().UTC()
		if _, err := kpiredesign.SeedSingleRun(t.Context(), env.Pool, now); err != nil {
			t.Fatalf("SeedSingleRun: %v", err)
		}

		mp := getJSON[kpi.MetricDetailResponse](t, env.ServerURL+"/api/v1/kpi/main-pass?window=30d")
		if mp.Hero.Data == nil || mp.Hero.Data.PriorValue != nil || mp.Hero.Data.DirectionLabel != "" || mp.Hero.Data.Grade.Status != kpi.GradeNotApplicable {
			t.Fatalf("single-run main-pass hero unexpected: %+v", mp.Hero.Data)
		}
		if mp.Lanes.Data == nil || len(mp.Lanes.Data.Items) == 0 {
			t.Fatalf("expected lane row in single-run main-pass, got %+v", mp.Lanes.Data)
		}
		lane := mp.Lanes.Data.Items[0]
		if !lane.IsLowSample || lane.Grade.Status != kpi.GradeNotApplicable || !strings.Contains(lane.Grade.Label, "Too few runs") {
			t.Fatalf("expected <5 runs lane to be ungraded 'Too few runs', got %+v", lane)
		}

		rd := getJSON[kpi.RepoDetailResponse](t, env.ServerURL+"/api/v1/kpi/repos/mattermost?window=30d")
		if rd.Tiles.Data == nil || len(*rd.Tiles.Data) != 5 {
			t.Fatalf("single-run repo tiles unexpected: %+v", rd.Tiles.Data)
		}
		for _, tile := range *rd.Tiles.Data {
			if tile.Metric == kpi.MetricPRRunTimeP50Ms && (tile.Grade.Status != kpi.GradeNotApplicable || tile.Grade.Label != "Not tracked") {
				t.Fatalf("expected untracked PR duration tile to be 'Not tracked', got %+v", tile.Grade)
			}
		}
	})
}

func TestM2b_90DayMultiRepoOverviewLatencyAndEndpoints(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	manifest, err := kpiredesign.Seed90DayMultiRepo(ctx, env.Pool, time.Now().UTC())
	if err != nil {
		t.Fatalf("Seed90DayMultiRepo: %v", err)
	}

	// Warmup request + measure 50 warm-cache overview?window=90d requests -> p95 < 300ms (plus ETag 304).
	cachedSrv := httptest.NewServer(server.Build(server.Deps{
		Pool:             env.Pool,
		KPICacheTTL:      60 * time.Second,
		KPIMaxConcurrent: 10,
		Logger:           slog.New(slog.DiscardHandler),
	}))
	defer cachedSrv.Close()

	warmURL := cachedSrv.URL + "/api/v1/kpi/overview?window=90d"
	warmResp, err := http.Get(warmURL) //nolint:gosec
	if err != nil {
		t.Fatalf("warmup overview: %v", err)
	}
	warmBody, _ := io.ReadAll(warmResp.Body)
	etag := warmResp.Header.Get("ETag")
	_ = warmResp.Body.Close()
	if warmResp.StatusCode != http.StatusOK || etag == "" {
		t.Fatalf("warmup overview status=%d etag=%q body=%s", warmResp.StatusCode, etag, string(warmBody))
	}

	// ETag 304 check on cached server.
	req304, _ := http.NewRequestWithContext(ctx, http.MethodGet, warmURL, nil)
	req304.Header.Set("If-None-Match", etag)
	res304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatalf("If-None-Match request: %v", err)
	}
	_ = res304.Body.Close()
	if res304.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304", res304.StatusCode)
	}

	const iterations = 50
	latencies := make([]time.Duration, 0, iterations)
	for range iterations {
		start := time.Now()
		r, gErr := http.Get(warmURL) //nolint:gosec
		if gErr != nil {
			t.Fatalf("overview timed request: %v", gErr)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("overview timed status = %d", r.StatusCode)
		}
		latencies = append(latencies, time.Since(start))
	}
	slices.Sort(latencies)
	p95 := latencies[(95*iterations+99)/100-1]
	if p95 >= 300*time.Millisecond {
		t.Fatalf("warm overview?window=90d p95 = %v, want < 300ms (max=%v)", p95, latencies[iterations-1])
	}

	var ov kpi.OverviewResponse
	if err := json.Unmarshal(warmBody, &ov); err != nil {
		t.Fatalf("unmarshal 90d overview: %v", err)
	}
	if ov.Degraded || ov.Scorecard.Data == nil || len(ov.Scorecard.Data.Repos) != 3 {
		t.Fatalf("90d overview scorecard unexpected: %+v", ov.Scorecard.Data)
	}
	foundUnorch := false
	for _, repoRow := range ov.Scorecard.Data.Repos {
		if repoRow.Repository == kpiredesign.RepoDesktop &&
			repoRow.PRRunTimeP50Ms.Status == kpi.GradeNotApplicable &&
			repoRow.PRRunTimeP50Ms.Label == "Not tracked" &&
			repoRow.PRRunTimeP50Ms.GapText == "Not orchestrated yet" {
			foundUnorch = true
		}
	}
	if !foundUnorch {
		t.Fatalf("expected unorchestrated desktop repo to show 'Not orchestrated yet', got %+v", ov.Scorecard.Data.Repos)
	}

	// Verify URL-encoded owner%2Frepo resolves canonically with zero fallback notices.
	encodedMM := getJSON[kpi.RepoDetailResponse](t, env.ServerURL+"/api/v1/kpi/repos/mattermost%2Fmattermost?window=30d")
	if encodedMM.Degraded || encodedMM.Repository != kpiredesign.RepoWebServer || len(encodedMM.Notices) != 0 {
		t.Fatalf("encoded owner%%2Frepo unexpected: repo=%q degraded=%v notices=%v",
			encodedMM.Repository, encodedMM.Degraded, encodedMM.Notices)
	}

	// Verify multi-platform mobile drill-down returns >=2 platform rows.
	mob := getJSON[kpi.RepoDetailResponse](t, env.ServerURL+"/api/v1/kpi/repos/mobile?window=30d")
	if mob.PlatformComparison.Data == nil || len(*mob.PlatformComparison.Data) < 2 {
		t.Fatalf("expected >=2 mobile platforms, got %+v", mob.PlatformComparison.Data)
	}

	// Verify Flaky keyset pagination across 30+ flaky tests (> default 25).
	flP1 := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d")
	if len(flP1.Page.Items) != 25 || !flP1.Page.HasNext || flP1.Page.NextCursor == nil {
		t.Fatalf("flaky default page unexpected: len=%d has_next=%v total=%d", len(flP1.Page.Items), flP1.Page.HasNext, flP1.Page.TotalCount)
	}
	flP2 := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d&cursor="+url.QueryEscape(*flP1.Page.NextCursor))
	if len(flP2.Page.Items) == 0 || flP2.Page.Items[0].TestID == flP1.Page.Items[0].TestID {
		t.Fatalf("flaky page 2 unexpected: %+v", flP2.Page)
	}
	// Verify invalid cursor resets cleanly to page 1 with a notice.
	flBadCur := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d&cursor=corrupt-cursor")
	if len(flBadCur.Notices) == 0 || len(flBadCur.Page.Items) != 25 {
		t.Fatalf("invalid cursor fallback unexpected: notices=%v len=%d", flBadCur.Notices, len(flBadCur.Page.Items))
	}
	// Verify tampered non-UUID TestID cursor also resets cleanly to page 1 with a notice.
	tamperedCur := base64.RawURLEncoding.EncodeToString([]byte(`{"s":"impact_desc","id":"not-a-uuid","im":999}`))
	flTampered := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d&cursor="+url.QueryEscape(tamperedCur))
	if len(flTampered.Notices) == 0 || len(flTampered.Page.Items) != 25 {
		t.Fatalf("tampered non-UUID cursor fallback unexpected: notices=%v len=%d", flTampered.Notices, len(flTampered.Page.Items))
	}

	// Verify TestDetail 30-run strip on flaky_ongoing.
	if ongoingID, ok := manifest.TestIDs["flaky_ongoing"]; ok {
		td := getJSON[kpi.TestDetailResponse](t, env.ServerURL+"/api/v1/kpi/tests/"+ongoingID.String()+"?window=30d")
		if len(td.RunHistory) != 30 {
			t.Fatalf("test detail run_history len = %d, want 30", len(td.RunHistory))
		}
		if len(td.HowItFails) == 0 || len(td.WhereItFlakes) == 0 {
			t.Fatalf("expected how_it_fails and where_it_flakes populated: %+v", td)
		}
	}

	// Verify Triage index (overturn placeholder + conflicts) & FalseRed (3 attribution cards) & Failures & Search.
	tri := getJSON[kpi.TriageIndexResponse](t, env.ServerURL+"/api/v1/kpi/triage?window=30d")
	if tri.Summary.OverturnRate.Tracked || tri.Summary.OverturnRate.Label != "Not tracked yet" {
		t.Fatalf("unexpected overturn_rate placeholder: %+v", tri.Summary.OverturnRate)
	}
	if len(tri.Conflicts) == 0 {
		t.Fatal("expected seeded triage conflict callout on 90d multi-repo fixture")
	}

	fr := getJSON[kpi.FalseRedResponse](t, env.ServerURL+"/api/v1/kpi/false-red?window=30d")
	if len(fr.Attribution) != 3 {
		t.Fatalf("expected 3 false-red attribution cards, got %d", len(fr.Attribution))
	}
	for _, card := range fr.Attribution {
		u, uErr := url.Parse(card.ReportsHref)
		if uErr != nil || u.Path != "/reports" || u.Query().Get("event") != "pr" || u.Query().Get("status") != "failed" || u.Query().Get("cause") != card.Cause {
			t.Fatalf("unexpected attribution reports_href: %q (cause=%q)", card.ReportsHref, card.Cause)
		}
	}

	// Verify >=3-page SQL forward-then-backward keyset pagination (prev_cursor) on /api/v1/kpi/false-red.
	frP1 := getJSON[kpi.FalseRedResponse](t, env.ServerURL+"/api/v1/kpi/false-red?window=30d&limit=2")
	if frP1.FalseReds.TotalCount < 5 || len(frP1.FalseReds.Items) != 2 || !frP1.FalseReds.HasNext || frP1.FalseReds.NextCursor == nil || frP1.FalseReds.PrevCursor != nil {
		t.Fatalf("false-red p1 unexpected: total=%d len=%d hasNext=%v next=%v prev=%v",
			frP1.FalseReds.TotalCount, len(frP1.FalseReds.Items), frP1.FalseReds.HasNext, frP1.FalseReds.NextCursor, frP1.FalseReds.PrevCursor)
	}
	frP2 := getJSON[kpi.FalseRedResponse](t, env.ServerURL+"/api/v1/kpi/false-red?window=30d&limit=2&cursor="+url.QueryEscape(*frP1.FalseReds.NextCursor))
	if len(frP2.FalseReds.Items) != 2 || !frP2.FalseReds.HasNext || frP2.FalseReds.NextCursor == nil || frP2.FalseReds.PrevCursor == nil {
		t.Fatalf("false-red p2 unexpected: len=%d hasNext=%v next=%v prev=%v",
			len(frP2.FalseReds.Items), frP2.FalseReds.HasNext, frP2.FalseReds.NextCursor, frP2.FalseReds.PrevCursor)
	}
	frP3 := getJSON[kpi.FalseRedResponse](t, env.ServerURL+"/api/v1/kpi/false-red?window=30d&limit=2&cursor="+url.QueryEscape(*frP2.FalseReds.NextCursor))
	if len(frP3.FalseReds.Items) == 0 || frP3.FalseReds.PrevCursor == nil {
		t.Fatalf("false-red p3 unexpected: len=%d prev=%v", len(frP3.FalseReds.Items), frP3.FalseReds.PrevCursor)
	}
	frP2Back := getJSON[kpi.FalseRedResponse](t, env.ServerURL+"/api/v1/kpi/false-red?window=30d&limit=2&cursor="+url.QueryEscape(*frP3.FalseReds.PrevCursor))
	if len(frP2Back.FalseReds.Items) != 2 || !frP2Back.FalseReds.HasNext || frP2Back.FalseReds.PrevCursor == nil ||
		frP2Back.FalseReds.Items[0].ReportGroupID != frP2.FalseReds.Items[0].ReportGroupID ||
		frP2Back.FalseReds.Items[1].ReportGroupID != frP2.FalseReds.Items[1].ReportGroupID {
		t.Fatalf("false-red p2 backtrack mismatch: got=%+v want=%+v", frP2Back.FalseReds.Items, frP2.FalseReds.Items)
	}
	frP1Back := getJSON[kpi.FalseRedResponse](t, env.ServerURL+"/api/v1/kpi/false-red?window=30d&limit=2&cursor="+url.QueryEscape(*frP2Back.FalseReds.PrevCursor))
	if len(frP1Back.FalseReds.Items) != 2 || !frP1Back.FalseReds.HasNext || frP1Back.FalseReds.PrevCursor != nil ||
		frP1Back.FalseReds.Items[0].ReportGroupID != frP1.FalseReds.Items[0].ReportGroupID ||
		frP1Back.FalseReds.Items[1].ReportGroupID != frP1.FalseReds.Items[1].ReportGroupID {
		t.Fatalf("false-red p1 backtrack mismatch: hasNext=%v prev=%v got=%+v want=%+v",
			frP1Back.FalseReds.HasNext, frP1Back.FalseReds.PrevCursor, frP1Back.FalseReds.Items, frP1.FalseReds.Items)
	}

	fails := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?window=30d")
	if len(fails.ErrorTypeChips) == 0 || len(fails.Page.Items) == 0 {
		t.Fatalf("expected failures chips & items on 90d dataset, got %+v", fails)
	}

	// Verify QueryFailuresIndex cache isolation when token and q contain colons, plus error_type alias normalization.
	failColonA := getJSON[kpi.FailuresIndexResponse](t, cachedSrv.URL+"/api/v1/kpi/failures?window=30d&token=interactive_dialog&q=timeout:1")
	if failColonA.TokenFilter != "interactive_dialog" || failColonA.SearchQuery != "timeout:1" {
		t.Fatalf("failures colon A unexpected: token=%q q=%q", failColonA.TokenFilter, failColonA.SearchQuery)
	}
	failColonB := getJSON[kpi.FailuresIndexResponse](t, cachedSrv.URL+"/api/v1/kpi/failures?window=30d&token=interactive_dialog:timeout&q=1")
	if failColonB.TokenFilter != "interactive_dialog:timeout" || failColonB.SearchQuery != "1" {
		t.Fatalf("failures colon B collided with A: token=%q q=%q", failColonB.TokenFilter, failColonB.SearchQuery)
	}
	failAlias := getJSON[kpi.FailuresIndexResponse](t, cachedSrv.URL+"/api/v1/kpi/failures?window=30d&error_type=ui_timeout&token=interactive_dialog&q=timeout")
	if failAlias.ErrorTypeFilter != "UI Timeout" || failAlias.TokenFilter != "interactive_dialog" || failAlias.SearchQuery != "timeout" {
		t.Fatalf("failures error_type alias unexpected: type=%q token=%q q=%q",
			failAlias.ErrorTypeFilter, failAlias.TokenFilter, failAlias.SearchQuery)
	}

	searchRepo := getJSON[kpi.SearchResponse](t, env.ServerURL+"/api/v1/kpi/search?q=mattermost")
	if len(searchRepo.Repos) < 3 {
		t.Fatalf("expected >=3 repo matches for search?q=mattermost, got %+v", searchRepo.Repos)
	}
	searchPages := getJSON[kpi.SearchResponse](t, env.ServerURL+"/api/v1/kpi/search?q=flaky")
	if len(searchPages.Pages) == 0 || len(searchPages.Tests) == 0 {
		t.Fatalf("expected page & test matches for search?q=flaky, got pages=%+v tests=%+v", searchPages.Pages, searchPages.Tests)
	}

	// Verify category search matches canonical category even when error_class is NULL and message lacks "infra",
	// and verify repeated non-empty searches bypass kpiCache.
	var infraNullSig uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, first_seen_at)
		VALUES ($1, $2, NULL, 'connection refused on port 8065', 'e2e/boot.spec.ts:12', $3)
		RETURNING id
	`, strings.Repeat("a", 64), errorsig.AlgoVersion, time.Now().UTC()).Scan(&infraNullSig); err != nil {
		t.Fatalf("insert infra null sig: %v", err)
	}
	searchInfra1 := getJSON[kpi.SearchResponse](t, cachedSrv.URL+"/api/v1/kpi/search?q=infra")
	foundInfraSig := false
	for _, sig := range searchInfra1.FailureSignatures {
		if sig.SignatureID == infraNullSig.String() && sig.Category == "Infra" {
			foundInfraSig = true
			break
		}
	}
	if !foundInfraSig {
		t.Fatalf("expected search?q=infra to match NULL error_class Infra signature %s, got %+v", infraNullSig, searchInfra1.FailureSignatures)
	}
	uniqueInfraTitle := "InfraCacheBypassProbe_" + uuid.NewString()
	_ = insertTest(t, ctx, env.Pool, kpiredesign.RepoWebServer, "playwright", "h:"+uniqueInfraTitle, uniqueInfraTitle)
	searchBypass := getJSON[kpi.SearchResponse](t, cachedSrv.URL+"/api/v1/kpi/search?q="+url.QueryEscape(uniqueInfraTitle))
	if len(searchBypass.Tests) != 1 {
		t.Fatalf("expected non-empty search before seed miss to bypass cache? got %+v", searchBypass.Tests)
	}
	// Querying the same term again after inserting another record must also bypass cache.
	uniqueInfraTitle2 := uniqueInfraTitle + "_second"
	_ = insertTest(t, ctx, env.Pool, kpiredesign.RepoWebServer, "playwright", "h:"+uniqueInfraTitle2, uniqueInfraTitle2)
	searchBypass2 := getJSON[kpi.SearchResponse](t, cachedSrv.URL+"/api/v1/kpi/search?q="+url.QueryEscape(uniqueInfraTitle))
	if len(searchBypass2.Tests) != 2 {
		t.Fatalf("expected repeated non-empty search on cached server to see newly inserted test (cache bypassed), got len=%d (%+v)",
			len(searchBypass2.Tests), searchBypass2.Tests)
	}

	// Verify zero sentinel secret or error_context leak across all redesigned JSON responses.
	for _, ep := range []string{
		"/api/v1/kpi/overview?window=90d",
		"/api/v1/kpi/main-pass?window=30d",
		"/api/v1/kpi/repos/mattermost?window=30d",
		"/api/v1/kpi/flaky?window=14d",
		"/api/v1/kpi/triage?window=30d",
		"/api/v1/kpi/false-red?window=30d",
		"/api/v1/kpi/failures?window=30d",
		"/api/v1/kpi/search?q=timeout",
	} {
		raw := getRaw(t, env.ServerURL+ep)
		if strings.Contains(raw, kpiredesign.SentinelMarkerValue) || strings.Contains(raw, "error_context") {
			t.Fatalf("endpoint %s leaked sentinel secret or error_context", ep)
		}
	}
}

func TestM2b_PanelDegradationAndPR155Nitpicks(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)

	// 1. Verify RunPanel timeout degradation sets Degraded=true, Cache-Control: no-store, no ETag, and does NOT poison cache.
	slowPanel := kpi.RunPanel(ctx, 25*time.Millisecond, func(pCtx context.Context) (string, error) {
		var s string
		err := env.Pool.QueryRow(pCtx, `SELECT pg_sleep(0.5)::text`).Scan(&s)
		return s, err
	})
	if slowPanel.Error == nil || !slowPanel.Error.TimedOut {
		t.Fatalf("expected RunPanel timeout error, got %+v", slowPanel)
	}

	defaultF := kpi.ParseKPIQuery(nil, now, kpi.AllowlistOptions{}).Filters
	degradedStore := &kpi.Store{Pool: env.Pool, CacheTTL: time.Minute, PanelTimeout: time.Millisecond}
	ovDeg, err := degradedStore.QueryOverview(ctx, defaultF, "")
	if err != nil {
		t.Fatalf("QueryOverview under 1ms timeout returned top-level error instead of partial degradation: %v", err)
	}
	if !ovDeg.Degraded {
		t.Fatal("expected ovDeg.Degraded=true under 1ms panel timeout")
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/overview", nil)
	kpiapi.WriteJSONWithETag(rec, req, time.Minute, ovDeg, ovDeg.Degraded)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("degraded Cache-Control = %q, want no-store", cc)
	}
	if etag := rec.Header().Get("ETag"); etag != "" {
		t.Fatalf("degraded response must not set ETag, got %q", etag)
	}

	// Next call on healthy Store using same filters must succeed cleanly (degraded result wasn't cached).
	degradedStore.PanelTimeout = 3 * time.Second
	ovHealthy, err := degradedStore.QueryOverview(ctx, defaultF, "")
	if err != nil || ovHealthy.Degraded {
		t.Fatalf("expected healthy recovery after uncached degraded response, got (%+v, %v)", ovHealthy, err)
	}

	// 2. PR #155 nitpick: QueryFailureDetail sets AffectedTestsTruncated=true & AffectedTestsLimit=100 when >100 affected tests.
	var sigTrunc uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, first_seen_at)
		VALUES ($1, $2, 'TimeoutError', 'truncated test list failure', 'e2e/trunc.spec.ts:10', $3)
		RETURNING id
	`, strings.Repeat("9", 64), errorsig.AlgoVersion, now.Add(-time.Hour)).Scan(&sigTrunc); err != nil {
		t.Fatalf("insert sigTrunc: %v", err)
	}
	gidTrunc := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-trunc", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "trunc-sha-1",
		RunID: "trunc-run-1", Attempt: "1", Stage: "main", CreatedAt: now.Add(-time.Hour),
	})
	repTrunc := insertReport(t, ctx, env.Pool, gidTrunc, "shard-1", "")
	suiteTrunc := insertSuite(t, ctx, env.Pool, repTrunc, "Trunc")
	for i := range 102 {
		tid := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", fmt.Sprintf("h:trunc-%03d", i), fmt.Sprintf("Trunc > test %03d", i))
		insertCaseWithSig(t, ctx, env.Pool, suiteTrunc, tid, sigTrunc, fmt.Sprintf("test %03d", i), "failed", 0, i)
	}
	mustRefresh(t, ctx, env.Pool, gidTrunc)

	detailTrunc := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+sigTrunc.String()+"?window=30d")
	if !detailTrunc.AffectedTestsTruncated || detailTrunc.AffectedTestsLimit != 100 || len(detailTrunc.AffectedTests) != 100 {
		t.Fatalf("expected AffectedTestsTruncated=true limit=100 len=100, got truncated=%v limit=%d len=%d",
			detailTrunc.AffectedTestsTruncated, detailTrunc.AffectedTestsLimit, len(detailTrunc.AffectedTests))
	}

	// 3. PR #155 nitpick: FlakyTestRow.LastRunURL prefers failing attempt=1 over clean rerun attempt=2 on same commit+lane.
	tFlakyRerun := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:flaky-rerun-pref", "Rerun > prefers failed attempt")
	for i, sha := range []string{"rerun-sha-a", "rerun-sha-b"} {
		gid1 := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "playwright", Name: "e2e-rerun-pref", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "main", Commit: sha,
			RunID: fmt.Sprintf("rerun-%d", i), Attempt: "1", Stage: "main", CreatedAt: now.Add(-time.Duration(2+i*24) * time.Hour),
		})
		r1 := insertReport(t, ctx, env.Pool, gid1, "shard-1", "")
		s1 := insertSuite(t, ctx, env.Pool, r1, "Rerun")
		insertCase(t, ctx, env.Pool, s1, tFlakyRerun, "prefers failed attempt", "failed", 0, "", 0)
		insertCase(t, ctx, env.Pool, s1, tFlakyRerun, "prefers failed attempt", "passed", 1, "", 1)
		mustRefresh(t, ctx, env.Pool, gid1)

		// Newer clean rerun attempt=2 on the latest flaky commit.
		if i == 0 {
			gid2 := insertGroup(t, ctx, env.Pool, groupSeed{
				Framework: "playwright", Name: "e2e-rerun-pref", Status: "completed",
				Repo: "mattermost/mattermost", Branch: "main", Commit: sha,
				RunID: fmt.Sprintf("rerun-%d", i), Attempt: "2", Stage: "main", CreatedAt: now.Add(-1 * time.Hour),
			})
			r2 := insertReport(t, ctx, env.Pool, gid2, "shard-1", "")
			s2 := insertSuite(t, ctx, env.Pool, r2, "Rerun")
			insertCase(t, ctx, env.Pool, s2, tFlakyRerun, "prefers failed attempt", "passed", 0, "", 0)
			mustRefresh(t, ctx, env.Pool, gid2)
		}
	}
	flRerun := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?lane=e2e-rerun-pref&window=14d")
	if len(flRerun.Page.Items) != 1 || !strings.Contains(flRerun.Page.Items[0].LastRunURL, "gh_run_attempt=1") {
		t.Fatalf("expected flaky LastRunURL to prefer failing attempt=1 over passing rerun attempt=2, got %+v", flRerun.Page.Items)
	}
}

func TestM2b_BulkheadColdCacheAndConcurrency(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	if _, err := kpiredesign.Seed90DayMultiRepo(ctx, env.Pool, time.Now().UTC()); err != nil {
		t.Fatalf("Seed90DayMultiRepo: %v", err)
	}

	t.Run("MaxConcurrentQueries=1 cold cache", func(t *testing.T) {
		store1 := &kpi.Store{
			Pool:                 env.Pool,
			CacheTTL:             time.Minute,
			MaxConcurrentQueries: 1,
		}
		srv := httptest.NewServer(server.Build(server.Deps{
			Pool:     env.Pool,
			KPIStore: store1,
			Logger:   slog.New(slog.DiscardHandler),
		}))
		defer srv.Close()

		// Exercise every endpoint that resolves targets inside an outer bulkhead flight.
		ov := getJSON[kpi.OverviewResponse](t, srv.URL+"/api/v1/kpi/overview?window=30d")
		if ov.Degraded {
			t.Fatalf("MaxConcurrentQueries=1 overview degraded: cards=%+v mom=%+v scorecard=%+v",
				ov.Cards.Error, ov.MoMTable.Error, ov.Scorecard.Error)
		}

		store1.InvalidateCache()
		md := getJSON[kpi.MetricDetailResponse](t, srv.URL+"/api/v1/kpi/metrics/main-pass?window=30d")
		if md.Degraded {
			t.Fatalf("MaxConcurrentQueries=1 metric_detail degraded: hero=%+v lanes=%+v",
				md.Hero.Error, md.Lanes.Error)
		}

		store1.InvalidateCache()
		rd := getJSON[kpi.RepoDetailResponse](t, srv.URL+"/api/v1/kpi/repos/mattermost%2Fmattermost?window=30d")
		if rd.Degraded || rd.Repository != kpiredesign.RepoWebServer || len(rd.Notices) != 0 {
			t.Fatalf("MaxConcurrentQueries=1 repo_detail unexpected: degraded=%v repo=%q notices=%v",
				rd.Degraded, rd.Repository, rd.Notices)
		}

		store1.InvalidateCache()
		fl := getJSON[kpi.FlakyIndexResponse](t, srv.URL+"/api/v1/kpi/flaky?window=14d")
		if len(fl.Page.Items) == 0 {
			t.Fatal("MaxConcurrentQueries=1 flaky returned 0 items")
		}

		store1.InvalidateCache()
		fr := getJSON[kpi.FalseRedResponse](t, srv.URL+"/api/v1/kpi/false-red?window=30d")
		if fr.SampleSize == 0 && len(fr.ByRepo) == 0 {
			t.Fatalf("MaxConcurrentQueries=1 false-red returned empty payload: %+v", fr)
		}
	})

	t.Run("MaxConcurrentQueries=10 post-InvalidateCache saturation", func(t *testing.T) {
		store10 := &kpi.Store{
			Pool:                 env.Pool,
			CacheTTL:             time.Minute,
			MaxConcurrentQueries: 10,
		}
		srv := httptest.NewServer(server.Build(server.Deps{
			Pool:     env.Pool,
			KPIStore: store10,
			Logger:   slog.New(slog.DiscardHandler),
		}))
		defer srv.Close()

		// Warm and then invalidate to simulate post-upload cache flush under production concurrency=10.
		_ = getJSON[kpi.OverviewResponse](t, srv.URL+"/api/v1/kpi/overview?window=30d")
		store10.InvalidateCache()

		paths := []string{
			"/api/v1/kpi/overview?window=7d",
			"/api/v1/kpi/overview?window=14d",
			"/api/v1/kpi/overview?window=30d",
			"/api/v1/kpi/overview?window=90d",
			"/api/v1/kpi/metrics/main-pass?window=30d",
			"/api/v1/kpi/metrics/first-try?window=30d",
			"/api/v1/kpi/metrics/run-time?window=30d",
			"/api/v1/kpi/repos/mattermost%2Fmattermost?window=30d",
			"/api/v1/kpi/repos/mobile?window=30d",
			"/api/v1/kpi/repos/desktop?window=30d",
			"/api/v1/kpi/flaky?window=14d",
			"/api/v1/kpi/false-red?window=30d",
		}
		var wg sync.WaitGroup
		errs := make(chan error, len(paths))
		for _, p := range paths {
			wg.Add(1)
			go func(path string) {
				defer wg.Done()
				resp, err := http.Get(srv.URL + path) //nolint:gosec
				if err != nil {
					errs <- fmt.Errorf("%s: %w", path, err)
					return
				}
				body, readErr := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if readErr != nil {
					errs <- fmt.Errorf("%s: read body: %w", path, readErr)
					return
				}
				if resp.StatusCode != http.StatusOK {
					errs <- fmt.Errorf("%s: status=%d body=%s", path, resp.StatusCode, string(body))
					return
				}
				var degCheck struct {
					Degraded bool `json:"degraded"`
				}
				if err := json.Unmarshal(body, &degCheck); err != nil {
					errs <- fmt.Errorf("%s: decode body: %w (body=%s)", path, err, string(body))
					return
				}
				if degCheck.Degraded {
					errs <- fmt.Errorf("%s: degraded=true body=%s", path, string(body))
				}
			}(p)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
	})
}

func TestM2b_ValidateRepoFilterTransientDBRecovery(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	if _, err := kpiredesign.Seed90DayMultiRepo(ctx, env.Pool, time.Now().UTC()); err != nil {
		t.Fatalf("Seed90DayMultiRepo: %v", err)
	}

	cachedStore := &kpi.Store{
		Pool:         env.Pool,
		CacheTTL:     time.Minute,
		QueryTimeout: 1500 * time.Millisecond,
	}
	srv := httptest.NewServer(server.Build(server.Deps{
		Pool:     env.Pool,
		KPIStore: cachedStore,
		Logger:   slog.New(slog.DiscardHandler),
	}))
	defer srv.Close()

	// Lock `apps` briefly to force ResolveCanonicalRepo inside ValidateRepoFilter / QueryRepoDetail to time out.
	lockConn, err := env.Pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire lockConn: %v", err)
	}
	if _, err := lockConn.Exec(ctx, `BEGIN; LOCK TABLE apps IN ACCESS EXCLUSIVE MODE`); err != nil {
		lockConn.Release()
		t.Fatalf("lock apps: %v", err)
	}
	released := false
	releaseLock := func() {
		if released {
			return
		}
		released = true
		_, _ = lockConn.Exec(ctx, `ROLLBACK`)
		lockConn.Release()
	}
	defer releaseLock()

	ovTransient := getJSON[kpi.OverviewResponse](t, srv.URL+"/api/v1/kpi/overview?repo=mattermost/mattermost&window=30d")
	for _, n := range ovTransient.Notices {
		if strings.Contains(n, "unknown repo") {
			t.Fatalf("transient DB timeout falsely treated valid repo as unknown: notices=%v", ovTransient.Notices)
		}
	}
	if ovTransient.Filters.Repo != kpiredesign.RepoWebServer {
		t.Fatalf("transient DB timeout cleared repo filter to %q, want %q", ovTransient.Filters.Repo, kpiredesign.RepoWebServer)
	}

	// QueryRepoDetail must not return HTTP 200 "unknown repo" fallback on a transient DB error.
	rdResp, err := http.Get(srv.URL + "/api/v1/kpi/repos/mattermost%2Fmattermost?window=30d") //nolint:gosec
	if err != nil {
		t.Fatalf("repo detail during lock: %v", err)
	}
	_ = rdResp.Body.Close()
	if rdResp.StatusCode == http.StatusOK {
		t.Fatalf("expected non-200 status on transient DB timeout in QueryRepoDetail, got 200")
	}

	// Release lock so Postgres is healthy again; subsequent queries must NOT hit a poisoned "" cache entry.
	releaseLock()

	ovRecovered := getJSON[kpi.OverviewResponse](t, srv.URL+"/api/v1/kpi/overview?repo=mattermost/mattermost&window=7d")
	if ovRecovered.Degraded || ovRecovered.Filters.Repo != kpiredesign.RepoWebServer || len(ovRecovered.Notices) != 0 {
		t.Fatalf("expected clean recovery without poisoned canon-repo cache: degraded=%v repo=%q notices=%v",
			ovRecovered.Degraded, ovRecovered.Filters.Repo, ovRecovered.Notices)
	}

	rdRecovered := getJSON[kpi.RepoDetailResponse](t, srv.URL+"/api/v1/kpi/repos/mattermost%2Fmattermost?window=30d")
	if rdRecovered.Degraded || rdRecovered.Repository != kpiredesign.RepoWebServer || len(rdRecovered.Notices) != 0 {
		t.Fatalf("expected repo detail recovery: degraded=%v repo=%q notices=%v",
			rdRecovered.Degraded, rdRecovered.Repository, rdRecovered.Notices)
	}
}

func TestM2b_InvalidUTF8AndNulRepoAndReportFilters(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	if _, err := kpiredesign.Seed90DayMultiRepo(ctx, env.Pool, time.Now().UTC()); err != nil {
		t.Fatalf("Seed90DayMultiRepo: %v", err)
	}

	store := &kpi.Store{Pool: env.Pool, CacheTTL: time.Minute}
	for _, badRepo := range []string{"bad\x00repo", "bad\xffrepo", "bad\x00owner/bad\x00repo"} {
		targets, err := store.ResolveTargets(ctx, badRepo, time.Now().UTC())
		if err != nil {
			t.Fatalf("ResolveTargets(%q) failed: %v", badRepo, err)
		}
		if targets[kpi.MetricMainPassRate].Threshold <= 0 {
			t.Fatalf("ResolveTargets(%q) missing default threshold: %+v", badRepo, targets)
		}
	}

	for _, path := range []string{
		"/api/v1/kpi/repos/bad%00repo",
		"/api/v1/kpi/repos/bad%FFrepo",
		"/api/v1/kpi/repos/bad%00owner/bad%00repo",
		"/api/v1/kpi/repos/bad%FFowner/bad%FFrepo",
	} {
		rd := getJSON[kpi.RepoDetailResponse](t, env.ServerURL+path)
		if rd.Degraded || rd.Tiles.Data == nil || len(*rd.Tiles.Data) != 5 {
			t.Fatalf("%s unexpected fallback response: degraded=%v tiles=%+v", path, rd.Degraded, rd.Tiles.Data)
		}
		if len(rd.Notices) == 0 {
			t.Fatalf("%s expected fallback notices, got none", path)
		}
	}

	for _, path := range []string{
		"/api/v1/reports/grouped?repository=bad%00repo",
		"/api/v1/reports/grouped?repository=bad%FFrepo",
		"/api/v1/reports/grouped?branch_filter=branch:bad%00branch",
		"/api/v1/reports/grouped?branch_filter=branch:bad%FFbranch",
	} {
		raw := getRaw(t, env.ServerURL+path)
		var out struct {
			Notices []string `json:"notices"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		if len(out.Notices) == 0 {
			t.Fatalf("%s expected fallback notices, got body=%s", path, raw)
		}
	}

	for _, path := range []string{
		"/api/v1/reports/branch-filters?repository=bad%00repo",
		"/api/v1/reports/branch-filters?repository=bad%FFrepo",
	} {
		raw := getRaw(t, env.ServerURL+path)
		var out struct {
			Options []any    `json:"options"`
			Notices []string `json:"notices"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		if len(out.Options) != 0 || len(out.Notices) == 0 {
			t.Fatalf("%s expected empty options + notice, got %s", path, raw)
		}
	}
}
