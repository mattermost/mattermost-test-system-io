# TSIO KPI Technical Spec

**Epic:** [SEC-11376](https://mattermost.atlassian.net/browse/SEC-11376) · **Product Overview:** [TSIO KPIs: Measuring test health](./tsio-kpis-measuring-test-health.md) · **Execution Plan:** [SEC-11376 Epic Plan](./sec-11376-epic-plan.md)

## How to Read Evidence Tags

| Tag | Meaning |
|---|---|
| `[verified]` | Verified directly against `origin/main` source files during spec reconciliation. |
| `[review]` | Read in the TSIO codebase by a read-only review agent; treat as likely, verify before editing. |
| `[built]` | Shown by the Phase 0 draft's own tests in a scratch environment; not yet reviewed or merged to `main`. |
| `[guess]` | Proposal or estimate requiring data validation or team decision. |

---

## Architecture & Production Constraints

```
Reports (S3) + CI Run Context
        │
        ▼
┌──────────────────────────────────────────────────────────┐
│ Facts (deterministic, rebuildable from S3)               │
│   report_groups (+ run context) · tests (stable ID)      │
│   test_cases (+ signature_id, stack, project, tags)      │
│   failure_signatures (algo_version + merged_into_id)     │
└───────────────┬──────────────────────────────────────────┘
                │
                ├───────────────────────────────┐
                ▼                               ▼
┌───────────────────────────────┐ ┌────────────────────────┐
│ Derived (SQL view + rollups)  │ │ Annotations            │
│   kpi_test_results (base view)│◄│   verdicts (AI triage) │
│   kpi_daily_* (rollup tables) │ └────────────────────────┘
└───────────────┬───────────────┘
                │
                ▼
┌──────────────────────────────────────────────────────────┐
│ Serving                                                  │
│   GET /api/v1/kpi/* · POST/GET /api/v1/verdicts*         │
│   ├── TSIO Operational Pages (/kpi, /kpi/prs, /kpi/fail) │
│   ├── Grafana Executive Scorecard (reads /api/v1/kpi/*)  │
│   └── Later: MCP tools + weekly digest (SEC-11504)       │
└──────────────────────────────────────────────────────────┘
```

### Production Infrastructure Realities `[verified]`

From [infra/lib/config.ts](../../infra/lib/config.ts) and [migrations/000028_suites_report_file_idx.up.sql](../../apps/server/migrations/000028_suites_report_file_idx.up.sql):

- **Production DB:** AWS RDS PostgreSQL (`db.m7g.large`: 2 vCPU, 8 GiB RAM, 100 GiB encrypted gp3 storage, **Multi-AZ**). Multi-AZ provides a synchronous standby for failover only—**it does not serve read queries**.
- **App tier:** 2 ECS Fargate tasks (`1 vCPU / 2 GiB RAM` each). Staging uses an ephemeral 512 MiB ECS Postgres container and **cannot** be used to benchmark KPI query latency.
- **Scale:** `suites` already has **~5M+ rows** (implying tens of millions of `test_cases` rows), and full-table/wide-window scans on `suites`/`test_cases` recently caused 60s ALB 504s (fixed by PR #133).
- **Migration numbering:** `000028_suites_report_file_idx` and `000029_dispatch_units_current_lease_idx` are already merged on `main`. All Phase 0–2 migrations below are renumbered starting at `000030`.
- **Consequence for KPIs:** Do **not** serve 30d/90d KPI endpoints from live joins over raw `test_cases`. Use pre-aggregated daily/per-group rollup tables (`kpi_daily_*`) from day one, following the incremental projection pattern in [projection.go](../../apps/server/internal/api/reports/projection.go). Add an RDS Read Replica only if ad-hoc SQL or direct Grafana SQL access is enabled later.

---

## 1. Phase 0: Make the Data Trustworthy

**Goal:** Every downstream number uses one status rule, stores retries and error stacks, guards against late-report races, and enforces route/token contracts.  
**Exit:** All six tasks reviewed and landed; shadow comparison (`SEC-11525`) reviewed by the team; dashboard metric shifts announced.

| Jira | Scope | Migration / Status |
|---|---|---|
| **SEC-11512** | Single canonical status rule in Go (`internal/teststatus`) with a SQL twin `tsio_test_verdict()`. Used by ingest, rollups, JSON pass rate, run pages, orchestration, and the Playwright worker. | Draft `[built]` · Renumber to `000032` |
| **SEC-11510** | Ingest fidelity: decode Cypress retry attempts (`retry_count`, `flaky`, `estack` kept). Store Playwright `project`, `tags`, `annotations`, and error stacks. *(Note: Playwright `ingest/playwright.go` and Detox `ingest/detox.go` PR #122 already store per-attempt retries `[verified]`.)* | Draft `[built]` · Renumber to `000030` |
| **SEC-11513** | Lease & attempt kinds (`fresh`, `reclaim`, `retest`), backfilled. Late-report guard: a unit is finalized only when `current_lease_id` matches the reporting lease (`FOR UPDATE`, lease locked first in reaper order). Late workers receive `200` with `late_report: true` and `superseded_unit_ids`. | Draft `[built]` · Renumber to `000031` |
| **SEC-11505** | *Platform prerequisite:* `openapi.yaml` contract test failing in both directions (upload routes opt out of body validation so runtime stays unchanged). | Draft `[built]` |
| **SEC-11518** | *Platform prerequisite:* Single minimum-role table per route; CI OIDC/API tokens restricted to `begin`/`register` (and later `/verdicts`) for their own repository. `TSIO_AUTHZ_MODE=off\|log-only\|enforce`. | Draft `[built]` |
| **SEC-11525** | `TSIO_STATUS_RULE=legacy\|shared` toggle (default `legacy`) on read-time paths (JSON pass rate, orchestration counts, run page) plus `tsioctl status-shadow` comparison over recent runs before flipping default to `shared`. | Built (`#140`, `cmd/tsioctl/status_shadow.go`) |

*Open items from Phase 0 draft (resolved):* dispatch-action `package.json` diff is clean (only test scripts added), and the `sessions.ip` `inet` cast bug in [session.go](../../apps/server/internal/auth/session/session.go) is fixed in `#135`.

### Canonical Status Rule `[built]`

- **Attempt:** `passed`, `flaky` → `pass`; `skipped`, `pending` → `skip`; `failed`, `timedOut`, `interrupted`, `unknown` → `fail`.
- **Test verdict (over one retry chain):** `flaky` if it both passed and failed (or framework marked `flaky`); else `failed` if any attempt failed; else `passed` if any passed; else `skipped`. Missing attempts or missing `full_title` = not counted.
- **Spec verdict:** `failed` if any test failed, or if a spec reported zero tests (`spec-did-not-run`).
- **Pass rate:** `(passed + flaky) / (passed + flaky + failed)` (skipped excluded from denominator).

**Known Phase 0 TODOs (audited status):**
- `SEC-11512-web-status-rule`: Fixed on `apps/web/src/components/orchestration/orchestration_tab.tsx` (`aggregateTestStatus` aligns with `tsio_test_verdict`, handles explicit `'flaky'`, `'pending'`, `''`, and fail-closed unknown statuses, and skips blank `full_title` in `aggregateUnitTests`).
- Empty-spec handling (`Cypress` / `Detox` / `Maestro`): Playwright emits `failed` (`spec-did-not-run`) unless excluded by project; Cypress (`cypress.ts`), Detox (`detox.ts`), and Maestro (`maestro.ts`) still emit `skipped` on zero test cases (left as-is pending framework decision to avoid false reds).
- `SEC-11512-retest-by-kind`: Implemented for orchestration duration breakdown via `attempts.kind = 'retest'` (`aggregations.go`); `aggregateWallClockSpans` (`handlers.go`) and `rollupTitleStatus` (`title_rollup.go`) still use `gh_job_name` regex for upload-only compatibility.
- `SEC-11512-cross-shard-verdict`: Handled per unique title across shards in `title_rollup.go` (`rollupTitleStatus`); `aggregateGroupStats` (`handlers.go`) still sums per-report counts.

---

## 2. Phase 1: Facts (Context, Identity, Signatures, Backfill)

**Goal:** Every test has a stable ID, every failed result has a signature, and every run has a stage and app.  
**Exit:** Historical and live failed results have signatures; `stage` and `app` resolve; signature rule validated on real failures.

### 2.1 Run Context (`SEC-11507`)

- Add to `report_groups`: `stage` (`pr`, `main`, `release`, `nightly`, `manual`, `other`), `event_name`, `base_ref`, `head_ref`, `platform`, `server_version`, `app_version`, `edition`; plus `reports.platform` for mobile.
- Existing columns `[verified]`: `repository`, `commit_sha`, `name` (lane), `gh_run_id`, `gh_run_attempt`, `gh_pr_number`, `branch`.
- Backfill `stage` for historical rows using the branch/PR classification rules in [branch_filter.go](../../apps/server/internal/api/reports/branch_filter.go) `[verified]`.
- Add `apps(repository, app)` config table (`000033`): `mattermost/mattermost → mattermost`, `mattermost/mattermost-mobile → mobile`, `mattermost/desktop → desktop`. KPI queries join via `LEFT JOIN LATERAL` with safe `NULL` fallback for unmapped repos; legacy `.git`-suffixed rows in `report_groups` do not match `apps.repository` until normalized.

### 2.2 Validate Signature Rule on Real Data (`SEC-11524`) `[verified]`

Completed on a 592-failure live-production audit ([sec-11524-signature-validation.md](./sec-11524-signature-validation.md)):
- Measured signatures per failure, top-50 split/merge behavior, and framework fallback rates across Playwright, Cypress, Detox, and Maestro.
- Added golden corpus (`internal/errorsig/testdata/golden_corpus.json`) and promoted signature fingerprinting to **`algo_version = 2`** in `#145` (hashes `frame_file(top_frame)` + normalizes random hex IDs).

### 2.3 Test Identity & Failure Signature (`SEC-11519`, Migration `000034`)

```sql
CREATE TABLE tests (
  id             uuid PRIMARY KEY DEFAULT uuidv7(),
  repository     text NOT NULL,
  framework      text NOT NULL,
  test_key       text NOT NULL, -- 'zephyr:MM-T1234' else 'h:' || sha256(repo, normalized file, normalized title)
  zephyr_key     text,
  file           text NOT NULL,
  full_title     text NOT NULL,
  first_seen_at  timestamptz NOT NULL DEFAULT now(),
  last_seen_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (repository, test_key)
);

CREATE TABLE failure_signatures (
  id                        uuid PRIMARY KEY DEFAULT uuidv7(),
  fingerprint               text NOT NULL UNIQUE,
  algo_version              smallint NOT NULL,
  error_class               text,
  normalized_message        text NOT NULL,
  top_frame                 text,
  sample_message            text, -- stored, not hashed
  first_seen_at             timestamptz NOT NULL,
  first_seen_report_group_id uuid,
  merged_into_id            uuid REFERENCES failure_signatures(id)
);

-- Indexes on test_cases(test_id) and test_cases(signature_id) are deferred to SEC-11506.
-- Migration 000034 adds columns and attaches NOT VALID FKs; 000035 validates them
-- without holding an ACCESS EXCLUSIVE table scan on test_cases.
ALTER TABLE test_cases
  ADD COLUMN IF NOT EXISTS test_id uuid,
  ADD COLUMN IF NOT EXISTS signature_id uuid;

ALTER TABLE test_cases
  ADD CONSTRAINT test_cases_test_id_fkey FOREIGN KEY (test_id) REFERENCES tests(id) NOT VALID;
ALTER TABLE test_cases
  ADD CONSTRAINT test_cases_signature_id_fkey FOREIGN KEY (signature_id) REFERENCES failure_signatures(id) NOT VALID;

-- Migration 000035_validate_test_cases_fks:
ALTER TABLE test_cases VALIDATE CONSTRAINT test_cases_test_id_fkey;
ALTER TABLE test_cases VALIDATE CONSTRAINT test_cases_signature_id_fkey;
```

- **Key design notes:**
  - `project` and `platform` stay on the execution row, not in `test_key`, so mobile iOS/Android failures on shared test titles aggregate cleanly while flakiness computes per `(test_id, project, platform)`.
  - First error line normalizer: strip ANSI; replace UUIDs, hex IDs, numbers, timestamps, URLs, temp paths, and durations; keep stable selectors; truncate to 500 characters.
  - `top_frame` is always stored; `algo_version = 2` (`#145`, validated by `SEC-11524`) includes `frame_file(top_frame)` in the fingerprint hash (`sha256(algo_version | error_class | normalized_message | frame_file(top_frame))`).
  - Fallbacks when no usable error exists: `interrupted`, `timeout`, `spec-did-not-run`, `no-error:<class>:<framework>`.
  - Version bumps and manual/automated merges create a new row and set `merged_into_id` on old rows; lookups follow the chain.

### 2.4 Backfill & RDS Rollout Safety (`SEC-11506`)

- Implement a resumable, idempotent `tsioctl` command that re-parses raw S3 JSON/XML reports to populate `test_id`, `signature_id` (including fallbacks), stacks, and `stage`.
- **Production RDS guardrails (mandatory):**
  1. Check RDS free storage and enable RDS `maxAllocatedStorage` (storage autoscaling) before adding `error_stack`, `test_id`, `signature_id`, and indexes across tens of millions of `test_cases` rows.
  2. Throttle backfill batch size and sleep intervals so `db.m7g.large` CPU/IOPS do not starve live CI ingestion.
  3. Because `golang-migrate` wraps migrations in a single transaction, **never put `CREATE INDEX CONCURRENTLY` inside a migration file**. For new columns (`test_cases.test_id`, `test_cases.signature_id`), deploy the migration that adds the columns (with `NOT VALID` foreign keys) **first** — PostgreSQL rejects index builds on columns that do not yet exist — then run `CREATE INDEX CONCURRENTLY` manually and verify `pg_index.indisvalid` before any index-validating migration runs (matching [000028_suites_report_file_idx.up.sql](../../apps/server/migrations/000028_suites_report_file_idx.up.sql) `[verified]`).

---

## 3. Phase 2: Annotations, Rollups, and KPIs

**Goal:** AI triage verdicts are persisted and reused by signature; all five KPIs are served fast from pre-aggregated rollups.  
**Exit:** Repeat failures return prior verdicts; every KPI endpoint matches hand-computed test fixtures and declares explicit lane coverage.

### 3.1 Verdicts (`SEC-11517`) & Triage Integration (`SEC-11514`)

- Confirm actual JSON payload emitted by `mattermost-test-automation-toolkit` (`toolkit#5`, `test-system-io#116`, `#123`) before locking columns. Store triage's `label` verbatim without remapping.

```sql
CREATE TABLE verdicts (
  id              uuid PRIMARY KEY DEFAULT uuidv7(),
  report_group_id uuid REFERENCES report_groups(id) ON DELETE SET NULL,
  repository      text NOT NULL,
  test_id         uuid REFERENCES tests(id), -- NULL = lane-level verdict
  signature_id    uuid REFERENCES failure_signatures(id),
  label           text NOT NULL,
  decided_by      text,
  rule            text,
  confidence      numeric,
  summary         text,
  model           text,
  triage_url      text,
  error_context   jsonb, -- redacted on write, NEVER returned by any read API
  reused_from_id  uuid REFERENCES verdicts(id),
  created_at      timestamptz NOT NULL DEFAULT now(),
  superseded_at   timestamptz
);

CREATE UNIQUE INDEX verdicts_current_uq ON verdicts (
  report_group_id,
  COALESCE(test_id, '00000000-0000-0000-0000-000000000000'::uuid),
  COALESCE(signature_id, '00000000-0000-0000-0000-000000000000'::uuid)
) WHERE superseded_at IS NULL;
```

- `POST /api/v1/verdicts`: batch, idempotent; requires uploader role (`SEC-11518`) with CI token repo matching body `repository`. Redact tokens, emails, and credentialed URLs from `error_context` before insert.
- `GET /api/v1/verdicts/by-signature/{fingerprint}`: latest non-superseded verdict within `90d` (configurable), traversing `merged_into_id`. Reused verdicts record `reused_from_id`.
- `SEC-11514` (outside this repo): triage automation looks up signature verdicts before invoking LLM and posts verdicts back; TSIO outages must fail open and never block PR triage.

### 3.2 KPI Computation & Pre-Aggregated Rollups

Base canonical view `kpi_test_results` joins `test_cases`, `suites`, `reports`, `report_groups`, and `tests`. **Pre-aggregate into daily/group rollup tables** (`kpi_daily_lane_metrics`, `kpi_daily_signature_metrics`, `kpi_test_commit_outcomes`) refreshed incrementally on group completion/projection refresh (like [projection.go](../../apps/server/internal/api/reports/projection.go)) and by a background catch-up sweep.

Why rollups are required from v1:
1. Prevents 30d/90d scans over tens of millions of `test_cases` rows from causing ALB 504s or starving CI writes on `db.m7g.large`.
2. Solves the retention conflict: `tsioctl orchestration prune` ([orchestration.go](../../apps/server/cmd/tsioctl/orchestration.go#L100)) deletes old orchestration rows that KPIs 2 and 5 depend on `[verified]`. Scheduled pruning stays paused until daily rollups persist those aggregates.

| # | KPI | Exact Rule & Verified Codebase Notes |
|---|---|---|
| 1 | **Main first-attempt pass rate** (`SEC-11516`) | **Primary (test-level):** tests on `stage = 'main'` passing on their earliest attempt (`lease.kind = 'fresh'` / `retry_count = 0`) ÷ total tests run, weekly by `(app, lane)`.<br>**Secondary (lane-level):** `gh_run_attempt = 1` lanes on `main` with `completed_fail_count = 0` (plus strict variant with 0 retried units). Explicit lane coverage returned because upload-only lanes lack lease history. |
| 2 | **PR false-red rate** (`SEC-11509`) | Settled (`> 24h` old) red PR E2E lanes (`gh_pr_number > 0`, lane `name` in configured list) where a later `gh_run_attempt` on the same `(repository, commit_sha, name)` went green ÷ all settled red PR E2E lanes. Red = `completed_fail_count > 0` or timed out (never `report_groups.status`, matching commit-status rules `[review]`; upload-only uses `test_stats_json->>'failed' = '0'`). Reason priority: (1) went green on rerun, (2) all failed signatures also failed on `main` or 3+ other PRs within 24h, (3) other. |
| 3 | **Flaky test count** (`SEC-11516`) | Distinct `(test_id, project, platform)` with mixed outcomes (at least 1 pass and 1 fail across any attempt, shard, or run) on the same `commit_sha`, on `>= 2` commits in the trailing 14 days, grouped by `app`. |
| 4 | **Recurring failures** (`SEC-11521`) | Signatures ranked by raw count and rate per 1,000 executions of affected tests; trend = 14d rate vs prior 14d rate. State: `Active` (seen in 7d), `Quiet` (0 in 7d and `>= 500` runs of affected tests), `Not enough runs` (0 in 7d and `< 500` runs), `Resurfaced` (seen after `Quiet`). |
| 5 | **E2E run time** (`SEC-11516`) | `p50` and `p90` of `report_groups.total_duration_ms` for completed PR lanes. **Verified in [projection.go#L82-L96](../../apps/server/internal/api/reports/projection.go#L82-L96):** `total_duration_ms` IS wall-clock (`last_test_at - begin_at`), not a shard sum—**but it is `NULL` for upload-only lanes** (orchestration runs only). Note: Detox and Maestro orchestration are already supported (`000025`, `000026`), so coverage depends on each repo's CI workflow; optionally add an upload-only fallback (`max(finished_at) - min(started_at)`) or label coverage as orchestrated lanes. |

*Supporting (`SEC-11520`):* triage coverage, verdict reuse rate, label mix, run completion rate.

### 3.3 Proposed API (`/api/v1`)

Shared query params (matching URL filters): `app`, `repo`, `stage`, `lane`, `platform`, `window` (`7d|14d|30d|90d`), `sort`, `page`.

| Endpoint | Purpose |
|---|---|
| `GET /kpi/summary` | Five KPIs, period deltas, weekly series (for TSIO & Grafana), and explicit lane coverage |
| `GET /kpi/failures` | Ranked failure signatures with rate, trend, state, and latest triage label |
| `GET /kpi/failures/{id}` | Single signature daily series, affected tests/repos, first seen, latest verdict |
| `GET /kpi/prs/red` | Red PR E2E lanes now (age, reason, cross-PR/main match) + reason mix |
| `GET /kpi/flaky` | Flaky test counts and top flaky tests by `app` |
| `GET /tests/{id}/state` | Test state (`flaky`, `new`, `known`) |
| `POST /verdicts`, `GET /verdicts/by-signature/{fingerprint}` | Triage write & reuse lookup |

Keep `openapi.yaml` updated in lockstep; the Phase 0 contract test enforces it.

---

## 4. Phase 3: Operational UI & Verification

- **Report Page (`SEC-11508` → `SEC-11648` / `SEC-11649`):** Three operational views (`/kpi`, `/kpi/prs`, `/kpi/failures/:id`) with URL-persisted filters. Initially shipped as Go SSR (`#151`, `internal/htmlpage/`) for Phase 3 velocity, then replaced by React KPI pages (`SEC-11648` `#160`) with Go SSR KPI pages retired (`SEC-11649` `#161`).
- **Tests (`SEC-11515`):**
  - Unit: normalizer golden corpus, fallback signatures, KPI edge cases (zero runs, `< 500` runs, short windows).
  - Integration: rollup refresh & query accuracy against seeded data (multi-platform mobile case, retest chain, false-red attribution).
  - Contract (`-tags=e2e`): verdict write authz, wrong-repo rejection, `merged_into_id` lookup traversal, redaction check (`error_context` never leaked).
  - Shadow comparison (`SEC-11525`): legacy vs shared status rule report on recent real runs.

---

## 5. Phase 4 / Later: Grafana Executive Scorecard & MCP

- **Grafana Executive Scorecard (for CEO / CTO / VP):** Thin 6-panel dashboard querying `/api/v1/kpi/summary` and `/api/v1/kpi/prs/red` (or a dedicated `/metrics` / JSON endpoint) with deep links back to TSIO. Never queries raw `test_cases`.
- **MCP & Weekly Digest (`SEC-11504`):** Build an MCP server wrapping the settled `/api/v1/kpi/*` and `/api/v1/tests/*` endpoints for interactive IDE/agent debugging—never for CI triage automation (which uses REST).
- **Automated Fix Detection (`SEC-11511`):** Spike to correlate merged GitHub PRs with signature quiet transitions.
