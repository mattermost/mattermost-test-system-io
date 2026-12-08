package orchestration

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrWorkerRecordedNoWork indicates the calling worker already finalized its
// participation via /orchestration/no-work and must not lease or retry further.
var ErrWorkerRecordedNoWork = errors.New("orchestration: worker already recorded no-work")

// AtomicCheckout performs the work-queue dispatch: SELECT ... FOR UPDATE
// SKIP LOCKED on dispatch_units WHERE state='pending', INSERT one leases row
// for the calling worker, INSERT one attempts row per spec in each picked
// unit, and UPDATE the picked units to state='leased' with current_lease_id
// set. Bounded by batchSize.
//
// Most calls land on an empty queue — workers poll on a fixed interval for a
// run's entire lifetime, long after all units are dispatched. The
// materialized pending count (already loaded on run, adjusted for whatever
// this call's own lazy expiration just reclaimed) short-circuits that case
// before touching leases at all, rather than inserting a lease row just to
// delete it again moments later.
//
// Returns ErrRunNotInProgress when the run has reached a terminal state and
// ErrWorkerHasActiveLease when the partial unique index on
// leases(run_id, gh_job_id) WHERE released_at IS NULL rejects the insert.
// When the run is in progress but no pending units remain, returns the
// zero-value (lease=nil, units=nil, isRetest=false, err=nil) — the caller
// maps this to a 200 with an empty assignment (handlers may also fall through
// to AtomicRetestCheckout when retest-on-fail is enabled for the run).
func (s *Store) AtomicCheckout(
	ctx context.Context,
	identity CompositeIdentity,
	worker WorkerIdentity,
	batchSize int,
) (*Lease, []*DispatchUnit, bool, error) {
	if batchSize <= 0 {
		batchSize = 1
	}

	run, err := s.FindRunByIdentity(ctx, identity)
	if err != nil {
		return nil, nil, false, err
	}
	if run.Status != RunStatusInProgress {
		return nil, nil, false, ErrRunNotInProgress
	}

	// Lazy expiration: clean up any overdue leases on this run before picking
	// new units. Failures here are non-fatal; the periodic reaper is the
	// authoritative backstop.
	reclaimed, expireErr := s.expireOverdueLeasesForRun(ctx, run.ID)
	if expireErr != nil {
		// Best-effort. Log via slog default; do not bubble.
		slog.Default().DebugContext(ctx, "lazy lease expiration failed",
			slog.String("run_id", run.ID.String()),
			slog.String("err", expireErr.Error()))
	}

	// Fast path: most checkout calls land on an empty queue (workers poll on
	// a fixed interval for a run's whole lifetime). run.Counts.Pending was
	// read before the lazy expiration above, so add back whatever that just
	// reclaimed — otherwise a unit reclaimed this call would be invisible to
	// this check. Skips the insert-then-maybe-delete leases churn below
	// entirely; no extra query needed for the pending count itself.
	//
	// Still must preserve the WORKER_HAS_ACTIVE_LEASE contract: previously
	// that conflict was detected unconditionally via insertLeaseTx's unique
	// constraint, regardless of whether any units were pending. A worker
	// that leases the last unit(s) and then calls checkout again without
	// completing must still get that error here, not a silent queue_empty.
	// Checked up front for every path: an INSERT that trips
	// leases_active_worker_uq costs a failed transaction (and a server log
	// entry) per poll.
	hasActive, err := s.workerHasActiveLease(ctx, run.ID, worker.GHJobID)
	if err != nil {
		return nil, nil, false, err
	}
	if hasActive {
		return nil, nil, false, ErrWorkerHasActiveLease
	}
	if run.Counts.Pending+reclaimed == 0 {
		recordedNoWork, err := s.workerRecordedNoWork(ctx, run.ID, worker.GHJobID)
		if err != nil {
			return nil, nil, false, err
		}
		if recordedNoWork {
			return nil, nil, false, ErrWorkerRecordedNoWork
		}
		logEvent(ctx, s.Logger, "orchestration.checkout.empty", "orchestration checkout empty", run,
			slog.String("gh_job_id", worker.GHJobID),
			slog.String("gh_job_name", worker.GHJobName),
			slog.Bool("is_retest", false),
		)
		logMetric(ctx, s.Logger, "orchestration_checkouts_total", "empty", 1)
		return nil, nil, false, nil
	}

	var (
		lease *Lease
		units []*DispatchUnit
	)

	txErr := s.inTx(ctx, func(tx pgx.Tx) error {
		l, err := insertLeaseTx(ctx, tx, run, worker, LeaseKindFresh)
		if err != nil {
			return err
		}

		dispatched, err := dispatchPendingUnitsTx(ctx, tx, run.ID, l.ID, worker.GHJobName, batchSize)
		if err != nil {
			return err
		}
		if len(dispatched) == 0 {
			// The pending-count gate above only prevents the common case; a
			// concurrent worker can still win the race between that check and
			// this SKIP LOCKED pick. Discard the empty lease row so the
			// partial unique index does not retain a phantom active lease.
			if _, delErr := tx.Exec(ctx, `DELETE FROM leases WHERE id = $1`, l.ID); delErr != nil {
				return fmt.Errorf("delete empty lease: %w", delErr)
			}
			lease = nil
			units = nil
			return nil
		}

		// Update the lease's unit_ids array and kind now that we know what got picked.
		unitIDs := make([]uuid.UUID, 0, len(dispatched))
		for _, u := range dispatched {
			unitIDs = append(unitIDs, u.ID)
		}
		leaseKind := leaseKindForBatch(dispatched)
		if _, err := tx.Exec(ctx, `UPDATE leases SET unit_ids = $1, kind = $2 WHERE id = $3`, unitIDs, leaseKind, l.ID); err != nil {
			return fmt.Errorf("update lease unit_ids: %w", err)
		}
		l.UnitIDs = unitIDs
		l.Kind = leaseKind

		// Insert one attempts row per spec_path in each dispatched unit.
		if err := insertInitialAttemptsTx(ctx, tx, run.ID, l.ID, dispatched, false); err != nil {
			return err
		}

		// Recompute run counters from dispatch_units under FOR UPDATE on the
		// run row and bump last_activity_at so the reaper's idle window starts from now.
		if err := recountInProgressRunActivityTx(ctx, tx, run.ID); err != nil {
			return err
		}

		lease = l
		units = dispatched
		return nil
	})
	if txErr != nil {
		if errors.Is(txErr, ErrWorkerRecordedNoWork) {
			return nil, nil, false, ErrWorkerRecordedNoWork
		}
		// Map the partial-unique-index conflict to a clear sentinel.
		var pgErr *pgconn.PgError
		if errors.As(txErr, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "leases_active_worker_uq" {
			return nil, nil, false, ErrWorkerHasActiveLease
		}
		return nil, nil, false, txErr
	}
	if lease == nil {
		logEvent(ctx, s.Logger, "orchestration.checkout.empty", "orchestration checkout empty", run,
			slog.String("gh_job_id", worker.GHJobID),
			slog.String("gh_job_name", worker.GHJobName),
			slog.Bool("is_retest", false),
		)
		logMetric(ctx, s.Logger, "orchestration_checkouts_total", "empty", 1)
		return nil, nil, false, nil
	}
	logEvent(ctx, s.Logger, "orchestration.checkout.dispatched", "orchestration checkout dispatched", run,
		slog.String("gh_job_id", worker.GHJobID),
		slog.String("gh_job_name", worker.GHJobName),
		slog.String("lease_id", lease.ID.String()),
		slog.Int("unit_count", len(units)),
		slog.Bool("is_retest", false),
	)
	logMetric(ctx, s.Logger, "orchestration_checkouts_total", "dispatched", 1)
	return lease, units, false, nil
}

// AtomicRetestCheckout is the retest variant of AtomicCheckout — re-leases a
// previously-failed unit (within retest_budget). Lazy and gated on first-pass
// dispatch completion: the run must have zero pending units (no fresh work
// remaining to hand out) before any retest is dispatched. Workers still
// running their last fresh-pass spec are NOT a barrier — as soon as a fresh
// finisher reports, surviving workers all become eligible to pull from the
// retest pool, so the retests parallelize. The dispatch SQL prefers handing
// a unit to a worker that didn't last fail it (worker-fairness via ORDER
// BY), and falls back to self-retest naturally when no other candidate is
// left — single-worker runs and "last surviving worker" both progress. The
// retest budget is per-unit (fail_count <= retest_budget).
//
// Returns the zero value (lease=nil, units=nil, isRetest=false, err=nil)
// when there is no retest-eligible work — either because retest is
// disabled, first-pass dispatch is not yet complete, or no eligible units
// remain for this caller. The caller maps this to a queue_empty: true
// response and uses the run's current counts to decide whether to set
// retry_after_ms (more might still come from in-flight workers) or let
// the worker exit.
//
// Returns ErrRunNotInProgress when the run has reached a terminal state
// and ErrWorkerHasActiveLease when the partial unique index on
// leases(run_id, gh_job_id) WHERE released_at IS NULL rejects the insert.
func (s *Store) AtomicRetestCheckout(
	ctx context.Context,
	identity CompositeIdentity,
	worker WorkerIdentity,
	batchSize int,
) (*Lease, []*DispatchUnit, bool, error) {
	if batchSize <= 0 {
		batchSize = 1
	}

	run, err := s.FindRunByIdentity(ctx, identity)
	if err != nil {
		return nil, nil, false, err
	}
	if run.Status != RunStatusInProgress {
		return nil, nil, false, ErrRunNotInProgress
	}
	// Retest gating: must be enabled, fresh-pool exhausted (pending == 0),
	// and retest pool non-empty. Other workers may still be leased on their
	// last fresh-pass spec — that's intentional: as soon as the fresh queue
	// is dry, every surviving worker can pull from the retest pool, so the
	// retests run in parallel rather than serialized on the slowest finisher.
	if !run.RetestOnFail || run.Counts.Pending != 0 || run.Counts.RetestEligible <= 0 {
		recordedNoWork, err := s.workerRecordedNoWork(ctx, run.ID, worker.GHJobID)
		if err != nil {
			return nil, nil, false, err
		}
		if recordedNoWork {
			return nil, nil, false, ErrWorkerRecordedNoWork
		}
		return nil, nil, false, nil
	}

	var (
		lease *Lease
		units []*DispatchUnit
	)

	txErr := s.inTx(ctx, func(tx pgx.Tx) error {
		l, err := insertLeaseTx(ctx, tx, run, worker, LeaseKindRetest)
		if err != nil {
			return err
		}

		dispatched, err := dispatchRetestUnitsTx(ctx, tx, run.ID, l.ID, worker.GHJobName, batchSize)
		if err != nil {
			return err
		}
		if len(dispatched) == 0 {
			// No eligible retest unit remains. Discard the empty lease row so
			// the partial unique index doesn't retain a phantom.
			if _, delErr := tx.Exec(ctx, `DELETE FROM leases WHERE id = $1`, l.ID); delErr != nil {
				return fmt.Errorf("delete empty retest lease: %w", delErr)
			}
			lease = nil
			units = nil
			return nil
		}

		// Update the lease's unit_ids array.
		unitIDs := make([]uuid.UUID, 0, len(dispatched))
		for _, u := range dispatched {
			unitIDs = append(unitIDs, u.ID)
		}
		if _, err := tx.Exec(ctx, `UPDATE leases SET unit_ids = $1 WHERE id = $2`, unitIDs, l.ID); err != nil {
			return fmt.Errorf("update retest lease unit_ids: %w", err)
		}
		l.UnitIDs = unitIDs

		// Insert one attempts row per spec_path in each dispatched unit.
		if err := insertInitialAttemptsTx(ctx, tx, run.ID, l.ID, dispatched, true); err != nil {
			return err
		}

		// Recompute run counters from dispatch_units under FOR UPDATE on the
		// run row and bump last_activity_at.
		if err := recountInProgressRunActivityTx(ctx, tx, run.ID); err != nil {
			return err
		}

		lease = l
		units = dispatched
		return nil
	})
	if txErr != nil {
		if errors.Is(txErr, ErrWorkerRecordedNoWork) {
			return nil, nil, false, ErrWorkerRecordedNoWork
		}
		var pgErr *pgconn.PgError
		if errors.As(txErr, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "leases_active_worker_uq" {
			return nil, nil, false, ErrWorkerHasActiveLease
		}
		return nil, nil, false, txErr
	}
	if lease == nil {
		return nil, nil, false, nil
	}
	logEvent(ctx, s.Logger, "orchestration.retest.dispatched", "orchestration retest dispatched", run,
		slog.String("gh_job_id", worker.GHJobID),
		slog.String("gh_job_name", worker.GHJobName),
		slog.String("lease_id", lease.ID.String()),
		slog.Int("unit_count", len(units)),
		slog.Bool("is_retest", true),
	)
	logMetric(ctx, s.Logger, "orchestration_retests_total", "", 1)
	logMetric(ctx, s.Logger, "orchestration_checkouts_total", "retest", 1)
	return lease, units, true, nil
}

// dispatchRetestUnitsTx is the retest-dispatch CTE: pick `completed_fail`
// units whose fail_count is still within the run's retest_budget, prefer
// units NOT last leased by the calling worker, then FIFO by dispatch_seq,
// lock with FOR UPDATE SKIP LOCKED, and flip them back to `leased` under
// the supplied leaseID.
//
// Worker-fairness ORDER BY: rows where last_lease_gh_job_name = caller
// sort AFTER rows where it differs (or is NULL), so as long as another
// worker's failure is retest-eligible, this caller gets that one first.
// When the caller is the only candidate left (single-worker run, or last
// surviving worker after others exited), self-retest happens automatically
// with no separate fallback path.
//
// Gate: r.pending_count = 0. r.leased_count is intentionally NOT in the
// gate — once the fresh pool is dry, every surviving worker may pull from
// the retest pool in parallel, instead of waiting for the slowest fresh
// finisher to drop its lease.
func dispatchRetestUnitsTx(
	ctx context.Context,
	tx pgx.Tx,
	runID, leaseID uuid.UUID,
	workerJobName string,
	batchSize int,
) ([]*DispatchUnit, error) {
	rows, err := tx.Query(ctx, `
		WITH retestable AS (
		    SELECT du.id
		      FROM dispatch_units du
		      JOIN orchestration_runs r ON r.id = du.run_id
		     WHERE du.run_id = $1
		       AND r.status = 'in_progress'
		       AND r.retest_on_fail = TRUE
		       AND du.state = 'completed_fail'
		       AND du.fail_count <= r.retest_budget
		       AND r.pending_count = 0
		     ORDER BY (du.last_lease_gh_job_name IS NOT DISTINCT FROM $4),
		              du.dispatch_seq
		     LIMIT $2
		     FOR UPDATE OF du SKIP LOCKED
		)
		UPDATE dispatch_units du
		   SET state = 'leased',
		       current_lease_id = $3,
		       lease_count = lease_count + 1,
		       last_lease_gh_job_name = $4,
		       outcome_set_at = NULL,
		       updated_at = now()
		  FROM retestable rt
		 WHERE du.id = rt.id
		RETURNING du.id, du.run_id, du.dispatch_seq, du.spec_path,
		          du.lease_count, du.fail_count
	`, runID, batchSize, leaseID, workerJobName)
	if err != nil {
		return nil, fmt.Errorf("dispatch retest units: %w", err)
	}
	defer rows.Close()

	var out []*DispatchUnit
	for rows.Next() {
		u := &DispatchUnit{State: UnitStateLeased, CurrentLeaseID: &leaseID}
		if err := rows.Scan(&u.ID, &u.RunID, &u.DispatchSeq, &u.SpecPath,
			&u.LeaseCount, &u.FailCount); err != nil {
			return nil, fmt.Errorf("scan retest unit: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ActiveLeaseForWorker returns the worker's unreleased, not yet overdue lease
// on the run with the units it still holds, or (nil, nil, false, nil) when it
// has none. An overdue lease is about to be reclaimed, so it is never resumed. Lets
// checkout hand a worker back a lease whose response it never received.
// isRetest is derived from the lease kind.
func (s *Store) ActiveLeaseForWorker(ctx context.Context, runID uuid.UUID, ghJobID string) (*Lease, []*DispatchUnit, bool, error) {
	lease, err := scanLeaseRow(s.Pool.QueryRow(ctx, `
		SELECT id, run_id, gh_job_name, gh_job_id, unit_ids,
		       kind, issued_at, deadline, released_at, release_reason,
		       auth_oidc_subject, auth_api_key_id
		  FROM leases
		 WHERE run_id = $1 AND gh_job_id = $2 AND released_at IS NULL
		   AND deadline > now()
	`, runID, ghJobID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("load active lease: %w", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, run_id, dispatch_seq, spec_path, lease_count, fail_count
		  FROM dispatch_units
		 WHERE current_lease_id = $1
		 ORDER BY dispatch_seq
	`, lease.ID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("load active lease units: %w", err)
	}
	defer rows.Close()
	var units []*DispatchUnit
	isRetest := lease.Kind == LeaseKindRetest
	for rows.Next() {
		u := &DispatchUnit{State: UnitStateLeased, CurrentLeaseID: &lease.ID}
		if err := rows.Scan(&u.ID, &u.RunID, &u.DispatchSeq, &u.SpecPath, &u.LeaseCount, &u.FailCount); err != nil {
			return nil, nil, false, fmt.Errorf("scan active lease unit: %w", err)
		}
		units = append(units, u)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	return lease, units, isRetest, nil
}

// TouchRunActivity resets the run's idle timer, as any successful checkout
// does. Returns false when the run is no longer in progress.
func (s *Store) TouchRunActivity(ctx context.Context, runID uuid.UUID) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE orchestration_runs
		   SET last_activity_at = now(), updated_at = now()
		 WHERE id = $1 AND status = 'in_progress'
	`, runID)
	if err != nil {
		return false, fmt.Errorf("touch run activity: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// workerHasActiveLease reports whether the given worker already holds an
// unreleased lease on this run, via the same leases_active_worker_uq index
// insertLeaseTx's conflict check relies on. Used by AtomicCheckout's empty
// fast path, which bypasses that INSERT and so needs its own check to
// preserve the WORKER_HAS_ACTIVE_LEASE contract.
func (s *Store) workerHasActiveLease(ctx context.Context, runID uuid.UUID, ghJobID string) (bool, error) {
	var exists bool
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM leases
			 WHERE run_id = $1 AND gh_job_id = $2 AND released_at IS NULL
		)
	`, runID, ghJobID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active lease: %w", err)
	}
	return exists, nil
}

func (s *Store) workerRecordedNoWork(ctx context.Context, runID uuid.UUID, ghJobID string) (bool, error) {
	var exists bool
	err := s.Pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM orchestration_no_work_workers WHERE run_id = $1 AND gh_job_id = $2)`,
		runID, ghJobID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check worker no-work: %w", err)
	}
	return exists, nil
}

// WorkerCounts is a run-scoped worker-presence snapshot, distinct from the
// unit-level RunCounts. Active is workers currently holding an unreleased
// lease. SeenTotal is every worker that has ever held one, active or
// released — a worker that crashed before its first checkout never appears
// in either.
type WorkerCounts struct {
	Active    int
	SeenTotal int
}

// CountWorkers computes WorkerCounts with a single aggregate query over
// leases_run_idx.
func (s *Store) CountWorkers(ctx context.Context, runID uuid.UUID) (WorkerCounts, error) {
	var c WorkerCounts
	err := s.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE released_at IS NULL),
		       COUNT(DISTINCT gh_job_id)
		  FROM leases
		 WHERE run_id = $1
	`, runID).Scan(&c.Active, &c.SeenTotal)
	if err != nil {
		return WorkerCounts{}, fmt.Errorf("count workers: %w", err)
	}
	return c, nil
}

// insertLeaseTx inserts a leases row for the given run + worker with deadline
// = clock_timestamp() + run.lease_timeout_ms (sampled after the worker lock). unit_ids is initialized to the empty array
// here and overwritten once the dispatch CTE has chosen units.
//
// IMPORTANT: the leases_active_worker_uq partial UNIQUE constraint is
// evaluated on this INSERT — a conflict here is what surfaces as
// ErrWorkerHasActiveLease.
func insertLeaseTx(ctx context.Context, tx pgx.Tx, run *Run, worker WorkerIdentity, kind string) (*Lease, error) {
	// Use an empty-but-valid array placeholder; the table CHECK is
	// cardinality(unit_ids) >= 1 so we cannot actually leave it empty. We
	// insert with a single zero UUID then immediately overwrite via UPDATE
	// later. To avoid that, defer unit_ids to the same INSERT by issuing a
	// temporary self-referential value: just use a non-empty array with a
	// fresh UUID we are about to attach. Since we have no unit IDs yet, we
	// pre-generate a placeholder lease id of the lease itself (idempotent
	// from cardinality's perspective; the column is rewritten with the
	// real unit ids before commit).
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('orch_worker:' || $1 || ':' || $2, 0))`,
		run.ID.String(), worker.GHJobID,
	); err != nil {
		return nil, fmt.Errorf("lock worker state: %w", err)
	}
	var recordedNoWork bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM orchestration_no_work_workers WHERE run_id = $1 AND gh_job_id = $2)`,
		run.ID, worker.GHJobID,
	).Scan(&recordedNoWork); err != nil {
		return nil, fmt.Errorf("check worker no-work: %w", err)
	}
	if recordedNoWork {
		return nil, ErrWorkerRecordedNoWork
	}

	leaseID := uuid.Must(uuid.NewV7())
	placeholder := []uuid.UUID{leaseID}

	var (
		issuedAt time.Time
		deadline time.Time
	)
	// Sample PostgreSQL's wall clock after acquiring the worker advisory lock so
	// lock contention does not shrink the lease window and expiry stays on DB time.
	err := tx.QueryRow(ctx, `
		WITH ts AS (SELECT clock_timestamp() AS t)
		INSERT INTO leases (id, run_id, gh_job_name, gh_job_id, unit_ids, kind, issued_at, deadline)
		SELECT $1, $2, $3, $4, $5, $6, ts.t,
		       ts.t + make_interval(secs => $7::double precision / 1000.0)
		  FROM ts
		RETURNING issued_at, deadline
	`, leaseID, run.ID, worker.GHJobName, worker.GHJobID, placeholder, kind, run.LeaseTimeoutMs).
		Scan(&issuedAt, &deadline)
	if err != nil {
		return nil, fmt.Errorf("insert lease: %w", err)
	}
	return &Lease{
		ID:       leaseID,
		RunID:    run.ID,
		Worker:   worker,
		UnitIDs:  nil,
		Kind:     kind,
		IssuedAt: issuedAt,
		Deadline: deadline,
	}, nil
}

// dispatchPendingUnitsTx runs the FIFO CTE that picks up to batchSize pending
// dispatch_units in dispatch_seq order, marks them leased under leaseID, and
// returns the picked units. SKIP LOCKED keeps concurrent checkouts disjoint.
// Stamps last_lease_gh_job_name so the retest dispatch can prefer not to
// hand a unit back to the worker that just failed it.
func dispatchPendingUnitsTx(
	ctx context.Context,
	tx pgx.Tx,
	runID, leaseID uuid.UUID,
	workerJobName string,
	batchSize int,
) ([]*DispatchUnit, error) {
	rows, err := tx.Query(ctx, `
		WITH picked AS (
		    SELECT id FROM dispatch_units
		     WHERE run_id = $1 AND state = 'pending'
		     ORDER BY dispatch_seq
		     LIMIT $2
		     FOR UPDATE SKIP LOCKED
		)
		UPDATE dispatch_units du
		   SET state = 'leased',
		       current_lease_id = $3,
		       lease_count = lease_count + 1,
		       last_lease_gh_job_name = $4,
		       updated_at = now()
		  FROM picked p
		 WHERE du.id = p.id
		RETURNING du.id, du.run_id, du.dispatch_seq, du.spec_path,
		          du.lease_count, du.fail_count
	`, runID, batchSize, leaseID, workerJobName)
	if err != nil {
		return nil, fmt.Errorf("dispatch pending units: %w", err)
	}
	defer rows.Close()

	var out []*DispatchUnit
	for rows.Next() {
		u := &DispatchUnit{State: UnitStateLeased, CurrentLeaseID: &leaseID}
		if err := rows.Scan(&u.ID, &u.RunID, &u.DispatchSeq, &u.SpecPath,
			&u.LeaseCount, &u.FailCount); err != nil {
			return nil, fmt.Errorf("scan dispatched unit: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// insertInitialAttemptsTx inserts one attempts row per dispatched unit with
// status NULL and reported_at NULL. The unique index on (lease_id, spec_path)
// provides idempotency; each unit has exactly one spec_path so the row count
// equals the unit count.
func insertInitialAttemptsTx(
	ctx context.Context,
	tx pgx.Tx,
	runID, leaseID uuid.UUID,
	units []*DispatchUnit,
	isRetest bool,
) error {
	if len(units) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, u := range units {
		batch.Queue(`
			INSERT INTO attempts (lease_id, dispatch_unit_id, run_id, spec_path, kind)
			VALUES ($1, $2, $3, $4, $5)
		`, leaseID, u.ID, runID, u.SpecPath, attemptKindForUnit(u.LeaseCount, isRetest))
	}
	br := tx.SendBatch(ctx, batch)
	defer func() { _ = br.Close() }()
	for i := range units {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("insert attempts row %d: %w", i, err)
		}
	}
	return nil
}

// attemptKindForUnit classifies a newly dispatched attempt as fresh, reclaim, or retest.
func attemptKindForUnit(leaseCount int, isRetest bool) string {
	if isRetest {
		return LeaseKindRetest
	}
	if leaseCount > 1 {
		return LeaseKindReclaim
	}
	return LeaseKindFresh
}

// leaseKindForBatch returns reclaim if any unit in a non-retest checkout was previously leased.
func leaseKindForBatch(units []*DispatchUnit) string {
	for _, u := range units {
		if u.LeaseCount > 1 {
			return LeaseKindReclaim
		}
	}
	return LeaseKindFresh
}

// expireOverdueLeasesForRun runs the same lease-expiry sweep the reaper does
// but scoped to a single run. Used by AtomicCheckout for tighter response
// latency on reclaim. Best-effort: errors are returned but the caller may
// log-and-continue. Returns the number of units reclaimed back to pending,
// so the caller can fold it into a stale in-memory pending count without an
// extra query.
func (s *Store) expireOverdueLeasesForRun(ctx context.Context, runID uuid.UUID) (int, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id FROM leases
		 WHERE run_id = $1 AND released_at IS NULL AND deadline < now()
	`, runID)
	if err != nil {
		return 0, fmt.Errorf("scan overdue leases: %w", err)
	}
	defer rows.Close()
	var leaseIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		leaseIDs = append(leaseIDs, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var reclaimed int
	for _, id := range leaseIDs {
		outcome, err := s.expireOneLease(ctx, id)
		if err != nil {
			return reclaimed, err
		}
		if outcome != nil {
			reclaimed += len(outcome.ReclaimedUnitIDs)
		}
	}
	return reclaimed, nil
}

// recountInProgressRunActivityTx locks the run row FOR NO KEY UPDATE (compatible
// with the FOR KEY SHARE lock acquired by insertLeaseTx's FK on run_id), verifies
// it is still in_progress, recomputes its materialized counters from dispatch_units,
// and bumps last_activity_at. Used by AtomicCheckout and AtomicRetestCheckout.
func recountInProgressRunActivityTx(ctx context.Context, tx pgx.Tx, runID uuid.UUID) error {
	var status string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM orchestration_runs WHERE id = $1 FOR NO KEY UPDATE
	`, runID).Scan(&status); err != nil {
		return fmt.Errorf("lock run: %w", err)
	}
	if status != RunStatusInProgress {
		return ErrRunNotInProgress
	}
	if err := recountRunCountersTx(ctx, tx, runID, false); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE orchestration_runs
		   SET last_activity_at = now()
		 WHERE id = $1
	`, runID); err != nil {
		return fmt.Errorf("update run activity: %w", err)
	}
	return nil
}
