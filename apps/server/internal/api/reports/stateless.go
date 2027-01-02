// Stateless per-job upload flow.
//
//	POST /api/v1/reports/begin                           — upsert report_group by composite key
//	POST /api/v1/reports/register                        — create a report entry + declare files
//	POST /api/v1/reports/upload/{rid}/{uid}/json         — streaming multipart
//	POST /api/v1/reports/upload/{rid}/{uid}/screenshots  — streaming multipart
//
// Each shard in a parallel CI matrix authenticates with its own GitHub
// Actions OIDC token and registers itself independently; no pre-registration
// or shared state across shards is required.
//
// Group lifecycle: /reports/begin declares total_reports_expected (the
// shard count). The group auto-finalizes to `completed` once that many
// child reports reach `complete`, counting orchestration workers that left
// a completed run without work (TryAutoCompleteGroup). Groups that go idle
// past the staleness window are flipped to `incomplete` by the reaper.

package reports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/ingest"
)

// ---------- request/response bodies ----------

type beginBody struct {
	Repository           string `json:"repository"`
	Commit               string `json:"commit"`
	GHRunID              string `json:"gh_run_id"`
	GHRunAttempt         string `json:"gh_run_attempt"`
	Framework            string `json:"framework"`
	Name                 string `json:"name"`
	RunGroup             string `json:"run_group,omitempty"`
	Branch               string `json:"branch"`
	GHPRNumber           *int   `json:"gh_pr_number,omitempty"`
	TotalReportsExpected int    `json:"total_reports_expected"`
	RunContext
}

type declaredFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type registerBody struct {
	Repository           string          `json:"repository"`
	Commit               string          `json:"commit"`
	GHRunID              string          `json:"gh_run_id"`
	GHRunAttempt         string          `json:"gh_run_attempt"`
	Framework            string          `json:"framework"`
	Name                 string          `json:"name"`
	RunGroup             string          `json:"run_group,omitempty"`
	Branch               string          `json:"branch"`
	GHPRNumber           *int            `json:"gh_pr_number,omitempty"`
	TotalReportsExpected *int            `json:"total_reports_expected,omitempty"`
	GHJobID              string          `json:"gh_job_id"`
	GHJobName            string          `json:"gh_job_name"`
	JSONFiles            []declaredFile  `json:"json_files"`
	Screenshots          []declaredFile  `json:"screenshots"`
	EnvironmentMetadata  json.RawMessage `json:"environment_metadata,omitempty"`
	RunContext
}

// ---------- handlers ----------

// Begin serves POST /api/v1/reports/begin. Upserts a report_group by composite
// key. Returns 200 with {report_id} whether the group already existed or was
// just created — the operation is idempotent.
//
// total_reports_expected is required and must be > 0. First non-null write
// wins; subsequent calls with a different value return 409 EXPECTED_REPORTS_MISMATCH
// to surface workflow misconfigurations rather than silently keeping the
// first-wins value.
func (h *Handlers) Begin(w http.ResponseWriter, r *http.Request) {
	sub, err := authapi.SubjectFromContext(r.Context())
	if err != nil {
		api.WriteError(w, r, api.ErrUnauthorized)
		return
	}
	var body beginBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	body.Repository = authapi.NormalizeRepository(body.Repository)
	if err := validateGroupKey(body.Repository, body.Commit, body.GHRunID, body.Framework, body.Name, body.Branch); err != nil {
		api.WriteError(w, r, err)
		return
	}
	if err := authapi.CheckRepoAccess(r.Context(), h.AuthzMode, sub, body.Repository); err != nil {
		api.WriteError(w, r, err)
		return
	}
	if body.TotalReportsExpected <= 0 {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST",
			"total_reports_expected is required and must be > 0")
		return
	}
	body.Normalize()
	if body.Stage != "" && !IsValidRunStage(body.Stage) {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("invalid stage %q", body.Stage))
		return
	}
	runAttempt := firstNonEmptyStr(body.GHRunAttempt, "1")
	total := body.TotalReportsExpected

	ctx := r.Context()
	var group reportGroupUpsert
	err = pgx.BeginFunc(ctx, h.Pool, func(tx pgx.Tx) error {
		var err error
		group, err = upsertReportGroup(ctx, tx,
			body.Repository, body.Commit, body.GHRunID, runAttempt, body.Framework,
			body.Name, body.RunGroup, body.Branch, body.GHPRNumber, &total, nil, body.RunContext)
		if err != nil {
			return err
		}
		return group.recheckCompletion(ctx, tx)
	})
	if err != nil {
		if errors.Is(err, errExpectedReportsMismatch) {
			api.WriteErrorCode(w, http.StatusConflict, "EXPECTED_REPORTS_MISMATCH",
				err.Error())
			return
		}
		if errors.Is(err, errRunGroupMismatch) {
			api.WriteErrorCode(w, http.StatusConflict, "RUN_GROUP_MISMATCH",
				err.Error())
			return
		}
		api.WriteError(w, r, err)
		return
	}
	if group.created {
		ref := refFromBranch(body.Branch)
		actor := actorFromContext(ctx)
		h.Publisher.ReportCreated(group.id, body.Framework, body.Repository, ref,
			body.Commit, actor, body.GHRunID, body.GHPRNumber, time.Now().UTC())
	}
	if group.reopened {
		h.Publisher.ReportUpdated(group.id, group.status, group.completedReports, nil, group.updatedAt)
	}
	h.refreshGroupSummaryBestEffort(ctx, group.id)
	writeJSON(w, http.StatusOK, map[string]any{"report_id": group.id.String()})
}

// Register serves POST /api/v1/reports/register. Looks up (or upserts) the
// report_group then creates one reports row under it. Declared file paths are
// validated (no traversal, size caps). Returns the uuids the uploader needs
// to stream files back to the server.
func (h *Handlers) Register(w http.ResponseWriter, r *http.Request) {
	sub, err := authapi.SubjectFromContext(r.Context())
	if err != nil {
		api.WriteError(w, r, api.ErrUnauthorized)
		return
	}
	var body registerBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	body.Repository = authapi.NormalizeRepository(body.Repository)
	if err := validateGroupKey(body.Repository, body.Commit, body.GHRunID, body.Framework, body.Name, body.Branch); err != nil {
		api.WriteError(w, r, err)
		return
	}
	if err := authapi.CheckRepoAccess(r.Context(), h.AuthzMode, sub, body.Repository); err != nil {
		api.WriteError(w, r, err)
		return
	}
	if body.TotalReportsExpected != nil && *body.TotalReportsExpected <= 0 {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST",
			"total_reports_expected, when supplied, must be > 0")
		return
	}
	body.Normalize()
	if body.Stage != "" && !IsValidRunStage(body.Stage) {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("invalid stage %q", body.Stage))
		return
	}
	runAttempt := firstNonEmptyStr(body.GHRunAttempt, "1")

	var env json.RawMessage
	if len(body.EnvironmentMetadata) > 0 {
		env = body.EnvironmentMetadata
	}

	// Validate declared files; reject anything that'd traverse or exceeds caps.
	acceptedJSON, rejectedJSON := validateDeclaredFiles(body.JSONFiles, h.MaxUploadBytes)
	acceptedSS, rejectedSS := validateDeclaredFiles(body.Screenshots, h.MaxArtifactBytes)

	// Create (or find existing) reports row for this gh_job_id.
	var apiKeyID *uuid.UUID
	var oidcSub *string
	if sub.Kind == "apikey" {
		apiKeyID = &sub.APIKeyID
	}
	if sub.Kind == "oidc" {
		s := sub.OIDCSubject
		oidcSub = &s
	}
	var jobID *string
	if body.GHJobID != "" {
		jobID = &body.GHJobID
	}
	var jobName *string
	if body.GHJobName != "" {
		jobName = &body.GHJobName
	}
	name := firstNonEmptyStr(body.GHJobName, body.Name)

	ctx := r.Context()
	var (
		group         reportGroupUpsert
		reportID      uuid.UUID
		reportCreated bool
	)
	err = pgx.BeginFunc(ctx, h.Pool, func(tx pgx.Tx) error {
		var err error
		group, err = upsertReportGroup(ctx, tx,
			body.Repository, body.Commit, body.GHRunID, runAttempt, body.Framework,
			body.Name, body.RunGroup, body.Branch, body.GHPRNumber, body.TotalReportsExpected, env, body.RunContext)
		if err != nil {
			return err
		}

		err = tx.QueryRow(ctx, `
			INSERT INTO reports (report_group_id, name, status, gh_job_id, gh_job_name,
			                     json_upload_status, screenshots_upload_status,
			                     uploaded_by_api_key_id, uploaded_by_oidc_subject, platform)
			VALUES ($1,$2,'processing',$3,$4,'started',$5,$6,$7,NULLIF($8,''))
			ON CONFLICT (report_group_id, gh_job_id) WHERE gh_job_id IS NOT NULL
			  DO UPDATE SET status='processing',
			                gh_job_name=EXCLUDED.gh_job_name,
			                platform=COALESCE(NULLIF(EXCLUDED.platform, ''), reports.platform),
			                updated_at=now()
			RETURNING id, (xmax = 0) AS created
		`, group.id, name, jobID, jobName,
			ssStartedIf(len(acceptedSS)), apiKeyID, oidcSub, body.Platform).Scan(&reportID, &reportCreated)
		if err != nil {
			return err
		}
		return group.recheckCompletion(ctx, tx)
	})
	if err != nil {
		if errors.Is(err, errExpectedReportsMismatch) {
			api.WriteErrorCode(w, http.StatusConflict, "EXPECTED_REPORTS_MISMATCH",
				err.Error())
			return
		}
		if errors.Is(err, errRunGroupMismatch) {
			api.WriteErrorCode(w, http.StatusConflict, "RUN_GROUP_MISMATCH",
				err.Error())
			return
		}
		api.WriteError(w, r, err)
		return
	}
	groupID := group.id
	if group.created {
		ref := refFromBranch(body.Branch)
		actor := actorFromContext(ctx)
		h.Publisher.ReportCreated(groupID, body.Framework, body.Repository, ref,
			body.Commit, actor, body.GHRunID, body.GHPRNumber, time.Now().UTC())
	}
	if group.reopened {
		h.Publisher.ReportUpdated(groupID, group.status, group.completedReports, nil, group.updatedAt)
	}

	// Count existing reports in group (diagnostic; web surfaces it).
	var reportsInGroup int
	_ = h.Pool.QueryRow(r.Context(),
		`SELECT count(*) FROM reports WHERE report_group_id = $1`, groupID).Scan(&reportsInGroup)

	if reportCreated {
		h.Publisher.ReportRegistered(groupID, reportID, name, body.GHJobID, body.GHJobName, "processing", time.Now().UTC())
	} else {
		h.Publisher.ReportEntryUpdated(groupID, reportID, "processing", time.Now().UTC())
	}
	h.refreshGroupSummaryBestEffort(r.Context(), groupID)

	writeJSON(w, http.StatusOK, map[string]any{
		"report_id":            groupID.String(),
		"upload_id":            reportID.String(),
		"reports_in_group":     reportsInGroup,
		"accepted_json_files":  fileNames(acceptedJSON),
		"rejected_json_files":  rejectedJSON,
		"accepted_screenshots": fileNames(acceptedSS),
		"rejected_screenshots": rejectedSS,
	})
}

// UploadJSON serves POST /api/v1/reports/upload/{rid}/{uid}/json. Streams each
// part of the multipart body to S3 and records a report_json_files row per
// accepted file.
func (h *Handlers) UploadJSON(w http.ResponseWriter, r *http.Request) {
	sub, err := authapi.SubjectFromContext(r.Context())
	if err != nil {
		api.WriteError(w, r, api.ErrUnauthorized)
		return
	}
	groupID, err := uuid.Parse(chi.URLParam(r, "rid"))
	if err != nil {
		api.WriteError(w, r, api.ErrBadRequest)
		return
	}
	reportID, err := uuid.Parse(chi.URLParam(r, "uid"))
	if err != nil {
		api.WriteError(w, r, api.ErrBadRequest)
		return
	}
	repository, err := requireReportInGroup(r.Context(), h.Pool, groupID, reportID)
	if err == nil {
		err = authapi.CheckRepoAccess(r.Context(), h.AuthzMode, sub, repository)
	}
	if err != nil {
		api.WriteError(w, r, err)
		return
	}

	uploaded, total, err := h.streamJSONFiles(w, r, reportID)
	if err != nil {
		_, _ = h.Pool.Exec(r.Context(),
			`UPDATE reports SET json_upload_status='failed', status='failed', error_message=$2, updated_at=now() WHERE id=$1`,
			reportID, err.Error())
		h.Publisher.ReportEntryUpdated(groupID, reportID, "failed", time.Now().UTC())
		api.WriteError(w, r, uploadError(err))
		return
	}
	_, _ = h.Pool.Exec(r.Context(),
		`UPDATE reports SET json_upload_status='completed', updated_at=now() WHERE id=$1`, reportID)
	bumpGroupLastUpload(r.Context(), h.Pool, groupID)

	// Respond once files are durably stored; extraction re-fetches and
	// parses every file sequentially and can take arbitrarily long as more
	// accumulate, so it must not hold the response open.
	writeJSON(w, http.StatusOK, map[string]any{
		"files_uploaded": uploaded,
		"files_total":    total,
	})

	//nolint:gosec // G118: detached by design — r.Context() is canceled once this handler returns.
	go h.finalizeJSONUpload(groupID, reportID)
}

// screenshotErrorPrefix marks a screenshot upload's error, so a later successful one can clear it;
// resultsErrorPrefix marks results that could not be read, which the reaper retries.
const (
	screenshotErrorPrefix = "screenshots: "
	resultsErrorPrefix    = "results could not be read: "
)

// extractRetryDelays are the waits before each retry of a failed extraction.
var extractRetryDelays = []time.Duration{time.Second, 2 * time.Second}

// finalizeJSONUpload extracts suites + test_cases from the JSON just
// uploaded, auto-finalizes the report/group, and refreshes the group
// summary. Runs after UploadJSON has responded, so it uses its own bounded
// context rather than r.Context(), which is canceled once the handler
// returns.
func (h *Handlers) finalizeJSONUpload(groupID, reportID uuid.UUID) {
	h.finalizeResults(context.Background(), groupID, reportID, true)
}

// shardLockClass namespaces the per-shard advisory locks (pg_advisory_lock's first key).
const shardLockClass int32 = 0x54534952 // "TSIR"

// finalizeSlots bounds concurrent finalizations. Each holds one pool connection for its shard lock while its
// extraction takes others, so a burst of uploads must not take the whole pool.
var finalizeSlots = make(chan struct{}, 4)

// lockShardRetry is how often a finalization waiting for its shard tries the lock again.
const lockShardRetry = 250 * time.Millisecond

// lockShard holds a per-shard Postgres advisory lock for one finalization, so two of them (an upload's and the
// reaper's, on any server) never interleave their delete-and-insert of the shard's suites. With wait, it tries
// again until ctx ends (a later upload must re-read everything), holding no connection while it waits; without,
// a held lock means another finalization is already at it, and the caller skips. The returned func releases it.
func (h *Handlers) lockShard(ctx context.Context, reportID uuid.UUID, wait bool) (func(), bool) {
	key := reportID.String() // hashed by Postgres: hashtext($2)
	for {
		conn, err := h.Pool.Acquire(ctx)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Warn("lock shard: acquire connection", slog.String("report_id", key), slog.String("error", err.Error()))
			}
			return nil, false
		}
		var locked bool
		err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1, hashtext($2))`, shardLockClass, key).Scan(&locked)
		if err == nil && locked {
			return func() {
				unlockCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if _, err := conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1, hashtext($2))`, shardLockClass, key); err != nil {
					// A lock that could not be released goes with its connection.
					_ = conn.Conn().Close(unlockCtx)
				}
				conn.Release()
			}, true
		}
		conn.Release()
		if err != nil || !wait {
			if err != nil && h.Logger != nil {
				h.Logger.Warn("lock shard", slog.String("report_id", key), slog.String("error", err.Error()))
			}
			return nil, false
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(lockShardRetry):
		}
	}
}

// finalizeResults reads a shard's stored results and completes it, within parent and at most five minutes; see
// finalizeJSONUpload. It takes a finalization slot, then the shard's lock (see lockShard): wait for an upload, skip
// if busy for the reaper.
func (h *Handlers) finalizeResults(parent context.Context, groupID, reportID uuid.UUID, wait bool) {
	// No caller frame above this goroutine to recover a panic; an unrecovered
	// one here would crash the whole process.
	defer func() {
		if p := recover(); p != nil && h.Logger != nil {
			h.Logger.Error("panic in json upload finalization",
				slog.String("report_id", reportID.String()),
				slog.Any("panic", p))
		}
	}()

	ctx, cancel := context.WithTimeout(parent, h.finalizeTimeout())
	defer cancel()
	// An upload already answered 200, so its results are read now or by the reaper: one that never got its turn
	// leaves the reason the reaper retries. The reaper never waits: a busy server or shard is skipped, keeping the
	// reason it already had, and tried again on its next tick.
	if wait {
		select {
		case finalizeSlots <- struct{}{}:
		case <-ctx.Done():
			h.resultsNotRead(groupID, reportID, "the server was too busy to read them in time")
			return
		}
	} else {
		select {
		case finalizeSlots <- struct{}{}:
		default:
			return
		}
	}
	releaseSlot := sync.OnceFunc(func() { <-finalizeSlots })
	defer releaseSlot()
	unlock, ok := h.lockShard(ctx, reportID, wait)
	if !ok {
		if wait {
			h.resultsNotRead(groupID, reportID, "another read of them did not finish in time")
		}
		return
	}
	releaseShard := sync.OnceFunc(unlock)
	defer releaseShard()

	// Fire suites_available if anything parsed; ReportEntryUpdated("processing")
	// even on zero-suite JSON so the UI's status icon still ticks forward.
	suiteCount, extractErr := h.extractReport(ctx, groupID, reportID)
	// The upload already answered 200, so the action will not resend: a store blip is retried here.
	for _, wait := range extractRetryDelays {
		if extractErr == nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
			suiteCount, extractErr = h.extractReport(ctx, groupID, reportID)
		}
	}
	if extractErr != nil {
		// Results that were not all read never complete the shard: it stays
		// `processing` with the reason, and the reaper or a re-upload retries it.
		// Record the failure on `reports` while still holding the shard lock and slot,
		// then release before refreshing group/KPI projections.
		if h.Logger != nil {
			h.Logger.Warn("json extraction failed",
				slog.String("report_id", reportID.String()),
				slog.String("error", extractErr.Error()))
		}
		errCtx, errCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer errCancel()
		h.recordResultsNotRead(errCtx, groupID, reportID, extractErr.Error())
		releaseShard()
		releaseSlot()
		refreshCtx, refreshCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer refreshCancel()
		h.refreshGroupSummaryBestEffort(refreshCtx, groupID)
		return
	}
	if !h.tryAutoFinalize(ctx, groupID, reportID, "json") && stillProcessing(ctx, h.Pool, reportID) {
		h.Publisher.ReportEntryUpdated(groupID, reportID, "processing", time.Now().UTC())
	}
	if suiteCount > 0 {
		h.Publisher.SuitesAvailable(reportID, suiteCount)
	}
	// Release the per-shard lock and finalization slot before refreshing group/KPI projections
	// so reaper retries of a newly-completed/reset shard are never skipped due to projection latency.
	releaseShard()
	releaseSlot()
	h.refreshGroupSummaryBestEffort(ctx, groupID)
}

// finalizeTimeout is how long one finalization of a shard's results may take, its wait for its turn included.
func (h *Handlers) finalizeTimeout() time.Duration {
	if h.FinalizeTimeout > 0 {
		return h.FinalizeTimeout
	}
	return 5 * time.Minute
}

// resultsNotRead leaves a shard whose results were not all read `processing` with the reason, which the reaper
// retries. Its own context: the finalization's may have run out. Only a shard still processing takes the reason;
// another upload of the same results may have completed it meanwhile.
func (h *Handlers) resultsNotRead(groupID, reportID uuid.UUID, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h.recordResultsNotRead(ctx, groupID, reportID, reason)
	h.refreshGroupSummaryBestEffort(ctx, groupID)
}

func (h *Handlers) recordResultsNotRead(ctx context.Context, groupID, reportID uuid.UUID, reason string) {
	res, err := h.Pool.Exec(ctx, `UPDATE reports SET error_message=$2, updated_at=now() WHERE id=$1 AND status='processing'`,
		reportID, resultsErrorPrefix+reason)
	if err == nil && res.RowsAffected() == 1 {
		h.Publisher.ReportEntryUpdated(groupID, reportID, "processing", time.Now().UTC())
	}
}

// UploadScreenshots serves POST /api/v1/reports/upload/{rid}/{uid}/screenshots.
func (h *Handlers) UploadScreenshots(w http.ResponseWriter, r *http.Request) {
	sub, err := authapi.SubjectFromContext(r.Context())
	if err != nil {
		api.WriteError(w, r, api.ErrUnauthorized)
		return
	}
	groupID, err := uuid.Parse(chi.URLParam(r, "rid"))
	if err != nil {
		api.WriteError(w, r, api.ErrBadRequest)
		return
	}
	reportID, err := uuid.Parse(chi.URLParam(r, "uid"))
	if err != nil {
		api.WriteError(w, r, api.ErrBadRequest)
		return
	}
	repository, err := requireReportInGroup(r.Context(), h.Pool, groupID, reportID)
	if err == nil {
		err = authapi.CheckRepoAccess(r.Context(), h.AuthzMode, sub, repository)
	}
	if err != nil {
		api.WriteError(w, r, err)
		return
	}

	uploaded, total, err := h.streamScreenshots(w, r, reportID)
	if err != nil {
		// Screenshots are attachments: losing them must not fail a shard whose
		// results landed (or still will), so only the screenshot status records it.
		// A results error outranks it: the screenshot reason is kept only where there is no other.
		_, _ = h.Pool.Exec(r.Context(), `
			UPDATE reports
			   SET screenshots_upload_status='failed',
			       error_message = CASE WHEN error_message IS NULL OR starts_with(error_message, $3) THEN $2 ELSE error_message END,
			       updated_at=now()
			 WHERE id=$1`, reportID, screenshotErrorPrefix+err.Error(), screenshotErrorPrefix)
		api.WriteError(w, r, uploadError(err))
		return
	}
	// A retry that lands clears its own earlier failure, never a results error.
	_, _ = h.Pool.Exec(r.Context(), `
		UPDATE reports
		   SET screenshots_upload_status='completed',
		       error_message = CASE WHEN starts_with(error_message, $2) THEN NULL ELSE error_message END,
		       updated_at=now()
		 WHERE id=$1`, reportID, screenshotErrorPrefix)
	bumpGroupLastUpload(r.Context(), h.Pool, groupID)

	// Best-effort link against whatever test_cases exist already. If JSON hasn't
	// been extracted yet, the linker runs again at end-of-UploadJSON and picks
	// these up from the still-unlinked pool.
	if linked, err := ingest.LinkScreenshots(r.Context(), h.Pool, reportID); err != nil && h.Logger != nil {
		h.Logger.Warn("screenshot link failed", slog.String("report_id", reportID.String()), slog.String("error", err.Error()))
	} else if linked > 0 && h.Logger != nil {
		h.Logger.Debug("screenshots linked", slog.Int("count", linked), slog.String("report_id", reportID.String()))
	}

	// Completion is the JSON finalization's alone: it runs after the results are
	// persisted, so a screenshot landing mid-extraction cannot complete the shard early.
	if stillProcessing(r.Context(), h.Pool, reportID) {
		h.Publisher.ReportEntryUpdated(groupID, reportID, "processing", time.Now().UTC())
	}
	h.refreshGroupSummaryBestEffort(r.Context(), groupID)

	writeJSON(w, http.StatusOK, map[string]any{
		"files_uploaded": uploaded,
		"files_total":    total,
	})
}

// ---------- internals ----------

// errExpectedReportsMismatch signals that an upsert was attempted with a
// total_reports_expected value that disagrees with what the existing row
// already stores. Surfaced as 409 EXPECTED_REPORTS_MISMATCH.
var errExpectedReportsMismatch = errors.New("total_reports_expected does not match existing report_group")

// errRunGroupMismatch signals a conflicting run_group on an existing row.
var errRunGroupMismatch = errors.New("run_group does not match existing report_group")

// bumpGroupLastUpload best-effort marks a report_group as recently active so
// the staleness reaper won't reap it. Called at the tail of every successful
// per-shard upload (json or screenshots). Errors are swallowed — a missed
// bump just means the reaper might mark the group `incomplete` slightly
// sooner; data correctness is unaffected.
func bumpGroupLastUpload(ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID) {
	_, _ = pool.Exec(ctx,
		`UPDATE report_groups SET last_upload_at = now() WHERE id = $1`, groupID)
}

type reportGroupUpsert struct {
	id               uuid.UUID
	created          bool
	reopened         bool
	status           string
	completedReports int
	updatedAt        time.Time
}

// upsertReportGroup upserts by the composite grouping key. The first
// non-null shard count and first non-empty run_group win. Conflicts leave
// the group unchanged. A group that completed with a NULL count reopens
// when it first receives a count. The caller rechecks it before committing.
func upsertReportGroup(
	ctx context.Context, tx pgx.Tx,
	repository, commit, runID, runAttempt, framework, name, runGroup, branch string,
	prNumber *int, totalReportsExpected *int, env json.RawMessage, runCtx RunContext,
) (reportGroupUpsert, error) {
	var group reportGroupUpsert
	var storedTotal *int
	var storedRunGroup *string
	runGroupArg := strings.TrimSpace(runGroup)
	runCtx.Normalize()
	explicitStage := runCtx.Stage != ""
	resolvedStage := ResolveRunStage(runCtx.Stage, runCtx.EventName, branch, prNumber)
	// Reconcile pre-normalization `<repo>.git` / whitespace groups created before
	// repository trimming so in-flight uploads keep landing on the original row
	// instead of splitting the group.
	targetRepo := repository
	rows, lookupErr := tx.Query(ctx, `
		SELECT repository
		  FROM report_groups
		 WHERE commit_sha = $1
		   AND gh_run_id = $2
		   AND name = $3
		   AND gh_run_attempt = $4
		 ORDER BY (repository = $5) DESC, created_at ASC
		 FOR UPDATE
	`, commit, runID, name, runAttempt, repository)
	if lookupErr != nil {
		return reportGroupUpsert{}, fmt.Errorf("lookup report_group: %w", lookupErr)
	}
	for rows.Next() {
		var existingRepo string
		if scanErr := rows.Scan(&existingRepo); scanErr != nil {
			rows.Close()
			return reportGroupUpsert{}, fmt.Errorf("scan report_group repository: %w", scanErr)
		}
		if existingRepo == repository || authapi.NormalizeRepository(existingRepo) == repository {
			targetRepo = existingRepo
			break
		}
	}
	rows.Close()
	if rowsErr := rows.Err(); rowsErr != nil {
		return reportGroupUpsert{}, fmt.Errorf("iterate report_group repositories: %w", rowsErr)
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO report_groups (
			framework, name, run_group, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, total_reports_expected, environment_metadata,
			stage, stage_explicit, event_name, base_ref, head_ref, platform, server_version, app_version, edition
		)
		VALUES (
			$1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,
			$9,$10,NULLIF($11::text,'')::jsonb,
			$12,$20,NULLIF($13,''),NULLIF($14,''),NULLIF($15,''),NULLIF($16,''),NULLIF($17,''),NULLIF($18,''),NULLIF($19,'')
		)
		ON CONFLICT (repository, commit_sha, gh_run_id, name, gh_run_attempt)
		  DO UPDATE SET updated_at = now(),
		                branch = CASE WHEN report_groups.branch = '' THEN EXCLUDED.branch ELSE report_groups.branch END,
		                gh_pr_number = COALESCE(report_groups.gh_pr_number, EXCLUDED.gh_pr_number),
		                environment_metadata = COALESCE(report_groups.environment_metadata, EXCLUDED.environment_metadata),
		                run_group = COALESCE(report_groups.run_group, EXCLUDED.run_group),
		                total_reports_expected = COALESCE(report_groups.total_reports_expected, EXCLUDED.total_reports_expected),
		                status = CASE WHEN report_groups.status = 'completed'
		                               AND report_groups.total_reports_expected IS NULL
		                               AND EXCLUDED.total_reports_expected IS NOT NULL
		                              THEN 'in_progress' ELSE report_groups.status END,
		                last_upload_at = CASE WHEN report_groups.status = 'completed'
		                                       AND report_groups.total_reports_expected IS NULL
		                                       AND EXCLUDED.total_reports_expected IS NOT NULL
		                                      THEN now() ELSE report_groups.last_upload_at END,
		                stage = CASE
		                    WHEN $20 THEN EXCLUDED.stage
		                    WHEN NOT report_groups.stage_explicit AND report_groups.stage = 'other' AND EXCLUDED.stage <> 'other'
		                    THEN EXCLUDED.stage
		                    ELSE report_groups.stage
		                END,
		                stage_explicit = report_groups.stage_explicit OR $20,
		                event_name = COALESCE(NULLIF(report_groups.event_name, ''), EXCLUDED.event_name),
		                base_ref = COALESCE(NULLIF(report_groups.base_ref, ''), EXCLUDED.base_ref),
		                head_ref = COALESCE(NULLIF(report_groups.head_ref, ''), EXCLUDED.head_ref),
		                platform = COALESCE(NULLIF(report_groups.platform, ''), EXCLUDED.platform),
		                server_version = COALESCE(NULLIF(report_groups.server_version, ''), EXCLUDED.server_version),
		                app_version = COALESCE(NULLIF(report_groups.app_version, ''), EXCLUDED.app_version),
		                edition = COALESCE(NULLIF(report_groups.edition, ''), EXCLUDED.edition)
		RETURNING id, (xmax = 0) AS created, total_reports_expected, run_group,
		          (old.status = 'completed' AND new.status = 'in_progress') IS TRUE AS reopened
	`, framework, name, runGroupArg, targetRepo, branch, commit, runID, runAttempt,
		prNumber, totalReportsExpected, string(env),
		resolvedStage, runCtx.EventName, runCtx.BaseRef, runCtx.HeadRef,
		runCtx.Platform, runCtx.ServerVersion, runCtx.AppVersion, runCtx.Edition, explicitStage,
	).Scan(&group.id, &group.created, &storedTotal, &storedRunGroup, &group.reopened)
	if err != nil {
		return reportGroupUpsert{}, fmt.Errorf("upsert report_group: %w", err)
	}
	// Return conflicts from inside the transaction so no fields from a
	// rejected request take effect, even if one of them was unset.
	if !group.created && totalReportsExpected != nil && storedTotal != nil && *storedTotal != *totalReportsExpected {
		return reportGroupUpsert{}, fmt.Errorf("%w: requested=%d stored=%d",
			errExpectedReportsMismatch, *totalReportsExpected, *storedTotal)
	}
	if !group.created && runGroupArg != "" && storedRunGroup != nil && *storedRunGroup != "" && runGroupArg != *storedRunGroup {
		return reportGroupUpsert{}, fmt.Errorf("%w: requested=%s stored=%s",
			errRunGroupMismatch, runGroupArg, *storedRunGroup)
	}
	return group, nil
}

// recheckCompletion looks at the finished shards in the same transaction
// that filled the count. A retry can safely repeat the whole update.
func (g *reportGroupUpsert) recheckCompletion(ctx context.Context, tx pgx.Tx) error {
	if !g.reopened {
		return nil
	}
	completed, count, updatedAt, err := TryAutoCompleteGroup(ctx, tx, g.id)
	if err != nil {
		return fmt.Errorf("recheck reopened report_group: %w", err)
	}
	if completed {
		g.status, g.completedReports, g.updatedAt = "completed", count, updatedAt
		return nil
	}
	return tx.QueryRow(ctx, `
		SELECT g.status, g.updated_at,
		       (SELECT count(*) FROM reports WHERE report_group_id = g.id AND status = 'complete')
		  FROM report_groups g WHERE g.id = $1
	`, g.id).Scan(&g.status, &g.updatedAt, &g.completedReports)
}

// refFromBranch turns "main" → "refs/heads/main" so the event payload looks
// like a real GitHub OIDC ref.
func refFromBranch(branch string) string {
	if branch == "" {
		return ""
	}
	if strings.HasPrefix(branch, "refs/") {
		return branch
	}
	return "refs/heads/" + branch
}

// extractReport pulls every uploaded JSON file for reportID from S3, runs the
// framework-specific parser, consolidates into suites + test_cases, and runs
// the screenshot linker to resolve anything UploadScreenshots already staged.
// Returns the number of suites persisted.
//
// Multi-batch idempotency: if the same JSON files are re-uploaded (or
// additional batches arrive), we wipe the existing suites for the report
// first so we don't duplicate rows — cascades clear test_cases.
func (h *Handlers) extractReport(ctx context.Context, groupID, reportID uuid.UUID) (int, error) {
	var framework string
	if err := h.Pool.QueryRow(ctx,
		`SELECT g.framework FROM report_groups g
		 WHERE g.id = $1`, groupID).Scan(&framework); err != nil {
		return 0, fmt.Errorf("fetch framework: %w", err)
	}

	jsonRows, err := h.Pool.Query(ctx,
		`SELECT object_key FROM report_json_files WHERE report_id = $1 ORDER BY created_at, id`, reportID)
	if err != nil {
		return 0, fmt.Errorf("list report_json_files: %w", err)
	}
	var keys []string
	for jsonRows.Next() {
		var k string
		if err := jsonRows.Scan(&k); err != nil {
			jsonRows.Close()
			return 0, err
		}
		keys = append(keys, k)
	}
	jsonRows.Close()
	if len(keys) == 0 {
		return 0, nil
	}

	if _, err := h.Pool.Exec(ctx, `DELETE FROM suites WHERE report_id = $1`, reportID); err != nil {
		return 0, fmt.Errorf("wipe suites: %w", err)
	}

	var allSuites []ingest.ExtractedSuite
	var reportStart, reportEnd *time.Time
	seq := 0
	unread := 0
	for _, key := range keys {
		rc, _, err := h.Store.Get(ctx, key)
		if err != nil {
			unread++
			if h.Logger != nil {
				h.Logger.Warn("fetch json from store",
					slog.String("object_key", key), slog.String("error", err.Error()))
			}
			continue
		}
		body, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			unread++
			if h.Logger != nil {
				h.Logger.Warn("read json body",
					slog.String("object_key", key), slog.String("error", readErr.Error()))
			}
			continue
		}
		// Write-time shard ingest stays on canonical shared rules regardless of
		// TSIO_STATUS_RULE so stored test_cases.status values remain lossless.
		suites, ps, pe := ingest.Extract(framework, body, &seq)
		if len(suites) == 0 {
			suites, ps, pe = ingest.Extract("", body, &seq)
		}
		allSuites = append(allSuites, suites...)
		reportStart = earlier(reportStart, ps)
		reportEnd = later(reportEnd, pe)
	}

	// Collapse duplicate suites by (file, title) before consolidation. A
	// shard that uploads multiple JSONs for the same spec — e.g. an
	// orchestration worker that ran a spec, failed, and ran the retest under
	// the same gh_job_id — would otherwise produce two suite rows on the
	// dashboard for the same file.
	allSuites = ingest.MergeSuitesByFile(allSuites)

	totals, err := ingest.Consolidate(ctx, h.Pool, reportID, allSuites, reportStart, reportEnd)
	if err != nil {
		return 0, fmt.Errorf("consolidate: %w", err)
	}
	if _, err := ingest.LinkScreenshots(ctx, h.Pool, reportID); err != nil && h.Logger != nil {
		h.Logger.Warn("link screenshots post-extract",
			slog.String("report_id", reportID.String()), slog.String("error", err.Error()))
	}
	// What was read is kept, but a shard missing a results file has not landed its results.
	if unread > 0 {
		return totals.Suites, fmt.Errorf("%d of %d result files could not be read", unread, len(keys))
	}
	return totals.Suites, nil
}

func earlier(a, b *time.Time) *time.Time {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case b.Before(*a):
		return b
	default:
		return a
	}
}

func later(a, b *time.Time) *time.Time {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case b.After(*a):
		return b
	default:
		return a
	}
}

// actorFromContext pulls the OIDC subject (or session user) from the request
// context for ReportCreated event payloads. Empty when no auth subject.
func actorFromContext(ctx context.Context) string {
	if sub, err := authapi.SubjectFromContext(ctx); err == nil {
		if sub.OIDCClaims != nil {
			return sub.OIDCClaims.Subject
		}
		return sub.OIDCSubject
	}
	return ""
}

func requireReportInGroup(ctx context.Context, pool *pgxpool.Pool, groupID, reportID uuid.UUID) (string, error) {
	var repository string
	err := pool.QueryRow(ctx, `
		SELECT g.repository FROM reports r
		JOIN report_groups g ON g.id = r.report_group_id
		WHERE r.id=$1 AND r.report_group_id=$2`,
		reportID, groupID).Scan(&repository)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", api.ErrNotFound
	}
	return repository, err
}

// streamJSONFiles reads `files` parts from the multipart body, writes each to
// S3 under reports/{reportID}/json/{path}, and records a report_json_files row
// per accepted file.
func (h *Handlers) streamJSONFiles(w http.ResponseWriter, r *http.Request, reportID uuid.UUID) (int, int, error) {
	return h.streamMultipart(w, r, reportID, "json", h.MaxUploadBytes, maxJSONParts,
		func(ctx context.Context, objectKey, _ string, size int64, sum string) error {
			_, err := h.Pool.Exec(ctx, `
				INSERT INTO report_json_files (report_id, object_key, size_bytes, sha256)
				VALUES ($1,$2,$3,$4) ON CONFLICT (object_key) DO NOTHING
			`, reportID, objectKey, size, sum)
			return err
		})
}

// streamScreenshots reads `files` parts from the multipart body, writes each
// to S3 under reports/{reportID}/screenshots/{path}, and inserts a
// report_screenshots staging row (case_id NULL until LinkScreenshots runs).
func (h *Handlers) streamScreenshots(w http.ResponseWriter, r *http.Request, reportID uuid.UUID) (int, int, error) {
	return h.streamMultipart(w, r, reportID, "screenshots", h.MaxArtifactBytes, maxScreenshotParts,
		func(ctx context.Context, objectKey, relativePath string, size int64, _ string) error {
			testName := ingest.DeriveTestNameFromPath(relativePath)
			screenshotType := ingest.DeriveScreenshotType(relativePath)
			var stype *string
			if screenshotType != "" {
				stype = &screenshotType
			}
			_, err := h.Pool.Exec(ctx, `
				INSERT INTO report_screenshots (report_id, filename, s3_key, size_bytes, test_name, screenshot_type)
				VALUES ($1,$2,$3,$4,$5,$6)
				ON CONFLICT (s3_key) DO NOTHING
			`, reportID, relativePath, objectKey, size, testName, stype)
			return err
		})
}

// Registration does not persist declared counts or sizes, so the request total is
// capped at MaxUploadBytes and parts at these constants.
const (
	maxJSONParts       = 1000
	maxScreenshotParts = 10000
)

var errTooManyParts = errors.New("too many multipart parts")

// uploadError maps a stream failure to 413 when a request-level limit tripped, else 400.
func uploadError(err error) error {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) || errors.Is(err, errTooManyParts) {
		return fmt.Errorf("%w: %v", api.ErrTooLarge, err)
	}
	return fmt.Errorf("%w: %v", api.ErrBadRequest, err)
}

// streamMultipart reads parts named "files", writes each to S3 at
// reports/{reportID}/{kind}/{relativePath}, and invokes onFile for each
// accepted upload so the caller can record a typed DB row. Returns
// (uploaded_count, total_count, error).
func (h *Handlers) streamMultipart(
	w http.ResponseWriter, r *http.Request, reportID uuid.UUID, kind string, maxBytes int64, maxParts int,
	onFile func(ctx context.Context, objectKey, relativePath string, size int64, sum string) error,
) (int, int, error) {
	r.Body = http.MaxBytesReader(w, r.Body, h.MaxUploadBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		return 0, 0, fmt.Errorf("multipart: %w", err)
	}
	uploaded := 0
	total := 0
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return uploaded, total, err
		}
		total++
		if total > maxParts {
			return uploaded, total, errTooManyParts
		}
		// part.FileName() passes the filename through filepath.Base, which
		// silently strips directory components — fatal when the uploader is
		// sending relative paths like "Suite-test-chrome/test-failed-1.png".
		// Parse the raw Content-Disposition header ourselves so the directory
		// survives. See Go mime/multipart source for the stripping.
		name := rawFileName(part.Header.Get("Content-Disposition"))
		if name == "" || !safeRelativePath(name) {
			_ = part.Close()
			continue
		}
		objectKey := fmt.Sprintf("reports/%s/%s/%s", reportID, kind, name)
		contentType := part.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		buf, size, sum, err := readLimited(part, maxBytes)
		_ = part.Close()
		if err != nil {
			return uploaded, total, err
		}
		if err := h.Store.Put(r.Context(), objectKey, strings.NewReader(string(buf)), contentType, size); err != nil {
			return uploaded, total, fmt.Errorf("store.Put %s: %w", objectKey, err)
		}
		if onFile != nil {
			if err := onFile(r.Context(), objectKey, name, size, sum); err != nil {
				return uploaded, total, err
			}
		}
		uploaded++
	}
	return uploaded, total, nil
}

// readLimited reads up to maxBytes from r and returns the bytes, size, and
// hex-encoded sha256. Errors if maxBytes is exceeded.
func readLimited(r io.Reader, maxBytes int64) ([]byte, int64, string, error) {
	h := sha256.New()
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 32*1024)
	var size int64
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			if size+int64(n) > maxBytes {
				return nil, 0, "", fmt.Errorf("file exceeds %d bytes", maxBytes)
			}
			size += int64(n)
			buf = append(buf, tmp[:n]...)
			_, _ = h.Write(tmp[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, "", err
		}
	}
	return buf, size, hex.EncodeToString(h.Sum(nil)), nil
}

// validateGroupKey ensures the composite identity fields are populated. Branch
// is intentionally NOT required — /reports/begin doesn't carry it;
// /reports/register is where it's set.
func validateGroupKey(repository, commit, runID, framework, name, _ string) error {
	if repository == "" || commit == "" || runID == "" || name == "" {
		return fmt.Errorf("%w: repository, commit, gh_run_id, and name are required", api.ErrBadRequest)
	}
	switch framework {
	case "playwright", "cypress", "detox", "maestro":
	default:
		return fmt.Errorf("%w: framework must be playwright|cypress|detox|maestro", api.ErrBadRequest)
	}
	return nil
}

// validateDeclaredFiles filters a declared-file list into accepted + rejected
// (with a reason) buckets.
func validateDeclaredFiles(fs []declaredFile, maxBytes int64) ([]declaredFile, []map[string]any) {
	accepted := make([]declaredFile, 0, len(fs))
	rejected := make([]map[string]any, 0)
	for _, f := range fs {
		if !safeRelativePath(f.Path) {
			rejected = append(rejected, map[string]any{"path": f.Path, "reason": "UNSAFE_PATH"})
			continue
		}
		if f.Size > maxBytes {
			rejected = append(rejected, map[string]any{"path": f.Path, "reason": "TOO_LARGE"})
			continue
		}
		accepted = append(accepted, f)
	}
	return accepted, rejected
}

// rawFileName parses the `filename` parameter out of a Content-Disposition
// header without Go's filepath.Base mangling, so uploads that carry a
// relative directory (e.g. "Suite/test-failed-1.png") keep their path.
func rawFileName(contentDisposition string) string {
	if contentDisposition == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(contentDisposition)
	if err != nil {
		return ""
	}
	return params["filename"]
}

// safeRelativePath rejects absolute paths, .. traversals, and empty segments.
func safeRelativePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") {
		return false
	}
	cleaned := path.Clean(p)
	if cleaned == "." || strings.HasPrefix(cleaned, "../") || cleaned == ".." {
		return false
	}
	// `path.Clean` doesn't resolve symbolic cases; an extra guard:
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func fileNames(fs []declaredFile) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Path
	}
	return out
}

func ssStartedIf(n int) *string {
	if n == 0 {
		return nil
	}
	s := "started"
	return &s
}

// tryAutoFinalize finalizes the report (and possibly its group) once its
// results (json) have been extracted and persisted. It flips the row from
// `processing` to `complete` and publishes ReportEntryUpdated("complete"). When that flip happens, it
// then attempts to flip the parent group from `in_progress` (or `incomplete`) to `completed`
// once enough workers have accounted for themselves (see TryAutoCompleteGroup), and publishes
// ReportUpdated("completed") so a dashboard that showed the group in progress,
// or incomplete, sees it finish. Returns true
// when the per-report flip occurred — callers should skip publishing the
// usual ReportEntryUpdated("processing") event so the UI doesn't see a
// "complete → processing" sequence.
func (h *Handlers) tryAutoFinalize(ctx context.Context, groupID, reportID uuid.UUID, source string) bool {
	flipped, err := tryAutoCompleteReport(ctx, h.Pool, reportID)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("auto-complete report failed",
				slog.String("report_id", reportID.String()),
				slog.String("source", source),
				slog.String("error", err.Error()))
		}
		return false
	}
	if !flipped {
		return false
	}
	h.Publisher.ReportEntryUpdated(groupID, reportID, "complete", time.Now().UTC())
	completed, completedReports, updatedAt, err := TryAutoCompleteGroup(ctx, h.Pool, groupID)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("auto-complete group failed",
				slog.String("group_id", groupID.String()),
				slog.String("error", err.Error()))
		}
		return true
	}
	if completed {
		h.Publisher.ReportUpdated(groupID, "completed", completedReports, nil, updatedAt)
	}
	return true
}

// tryAutoCompleteReport flips a report from `processing` to `complete` once
// its results have landed: json_upload_status='completed'. Screenshots do not
// gate it — they are attachments, linked whenever they arrive, and one that
// never arrives (a gateway timeout on a large upload) must not leave the shard,
// and so its group, waiting until the reaper calls the run incomplete.
// Idempotent — repeated calls on an already-`complete` row affect zero rows.
// Returns true when this call performed the flip; the caller publishes
// ReportEntryUpdated and considers auto-completing the parent group.
func tryAutoCompleteReport(ctx context.Context, pool *pgxpool.Pool, reportID uuid.UUID) (bool, error) {
	res, err := pool.Exec(ctx, `
		UPDATE reports
		   SET status = 'complete',
		       error_message = CASE WHEN starts_with(error_message, $2) THEN NULL ELSE error_message END,
		       updated_at = now()
		 WHERE id = $1
		   AND status = 'processing'
		   AND json_upload_status = 'completed'
	`, reportID, resultsErrorPrefix)
	if err != nil {
		return false, err
	}
	return res.RowsAffected() == 1, nil
}

// stillProcessing reports whether a report is still `processing`, so a late
// upload step does not announce "processing" for one already complete.
func stillProcessing(ctx context.Context, pool *pgxpool.Pool, reportID uuid.UUID) bool {
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM reports WHERE id = $1`, reportID).Scan(&status); err != nil {
		return false
	}
	return status == "processing"
}

// TryAutoCompleteGroup flips a report_group from `in_progress` to `completed`,
// or from `incomplete` when a shard's results finish after the reaper closed it
// (the reaper retried them once the store was back).
// Dual-mode predicate:
//
//   - When total_reports_expected is set, flip when count(reports.complete) +
//     no-work workers >= total_reports_expected. The controller declared a
//     shard count up front and we wait for that many workers to account for
//     themselves. A no-work worker (orchestration_no_work_workers) left the
//     matching orchestration run without ever holding a lease; it counts only
//     once that run is `completed`, so every unit ran, and only while it has
//     no lease or report of its own. No-work workers count only once every
//     worker that held a lease on the run has a complete report: on a GitHub
//     re-run of failed jobs, a worker whose upload failed is retried under a
//     new job id and records no work, and that record must not fill the slot
//     of the missing report. A worker that leased units and never uploaded,
//     or never reached the orchestrator, still leaves the group short.
//   - When total_reports_expected is NULL (group was seeded via /reports/register
//     without a prior /reports/begin), flip on any per-shard upload finalization.
//     Without a declared count, "we have data" is the strongest terminal signal
//     we can offer.
//
// Idempotent — a repeat call after the flip is a no-op. Report and no-work
// completion paths call after their own write commits. The upsert path
// calls within its transaction when a newly declared count reopens a group.
// Returns whether this call performed the flip, with the group's
// complete-report count and new updated_at for the ReportUpdated event.
func TryAutoCompleteGroup(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, groupID uuid.UUID) (bool, int, time.Time, error) {
	var completedReports int
	var updatedAt time.Time
	err := db.QueryRow(ctx, `
		UPDATE report_groups g
		   SET status = 'completed', updated_at = now()
		 WHERE g.id = $1
		   AND g.status IN ('in_progress', 'incomplete')
		   AND (
		       g.total_reports_expected IS NULL
		       OR (SELECT count(*) FROM reports
		            WHERE report_group_id = g.id AND status = 'complete')
		        + (SELECT count(*)
		             FROM orchestration_runs o
		             JOIN orchestration_no_work_workers nw ON nw.run_id = o.id
		            WHERE o.repository = g.repository AND o.commit_sha = g.commit_sha
		              AND o.gh_run_id = g.gh_run_id AND o.name = g.name
		              AND o.gh_run_attempt = g.gh_run_attempt
		              AND o.status = 'completed'
		              AND NOT EXISTS (SELECT 1 FROM leases l
		                               WHERE l.run_id = o.id AND l.gh_job_id = nw.gh_job_id)
		              AND NOT EXISTS (SELECT 1 FROM reports r
		                               WHERE r.report_group_id = g.id AND r.gh_job_id = nw.gh_job_id)
		              AND NOT EXISTS (SELECT 1 FROM leases l
		                               WHERE l.run_id = o.id
		                                 AND NOT EXISTS (SELECT 1 FROM reports r
		                                                  WHERE r.report_group_id = g.id AND r.gh_job_id = l.gh_job_id
		                                                    AND r.status = 'complete')))
		          >= g.total_reports_expected
		   )
		RETURNING (SELECT count(*) FROM reports WHERE report_group_id = $1 AND status = 'complete'), g.updated_at
	`, groupID).Scan(&completedReports, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, 0, time.Time{}, nil
	}
	if err != nil {
		return false, 0, time.Time{}, err
	}
	return true, completedReports, updatedAt, nil
}
