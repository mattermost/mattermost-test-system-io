SET lock_timeout = '5s';

-- Rollout note: DEFAULT 'fresh' assumes previous-release checkout writers are
-- quiesced before applying this migration; if rolling out with live old writers,
-- re-run the backfill CTE after old checkout writers drain so late reclaim rows
-- written without an explicit `kind` are classified accurately.
ALTER TABLE leases
    ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'fresh'
        CHECK (kind IN ('fresh', 'reclaim', 'retest'));

ALTER TABLE attempts
    ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'fresh'
        CHECK (kind IN ('fresh', 'reclaim', 'retest'));

-- Backfill attempt kinds from per-unit chronological history (ordered by the
-- database-generated UUIDv7 attempts.id, which reflects actual row insertion
-- order rather than transaction-start created_at):
--   1. First attempt on a unit -> 'fresh'
--   2. Prior attempt expired or prior lease expired / timed out -> 'reclaim'
--   3. Otherwise (prior attempt completed without expiry) -> 'retest'
--
-- Historical backfill limitation: pre-000031 attempts rows have no separate
-- monotonic sequence column, and PostgreSQL 18.3 uuidv7() guarantees
-- monotonicity only within a single backend. Cross-backend backward system
-- clock steps between checkouts on different connections can still reverse
-- id ordering for historical rows.
WITH ordered AS (
    SELECT a.id,
           ROW_NUMBER() OVER (
               PARTITION BY a.dispatch_unit_id
               ORDER BY a.id
           ) AS rn,
           LAG(a.expired) OVER (
               PARTITION BY a.dispatch_unit_id
               ORDER BY a.id
           ) AS prev_expired,
           LAG(l.release_reason) OVER (
               PARTITION BY a.dispatch_unit_id
               ORDER BY a.id
           ) AS prev_release_reason
      FROM attempts a
      JOIN leases l ON l.id = a.lease_id
),
classified AS (
    SELECT id,
           CASE
               WHEN rn = 1 THEN 'fresh'
               WHEN prev_expired IS TRUE OR prev_release_reason IN ('expired', 'run_timed_out') THEN 'reclaim'
               ELSE 'retest'
           END AS computed_kind
      FROM ordered
)
UPDATE attempts a
   SET kind = c.computed_kind
  FROM classified c
 WHERE a.id = c.id
   AND c.computed_kind <> 'fresh';

-- Aggregate lease kind from its attempts (precedence: retest > reclaim > fresh).
WITH lease_kinds AS (
    SELECT lease_id,
           CASE
               WHEN BOOL_OR(kind = 'retest') THEN 'retest'
               WHEN BOOL_OR(kind = 'reclaim') THEN 'reclaim'
               ELSE 'fresh'
           END AS computed_kind
      FROM attempts
     GROUP BY lease_id
)
UPDATE leases l
   SET kind = lk.computed_kind
  FROM lease_kinds lk
 WHERE l.id = lk.lease_id
   AND lk.computed_kind <> 'fresh';

RESET lock_timeout;
