# SEC-11376 Execution Plan — KPI: Capture KPI Information in TSIO

**Jira Epic:** [SEC-11376](https://mattermost.atlassian.net/browse/SEC-11376)  
**Status:** Backlog · **Team Ownership:** Release · **Labels:** `Q4-2026-testinfra` · **Due Date:** 30/Jan/27  
**Companion Docs:** [TSIO KPIs: Measuring test health](./tsio-kpis-measuring-test-health.md) · [TSIO KPI Technical Spec](./tsio-kpi-technical-spec.md)

---

## Updated Epic Description (Ready to Paste into SEC-11376)

### Goal
Capture and report E2E test health KPIs in TSIO from deterministic CI/test facts that require **no human input**. Foundation first: one canonical test status rule, ingest fidelity (retries & stacks), run context, stable test identity, and an error signature on every failed result.

### Agreed Scope
- Save AI triage verdicts with error context and triage's own labels so earlier investigations can be looked up by signature and reused.
- Store a stable `test_id` and normalized `signature_id` for every failure, with versioned lineage (`merged_into_id`).
- Compute five core KPIs via **pre-aggregated daily/per-group SQL rollups** (backed by a canonical base view) so 30d/90d queries stay fast on RDS without scanning raw `test_cases`.
- Serve two complementary tiers from the same APIs:
  1. **TSIO Operational Views (`/kpi`, `/kpi/prs`, `/kpi/failures/:id`)** for QA & developers (URL-persisted filters, drill-down to runs, stacks, screenshots, verdicts).
  2. **Grafana Executive Scorecard (Phase 4)** for leadership (CEO/CTO/VP weekly trends consuming TSIO's pre-aggregated `/api/v1/kpi/*` APIs, never raw `test_cases`).
- **MCP (`SEC-11504`)** deferred until REST KPI endpoints settle.

### The Five KPIs
1. **Main first-attempt pass rate** — Primary: test-level (tests on `main` passing first attempt with no retry ÷ tests run); Secondary: lane-level + strict no-retried-unit gap (explicit lane coverage).
2. **PR false-red rate** — Lower bound (`"at least"`): settled (`>24h`) red PR E2E lanes that went green on rerun with a later `gh_run_attempt` ÷ all settled red PR E2E lanes, with reason attribution.
3. **Flaky test count** — Tests (`test_id`, `project`, `platform`) with mixed pass/fail on the same commit across `>= 2` commits in 14 days, by `app`.
4. **Recurring failures** — Ranked signatures with rate per 1,000 executions of affected tests, 14d trend, and computed state (`Active`, `Quiet`, `Not enough runs`, `Resurfaced`).
5. **E2E run time (`p50` / `p90`)** — Wall-clock `total_duration_ms` (`last_test_at - begin_at`) for completed PR lanes (orchestrated lanes; excludes build/image/queue time).

Alongside (`SEC-11520`): triage coverage, verdict reuse rate, label mix, run completion rate.

### Out of Scope (v1)
- Regression classification ("caught at PR vs escaped"): cannot be determined reliably from test data without human tagging.
- Per-team ownership views, manual "Fixed" overrides, human review of AI verdicts.
- Automated fix-event correlation from GitHub PRs (deferred to `SEC-11511`).

---

## Schedule & Milestone Cutline (Important)

- **Calendar check:** Between **24 Nov 2026** and the Jira due date **30 Jan 2027**, there are roughly **7–9 working weeks** (accounting for year-end holidays), whereas the full Phases 0–3 estimate is **37–55 engineer-days (~8–11 weeks for 1 engineer)**.
- **Recommended cutline to de-risk 30 Jan 2027:**
  1. **Use Go SSR (`internal/htmlpage/`) for Phase 3 (`SEC-11508`)** instead of React to save ~1.5x UI effort (`3–5 d` vs `5–8 d`).
  2. **Gate on Milestone M1 (Phases 0–2 APIs + Rollups)** as the hard target before Jan 30: once `SEC-11516`, `SEC-11509`, `SEC-11521`, `SEC-11520` APIs and rollups land, both AI triage verdict reuse and a thin Grafana executive scorecard can already run even if some Phase 3 UI polish slips.
  3. **Call out `SEC-11505` and `SEC-11518` explicitly as Phase 0 platform hardening prerequisites** so stakeholders understand why Phase 0 takes ~2 weeks.

---

## Phased Delivery & Jira Ticket Adjustments

### Phase 0: Data Trust & Platform Prerequisites (9–13.5 eng-days)
*Note: A first draft of the first five tickets exists in a scratch workspace (unreviewed, unmerged). Renumber draft migrations from `000028–000030` to `000030–000032` because `000028_suites_report_file_idx` and `000029_dispatch_units_current_lease_idx` are already merged on `main`.*

- **`SEC-11512`** — Use one pass/fail rule everywhere (`2–3 d`) *(Migration `000032`; track follow-ups for cross-shard verdicts, retest-by-kind, web UI parity)*
- **`SEC-11510`** — Store Cypress retries and Playwright project, tags and stack (`2–3 d`) *(Migration `000030`; Playwright & Detox retries already exist on `main`)*
- **`SEC-11513`** — Mark retest runs and block late reports (`1–2 d`) *(Migration `000031`)*
- **`SEC-11505`** — *[Platform Prerequisite]* Fix `openapi.yaml` to match real routes (`1 d`)
- **`SEC-11518`** — *[Platform Prerequisite]* Enforce roles and tie the CI token to its repo (`1.5–2 d`)
- **`SEC-11525`** — Add `TSIO_STATUS_RULE` switch and before/after shadow comparison on recent runs (`1.5–2.5 d, guess`)

### Phase 1: Facts & Backfill (8.5–13.5 eng-days)
- **`SEC-11507`** — Add run context: `stage`, `branch`, `platform`, `versions`, and `apps` mapping (`2.5–3.5 d`)
- **`SEC-11524`** — Validate error signature rule on real production failures (`1–2 d, guess`) — **Decides whether `top_frame` is hashed in `algo_version = 1`**
- **`SEC-11519`** — Add `tests` (`test_id`), `failure_signatures` (`signature_id`), and `merged_into_id` (`3–5 d, guess`) *(Migration `000034`)*
- **`SEC-11506`** — Backfill old reports from S3 via `tsioctl` (`2–3 d, guess`)
  - **Update scope:** Verify RDS `db.m7g.large` free storage / enable `maxAllocatedStorage` autoscaling first; throttle batch rate; build `test_cases(test_id)` and `test_cases(signature_id)` indexes with `CREATE INDEX CONCURRENTLY` outside migrations (matching `000028`).

### Phase 2: Annotations, Rollups & KPIs (11.5–16.5 eng-days)
- **`SEC-11517`** — Store AI triage verdicts (`POST /verdicts`, `GET /verdicts/by-signature/{fingerprint}`, `error_context` redaction) (`2.5–3.5 d, guess`)
- **`SEC-11514`** — Send/lookup AI triage verdicts from `mattermost-test-automation-toolkit` (`2–3 d, guess`) *(fail-open if TSIO unavailable)*
- **`SEC-11516`** — Add daily KPI rollup tables + Main first-attempt pass rate, Flaky test count, and E2E run time APIs (`3–4 d`)
  - **Update scope:** Explicitly include `kpi_daily_*` rollup tables in v1 (not deferred "if slow") so 30d/90d queries avoid scanning raw `test_cases` and `tsioctl orchestration prune` has a safe rollup dependency.
- **`SEC-11509`** — Add PR false-red rate + reason attribution (`1–1.5 d`)
- **`SEC-11521`** — Add recurring failures list with `Active` / `Quiet` / `Not enough runs` / `Resurfaced` state (`2–3 d, guess`)
- **`SEC-11520`** — Add triage coverage, verdict reuse, label mix, and run completion metrics (`1–1.5 d, guess`)

### Phase 3: Operational UI & Verification (8–12 eng-days)
- **`SEC-11508`** — Build the TSIO KPI report pages (`/kpi`, `/kpi/prs`, `/kpi/failures/:id`) with URL-persisted filters (`3–5 d` using Go SSR)
- **`SEC-11515`** — Add unit, integration, `-tags=e2e` contract, redaction, and hand-computed KPI fixture tests (`5–7 d`)

### Phase 4 / Later (Post-v1 / Thin Consumers)
- **[New Ticket Recommended]** *Grafana Executive Scorecard (`2–3 d`)* — Build the 6-panel executive dashboard (Main Health, PR Signal Reliability, Reruns & CI Hours Burned, PR Wait Time p50/p90, Quality Debt Trend, AI Triage ROI) backed by `/api/v1/kpi/*` with deep links into TSIO.
- **`SEC-11504`** — Spike: weekly digest and MCP tools (wrapping settled `/api/v1/kpi/*` endpoints for IDE/agent Q&A).
- **`SEC-11511`** — Spike: detect fixes automatically from GitHub.

---

## Changes from Previous Draft

1. **Resolved KPI 1 conflict:** Standardized on **test-level** primary + **lane-level** secondary across the product doc, tech spec, and Jira epic.
2. **Resolved signature hashing conflict:** Aligned both docs so `top_frame` is always stored and its inclusion in the `algo_version = 1` hash is explicitly gated on `SEC-11524`.
3. **Upgraded KPI query architecture for prod RDS (`db.m7g.large`):** Replaced "live SQL views, materialize only if slow" with **pre-aggregated daily/group rollup tables from day one** (protecting live CI ingest from 504s/OLTP contention and unblocking `tsioctl orchestration prune`).
4. **Added RDS backfill guardrails to `SEC-11506`:** Storage check / autoscaling, throttled S3 re-parse batches, and out-of-transaction `CREATE INDEX CONCURRENTLY` (matching `000028`).
5. **Fixed migration collision with `main`:** Shifted Phase 0 migrations from `000028–000030` to `000030–000032` (`000028` merged in PR #133, `000029` merged in PR #162).
6. **Updated codebase facts verified on `main`:** Confirmed `total_duration_ms` is already wall-clock (`last_test_at - begin_at`, orchestrated runs only), Detox retries are already stored (PR #122), and Detox/Maestro orchestration already exists (`000025`, `000026`).
7. **Clarified TSIO vs Grafana vs MCP roles:** TSIO serves QA/devs + owns facts/rollups/REST APIs; Grafana serves CEO/CTO/VPs via a 6-panel scorecard over `/api/v1/kpi/*`; MCP (`SEC-11504`) stays deferred until REST contracts settle.
