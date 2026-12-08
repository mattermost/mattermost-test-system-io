package orchestration

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// CompleteOutcome summarizes the side-effects of a successful RecordCompletion
// call. Handlers consume this to emit live events and to construct the HTTP
// response.
//
// Counter invariants maintained across every state transition the
// orchestration domain performs. All transitions are atomic with their
// owning transaction; the per-row state column on dispatch_units is updated
// in lockstep with the run-level counters on orchestration_runs. The
// orchestration_runs_counts_ck CHECK constraint
//
//	pending_count + leased_count + completed_pass_count + completed_fail_count
//	  + completed_skipped_count + abandoned_count = total_units
//
// is preserved at the end of every transition. retest_eligible_count is a
// derived SUBSET of completed_fail_count (units waiting to be re-leased) and
// is intentionally NOT included in the sum — it is bookkeeping for the
// run-completion gate (a run completes only when this count is zero).
//
// State transitions and the counter deltas they apply:
//
//	pending  -> leased         (AtomicCheckout):
//	             pending--, leased++
//	leased   -> pending        (Reaper.expireOneLease, on lease timeout):
//	             leased--, pending++
//	leased   -> completed_pass / completed_skipped (RecordCompletion):
//	             leased--, <target>_count++
//	leased   -> completed_fail (RecordCompletion):
//	             leased--, completed_fail++
//	             unit.fail_count++
//	             when retest_on_fail AND new fail_count <= retest_budget:
//	               retest_eligible_count++
//	completed_fail -> leased   (AtomicRetestCheckout, retest dispatch):
//	             completed_fail--, leased++, retest_eligible_count--
//	pending|leased -> abandoned (Reaper.markRunTimedOut):
//	             pending=0, leased=0, abandoned += sum of moved
//
// A timeout-driven re-lease (lease expired without a report) does NOT
// increment fail_count — it is not a definitive failure. Only an explicit
// `failed`/`timedOut`/`interrupted` status from a worker bumps fail_count.
type CompleteOutcome struct {
	LeaseID           uuid.UUID
	LateReport        bool
	Idempotent        bool // true when the lease was already released-completed (first answer wins)
	UnitStatesChanged []UnitStateChange
	SupersededUnitIDs []uuid.UUID
	RunNowCompleted   bool
	RunCounts         RunCounts
}

// RecordCompletion applies a worker's complete payload against the worker's
// most recent lease for the run. Late reports are accepted; duplicate reports
// against an already-completed lease are idempotent (200, no-op).
//
// The composite identity uniquely names the run; the (run, gh_job_id) tuple
// uniquely names the worker — together they resolve the lease without the
// worker needing to remember a server-issued lease id.
func (s *Store) RecordCompletion(
	ctx context.Context,
	identity CompositeIdentity,
	worker WorkerIdentity,
	results []SpecResult,
) (*CompleteOutcome, error) {
	receivedAt := time.Now().UTC()

	run, err := s.FindRunByIdentity(ctx, identity)
	if err != nil {
		return nil, err
	}

	var (
		lease             *Lease
		idempotent        bool
		lateReport        bool
		stateChanges      []UnitStateChange
		supersededUnitIDs = []uuid.UUID{}
		supersededUnits   []supersededUnit
		runNowCompleted   bool
		updatedCounts     RunCounts
	)

	txErr := s.inTx(ctx, func(tx pgx.Tx) error {
		// Lock the lease row first, matching expireOneLease's lock order
		// (leases -> attempts -> dispatch_units -> orchestration_runs).
		// Leases are keyed by (run, gh_job_name, gh_job_id) per OpenAPI contract; each GHA job has a distinct gh_job_id.
		var err error
		lease, err = findLeaseByWorkerForUpdateTx(ctx, tx, run.ID, worker)
		if err != nil {
			return err
		}

		// Idempotent path: if the lease is already released as 'completed',
		// first answer wins (no DB mutation, no events).
		if lease.ReleasedAt != nil && lease.ReleaseReason != nil && *lease.ReleaseReason == LeaseReleaseCompleted {
			counts, _, err := readRunCountsAndStatusTx(ctx, tx, run.ID)
			if err != nil {
				return err
			}
			idempotent = true
			updatedCounts = counts
			return nil
		}

		// All-or-nothing: results must cover every (lease, spec_path) attempt row.
		specsInLease, err := specsForLeaseTx(ctx, tx, lease.ID)
		if err != nil {
			return err
		}
		if err := validateResultsCoverLease(results, specsInLease); err != nil {
			return err
		}

		now := time.Now().UTC()
		lateReport = isLateReportOrReleased(receivedAt, lease.Deadline, lease.ReleasedAt)

		// Update the per-spec attempts rows.
		if err := updateAttemptsForCompletionTx(ctx, tx, lease.ID, results, lateReport, now); err != nil {
			return err
		}

		// Group results by dispatch_unit and lock each unit FOR UPDATE OF du.
		unitOutcomes, err := groupResultsByUnitTx(ctx, tx, lease.ID, results)
		if err != nil {
			return err
		}

		for _, uo := range unitOutcomes {
			change, applied, err := finalizeUnitStateTx(ctx, tx, lease.ID, uo, now)
			if err != nil {
				return err
			}
			if applied {
				stateChanges = append(stateChanges, change)
			} else {
				supersededUnitIDs = append(supersededUnitIDs, uo.UnitID)
				kind, err := ownerLeaseKindTx(ctx, tx, uo.CurrentLeaseID)
				if err != nil {
					return err
				}
				supersededUnits = append(supersededUnits, supersededUnit{UnitID: uo.UnitID, State: uo.CurrentState, OwnerLeaseKind: kind})
			}
		}

		if len(stateChanges) > 0 {
			if err := recountRunCountersTx(ctx, tx, run.ID, false); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE orchestration_runs
				   SET last_activity_at = now()
				 WHERE id = $1
			`, run.ID); err != nil {
				return fmt.Errorf("update run activity: %w", err)
			}
		}

		// Release the lease (preserve prior release_reason if already expired/timed out).
		if _, err := tx.Exec(ctx, `
			UPDATE leases
			   SET released_at = COALESCE(released_at, $2),
			       release_reason = COALESCE(release_reason, $3)
			 WHERE id = $1
		`, lease.ID, now, LeaseReleaseCompleted); err != nil {
			return fmt.Errorf("release lease: %w", err)
		}

		// Re-read run counters and decide on completion transition.
		counts, status, err := readRunCountsAndStatusTx(ctx, tx, run.ID)
		if err != nil {
			return err
		}
		updatedCounts = counts

		if status == RunStatusInProgress && counts.Pending == 0 && counts.Leased == 0 && counts.RetestEligible == 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE orchestration_runs
				   SET status = 'completed',
				       terminal_at = $2,
				       updated_at = clock_timestamp()
				 WHERE id = $1 AND status = 'in_progress'
			`, run.ID, now)
			if err != nil {
				return fmt.Errorf("transition run completed: %w", err)
			}
			runNowCompleted = tag.RowsAffected() > 0
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	if idempotent {
		logEvent(ctx, s.Logger, "orchestration.complete.idempotent", "orchestration complete idempotent replay", run,
			slog.String("gh_job_id", worker.GHJobID),
			slog.String("lease_id", lease.ID.String()),
		)
		logMetric(ctx, s.Logger, "orchestration_completions_total", "late_idempotent", 1)
		return &CompleteOutcome{
			LeaseID:           lease.ID,
			Idempotent:        true,
			LateReport:        false,
			SupersededUnitIDs: []uuid.UUID{},
			RunCounts:         updatedCounts,
		}, nil
	}

	for _, change := range stateChanges {
		logEvent(ctx, s.Logger, "orchestration.complete.applied", "orchestration complete applied", run,
			slog.String("gh_job_id", worker.GHJobID),
			slog.String("lease_id", lease.ID.String()),
			slog.String("unit_id", change.UnitID.String()),
			slog.String("from_state", change.FromState),
			slog.String("to_state", change.ToState),
			slog.Bool("late_report", lateReport),
		)
		logMetric(ctx, s.Logger, "orchestration_completions_total", attemptOutcomeFromUnitState(change.ToState), 1)
	}
	logSupersededUnits(ctx, s.Logger, run, worker.GHJobID, lease.ID, lateReport, supersededUnits)
	if runNowCompleted {
		durationMs := time.Since(run.StartedAt).Milliseconds()
		logEvent(ctx, s.Logger, "orchestration.run.completed", "orchestration run completed", run,
			slog.String("from_state", RunStatusInProgress),
			slog.String("to_state", RunStatusCompleted),
			slog.Int64("duration_ms", durationMs),
			slog.Int("unit_count", updatedCounts.Total),
		)
	}

	return &CompleteOutcome{
		LeaseID:           lease.ID,
		LateReport:        lateReport,
		Idempotent:        false,
		UnitStatesChanged: stateChanges,
		SupersededUnitIDs: supersededUnitIDs,
		RunNowCompleted:   runNowCompleted,
		RunCounts:         updatedCounts,
	}, nil
}

func readRunCountsAndStatusTx(ctx context.Context, tx pgx.Tx, runID uuid.UUID) (RunCounts, string, error) {
	var (
		c      RunCounts
		status string
	)
	err := tx.QueryRow(ctx, `
		SELECT pending_count, leased_count, retest_eligible_count,
		       completed_pass_count, completed_fail_count, completed_skipped_count,
		       abandoned_count, total_units, status
		  FROM orchestration_runs
		 WHERE id = $1
	`, runID).Scan(&c.Pending, &c.Leased, &c.RetestEligible,
		&c.CompletedPass, &c.CompletedFail, &c.CompletedSkipped,
		&c.Abandoned, &c.Total, &status)
	if err != nil {
		return RunCounts{}, "", fmt.Errorf("re-read run counters: %w", err)
	}
	return c, status, nil
}

// attemptOutcomeFromUnitState maps a terminal dispatch_units state onto the
// outcome label used by orchestration_completions_total. The metric label
// space follows the project's attempt-status enum where possible (passed,
// failed, skipped) and falls back to the unit-state name otherwise.
func attemptOutcomeFromUnitState(state string) string {
	switch state {
	case UnitStateCompletedPass:
		return "passed"
	case UnitStateCompletedFail:
		return "failed"
	case UnitStateCompletedSkipped:
		return "skipped"
	}
	return state
}

// specsForLeaseTx returns every (dispatch_unit_id, spec_path) pair attached to
// the lease inside the active transaction.
func specsForLeaseTx(ctx context.Context, tx pgx.Tx, leaseID uuid.UUID) (map[string]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT spec_path, dispatch_unit_id
		  FROM attempts
		 WHERE lease_id = $1
	`, leaseID)
	if err != nil {
		return nil, fmt.Errorf("load lease specs: %w", err)
	}
	defer rows.Close()
	out := map[string]uuid.UUID{}
	for rows.Next() {
		var sp string
		var unit uuid.UUID
		if err := rows.Scan(&sp, &unit); err != nil {
			return nil, err
		}
		out[sp] = unit
	}
	return out, rows.Err()
}

// validateResultsCoverLease enforces all-or-nothing completion: the worker's
// payload must cover every spec in the lease. Extra entries (specs not in the
// lease) and missing entries both produce ErrPartialReport.
func validateResultsCoverLease(results []SpecResult, leaseSpecs map[string]uuid.UUID) error {
	if len(results) != len(leaseSpecs) {
		return fmt.Errorf("%w: lease covers %d specs, got %d",
			ErrPartialReport, len(leaseSpecs), len(results))
	}
	seen := map[string]bool{}
	for _, r := range results {
		if r.SpecPath == "" {
			return fmt.Errorf("%w: empty spec_path in results", ErrPartialReport)
		}
		if _, ok := leaseSpecs[r.SpecPath]; !ok {
			return fmt.Errorf("%w: spec_path %q not in lease", ErrPartialReport, r.SpecPath)
		}
		if seen[r.SpecPath] {
			return fmt.Errorf("%w: duplicate spec_path %q in results", ErrPartialReport, r.SpecPath)
		}
		seen[r.SpecPath] = true
		if !validAttemptStatus(r.Status) {
			return fmt.Errorf("%w: invalid status %q for %q", ErrPartialReport, r.Status, r.SpecPath)
		}
	}
	for sp := range leaseSpecs {
		if !seen[sp] {
			return fmt.Errorf("%w: spec_path %q missing from results", ErrPartialReport, sp)
		}
	}
	return nil
}

func validAttemptStatus(s string) bool {
	switch s {
	case AttemptStatusPassed, AttemptStatusFailed, AttemptStatusSkipped,
		AttemptStatusFlaky, AttemptStatusTimedOut, AttemptStatusInterrupted:
		return true
	}
	return false
}

// updateAttemptsForCompletionTx writes the per-spec status, duration, error,
// test-cases JSON, reported_at, and late_report flag for every attempts row
// keyed by (lease_id, spec_path).
func updateAttemptsForCompletionTx(
	ctx context.Context,
	tx pgx.Tx,
	leaseID uuid.UUID,
	results []SpecResult,
	lateReport bool,
	now time.Time,
) error {
	batch := &pgx.Batch{}
	for _, r := range results {
		var testCases interface{}
		if len(r.TestCases) > 0 {
			testCases = []byte(r.TestCases)
		}
		batch.Queue(`
			UPDATE attempts
			   SET status = $3,
			       actual_duration_ms = $4,
			       error_message = $5,
			       error_stack = $6,
			       test_cases = $7,
			       reported_at = $8,
			       late_report = $9
			 WHERE lease_id = $1 AND spec_path = $2 AND reported_at IS NULL
		`, leaseID, r.SpecPath, r.Status, r.ActualDurationMs, r.ErrorMessage, r.ErrorStack, testCases, now, lateReport)
	}
	br := tx.SendBatch(ctx, batch)
	defer func() { _ = br.Close() }()
	for i := 0; i < len(results); i++ {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("update attempt row %d: %w", i, err)
		}
	}
	return nil
}

// unitOutcome groups every spec result reported on the lease that maps to one
// dispatch_unit, plus the unit's current state and owning lease read inside the same tx.
type unitOutcome struct {
	UnitID         uuid.UUID
	CurrentState   string
	CurrentLeaseID *uuid.UUID
	FailCount      int
	SpecStatuses   []string
}

// groupResultsByUnitTx joins the worker's payload to the lease's
// dispatch_units, locking each unit FOR UPDATE OF du in dispatch_seq order.
func groupResultsByUnitTx(
	ctx context.Context,
	tx pgx.Tx,
	leaseID uuid.UUID,
	results []SpecResult,
) ([]unitOutcome, error) {
	rows, err := tx.Query(ctx, `
		SELECT a.dispatch_unit_id, a.spec_path, du.state, du.current_lease_id, du.fail_count
		  FROM attempts a
		  JOIN dispatch_units du ON du.id = a.dispatch_unit_id
		 WHERE a.lease_id = $1
		 ORDER BY du.dispatch_seq
		 FOR UPDATE OF du
	`, leaseID)
	if err != nil {
		return nil, fmt.Errorf("group results by unit: %w", err)
	}
	defer rows.Close()

	statusByPath := map[string]string{}
	for _, r := range results {
		statusByPath[r.SpecPath] = r.Status
	}

	byUnit := map[uuid.UUID]*unitOutcome{}
	order := []uuid.UUID{}
	for rows.Next() {
		var (
			unitID         uuid.UUID
			specPath       string
			state          string
			currentLeaseID *uuid.UUID
			failCount      int
		)
		if err := rows.Scan(&unitID, &specPath, &state, &currentLeaseID, &failCount); err != nil {
			return nil, err
		}
		uo, ok := byUnit[unitID]
		if !ok {
			uo = &unitOutcome{
				UnitID:         unitID,
				CurrentState:   state,
				CurrentLeaseID: currentLeaseID,
				FailCount:      failCount,
			}
			byUnit[unitID] = uo
			order = append(order, unitID)
		}
		uo.SpecStatuses = append(uo.SpecStatuses, statusByPath[specPath])
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]unitOutcome, 0, len(order))
	for _, id := range order {
		out = append(out, *byUnit[id])
	}
	return out, nil
}

// ownerLeaseKindTx returns the kind of the lease that now owns a unit, or ""
// when the unit has no lease or the lease row is gone.
func ownerLeaseKindTx(ctx context.Context, tx pgx.Tx, leaseID *uuid.UUID) (string, error) {
	if leaseID == nil {
		return "", nil
	}
	var kind string
	err := tx.QueryRow(ctx, `SELECT kind FROM leases WHERE id = $1`, *leaseID).Scan(&kind)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("read owner lease kind: %w", err)
	}
	return kind, nil
}

type supersededUnit struct {
	UnitID         uuid.UUID
	State          string
	OwnerLeaseKind string
}

func logSupersededUnits(ctx context.Context, logger *slog.Logger, run *Run, ghJobID string, leaseID uuid.UUID, lateReport bool, units []supersededUnit) {
	for _, su := range units {
		logEvent(ctx, logger, "orchestration.complete.superseded", "orchestration complete superseded", run,
			slog.String("gh_job_id", ghJobID),
			slog.String("lease_id", leaseID.String()),
			slog.String("unit_id", su.UnitID.String()),
			slog.Bool("late_report", lateReport),
			slog.String("unit_state", su.State),
			slog.String("owner_lease_kind", su.OwnerLeaseKind),
		)
		logMetric(ctx, logger, "orchestration_completions_total", "superseded", 1)
	}
}

// canFinalizeUnit reports whether the reporting lease still owns the unit.
func canFinalizeUnit(currentState string, currentLeaseID *uuid.UUID, leaseID uuid.UUID) bool {
	return currentState == UnitStateLeased && currentLeaseID != nil && *currentLeaseID == leaseID
}

// finalizeUnitStateTx applies a unit's outcome only when the reporting lease
// still owns the unit (state == 'leased' and current_lease_id == leaseID).
//
// Returns (change, applied, err): applied=false when the unit was superseded
// (reclaimed, re-leased, or already terminal); attempt rows are still saved
// by the caller, while the unit's state and ownership remain intact.
func finalizeUnitStateTx(
	ctx context.Context,
	tx pgx.Tx,
	leaseID uuid.UUID,
	uo unitOutcome,
	now time.Time,
) (UnitStateChange, bool, error) {
	if !canFinalizeUnit(uo.CurrentState, uo.CurrentLeaseID, leaseID) {
		return UnitStateChange{}, false, nil
	}

	target := mapStatusesToUnitState(uo.SpecStatuses)
	failIncrement := 0
	if target == UnitStateCompletedFail {
		failIncrement = 1
	}

	// Update the unit row only while still leased to this lease.
	tag, err := tx.Exec(ctx, `
		UPDATE dispatch_units
		   SET state = $2,
		       outcome_set_at = $3,
		       current_lease_id = NULL,
		       fail_count = fail_count + $4,
		       updated_at = now()
		 WHERE id = $1
		   AND state = 'leased'
		   AND current_lease_id = $5
	`, uo.UnitID, target, now, failIncrement, leaseID)
	if err != nil {
		return UnitStateChange{}, false, fmt.Errorf("transition unit %s -> %s: %w", uo.UnitID, target, err)
	}
	if tag.RowsAffected() == 0 {
		return UnitStateChange{}, false, nil
	}

	return UnitStateChange{
		UnitID:    uo.UnitID,
		FromState: UnitStateLeased,
		ToState:   target,
		Outcome:   target,
		At:        now,
	}, true, nil
}

// isLateReportOrReleased returns true when the report arrived after the lease
// deadline or after the lease was already released by the reaper.
func isLateReportOrReleased(receivedAt, deadline time.Time, releasedAt *time.Time) bool {
	return isLateReport(receivedAt, deadline) || (releasedAt != nil && receivedAt.After(*releasedAt))
}

// isLateReport returns true when the report time is strictly after the
// lease deadline. Extracted as a pure helper so the late-report rule can be
// unit-tested without a database. Reporting AT the deadline is treated as
// on-time (consistent with time.Time.After's strict-greater-than semantics).
func isLateReport(now, deadline time.Time) bool {
	return now.After(deadline)
}

// mapStatusesToUnitState collapses a unit's per-spec statuses into the
// narrower per-unit state enum:
//
//	empty or any failing status -> completed_fail
//	else any passing status     -> completed_pass
//	else (all skipped/pending)  -> completed_skipped
func mapStatusesToUnitState(statuses []string) string {
	if len(statuses) == 0 {
		return UnitStateCompletedFail
	}
	hasPass := false
	for _, s := range statuses {
		switch teststatus.ClassifyAttempt(s) {
		case teststatus.ClassFail:
			return UnitStateCompletedFail
		case teststatus.ClassPass:
			hasPass = true
		case teststatus.ClassSkip:
		}
	}
	if hasPass {
		return UnitStateCompletedPass
	}
	return UnitStateCompletedSkipped
}
