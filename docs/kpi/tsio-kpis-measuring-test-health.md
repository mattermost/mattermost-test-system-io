# TSIO KPIs: Measuring Test Health

**Jira:** [SEC-11376](https://mattermost.atlassian.net/browse/SEC-11376) (Epic: *KPI: Capture KPI information in TSIO*)  
**Audience:** Engineering, QA, Release, Leadership  
**Companion Docs:** [TSIO KPI Technical Spec](./tsio-kpi-technical-spec.md) · [SEC-11376 Epic Plan](./sec-11376-epic-plan.md)

---

## Summary

TSIO already stores every E2E result, yet today it cannot answer basic engineering questions:

1. Is `main` healthy without retries hiding problems?
2. How often does a PR go red for a reason unrelated to the PR?
3. Which failures keep coming back, and are they resurfacing after going quiet?
4. How long does a PR wait for E2E execution?

This document defines **five core KPIs**, a **two-tier serving model** (operational TSIO pages for QA/developers with URL-persisted filters, plus a thin Grafana executive scorecard for leadership), and the data foundation required so every consumer reads the exact same numbers.

---

## Problem

Three data gaps prevent TSIO from answering those questions today:

1. **The numbers disagree.** The rule for `passed`, `failed`, `flaky`, and `skipped` exists in at least 7 places across the codebase. For example, `interrupted` counts as passed in some paths and failed in others. Any KPI built on top would inherit that disagreement.
2. **Ingest fidelity is incomplete.** While Playwright (`ingest/playwright.go`) and Detox (`ingest/detox.go`, PR #122) already store per-attempt retries, **Cypress retries are not decoded on the upload path** (always recorded as `0`), and Playwright `project`, `tags`, `annotations`, and error stacks are dropped. Without error stacks, one failure cannot be distinguished from another failure in the same test.
3. **Nothing identifies a failure over time.** Test result rows are deleted and re-created every time a report is re-extracted. There is no stable `test_id`, no normalized `error_signature`, and no place to store an AI triage verdict.

As seen on the E2E triage page, between 17 Aug and 2 Oct 2026 there were **1,247 red E2E runs** on PRs across `desktop`, `mattermost`, and `mobile`, and someone re-ran a red run on the same commit **246 times**. TSIO could not report how many of those reruns went green, which root-cause failures drove them, or whether fixes held.

---

## Proposal

1. **Fix the data first (Phase 0).**
   - Unify `passed` / `failed` / `flaky` / `skipped` into a single rule across Go and SQL, behind a shadow-comparison switch before cutover.
   - Decode Cypress retries (`retry_count`, `flaky`, `estack`) and store Playwright `project`, `tags`, `annotations`, and error stacks.
   - Mark orchestration lease/attempt kinds (`fresh`, `reclaim`, `retest`) and prevent a late worker report from finalizing a unit another worker already owns.
   - Land platform hardening prerequisites: OpenAPI route contract tests and repository-scoped CI write authorization.
2. **Add stable identity, signatures, and run context (Phase 1).**
   - Give every test a content-derived stable `test_id` and every failed test a normalized `signature_id`.
   - Capture run context (`stage`: `pr` / `main` / `release` / `nightly` / `manual` / `other`, `branch`, `platform`, versions) and backfill historical S3 reports safely.
3. **Store AI triage verdicts and compute KPI rollups (Phase 2).**
   - Persist AI triage verdicts verbatim (using triage's own labels) and allow lookup by `signature_id` before re-invoking AI.
   - Compute the five KPIs in **pre-aggregated daily/per-group SQL rollup tables** (backed by a canonical base view) so 30d/90d queries return in milliseconds without scanning tens of millions of `test_cases` rows on live RDS.
4. **Serve two audiences from one source of truth (Phases 3–4).**
   - **TSIO (`/kpi`, `/kpi/prs`, `/kpi/failures/:id`)** for **QA and Developers**: drill down to runs, stack traces, screenshots, red PRs right now, and recurring failure signatures. All filters live in the URL so any view is shareable.
   - **Grafana Executive Scorecard (Phase 4)** for **CEO / CTO / VPs**: a 6-panel weekly/90-day trend view powered by TSIO's pre-aggregated `/api/v1/kpi/*` endpoints, linking back into TSIO for details.
   - **MCP tools (`Later`)**: deferred until KPI REST endpoints and access patterns settle; reads the exact same API/rollups.

---

## The Five KPIs

Each KPI can be filtered by `app` (`mattermost`, `mobile`, `desktop`), `repo`, `stage`, `lane`, `platform`, and `window` (`7d`, `14d`, `30d`, `90d`). Every API response and UI card explicitly lists which lanes it covers.

| # | KPI | Question it answers | Definition |
|---|---|---|---|
| 1 | **Main first-attempt pass rate** | Is `main` healthy without retries hiding problems? | **Primary (test-level):** Tests on `main` that passed on their first attempt with no retry ÷ total tests run on `main` (weekly, per lane/app).<br>**Secondary (lane-level):** Lanes on `main` (`gh_run_attempt = 1`) that completed with no failed test; a strict variant also requires no retried unit on orchestrated lanes so the gap shows what retries hid. |
| 2 | **PR false-red rate** *(lower bound)* | How often does a PR E2E lane go red for reasons unrelated to the PR? | Red PR E2E lanes that went green on the same repo, commit, and lane with a later `gh_run_attempt` ÷ all settled red PR E2E lanes. Lanes younger than 24 hours are excluded until settled. Labeled `"at least"` because it only observes reds someone re-ran. |
| 3 | **Flaky test count** | How many tests are flaky? | Tests (per `test_id`, `project`, `platform`) with both a pass and a fail on the same commit, on at least 2 distinct commits in 14 days. Shown by `app`. |
| 4 | **Recurring failures** | Which failures keep coming back, and are they getting quieter? | Normalized error signatures ranked by occurrences and by rate per 1,000 executions of the affected tests, with 14d-vs-prior-14d trend and computed state (`Active`, `Quiet`, `Not enough runs`, `Resurfaced`). |
| 5 | **E2E run time** | How long does a PR wait for E2E? | `p50` and `p90` of wall-clock lane duration (`total_duration_ms = last_test_at - begin_at`) for completed PR lanes. Excludes build, image pull, and runner queue time (which TSIO does not capture). Currently populated for orchestrated lanes (`NULL` for upload-only lanes). |

*Supporting AI Triage Metrics (`SEC-11520`):* triage coverage (% of failed runs/tests triaged), verdict reuse rate (% resolved via signature lookup without an LLM call), label mix, and run completion rate.

---

## How It Works

### Data Separation

TSIO keeps three layers strictly separated:

| Layer | What | Who writes it |
|---|---|---|
| **Facts** | Test verdicts, retries, stacks, run context, stable `test_id`, `failure_signatures` | TSIO only, from uploaded reports and CI context. Deterministic and rebuildable from raw reports in S3. |
| **Annotations** | AI triage verdicts (`label`, `decided_by`, `rule`, `confidence`, `summary`, redacted `error_context`) | The triage automation, the only outside writer. |
| **Derived** | Canonical `kpi_test_results` view + pre-aggregated daily/group KPI rollup tables | SQL rollups refreshed incrementally / on schedule. Nothing raw is stored twice. |

### Error Signature

TSIO normalizes the first error line (strips ANSI escapes; replaces UUIDs, hex IDs, numbers, timestamps, URLs, temp paths, and durations; preserves stable selectors; truncates to 500 characters) and extracts the `top_frame`.

- `top_frame` is **always stored** on `failure_signatures`.
- Whether `top_frame` is included inside the SHA-256 hash or stored unhashed alongside `(algo_version, error_class, normalized_message)` will be decided from real production failure data in **SEC-11524** before freezing `algo_version = 1`.
- One root cause across 40 tests maps to one signature row. The normalization rule is versioned (`algo_version`) and supports `merged_into_id` lineage so signatures and verdicts survive rule upgrades.

### Recurring Failure State

The page never says `"Fixed"`. It reports only what observed executions prove:

| State | Rule |
|---|---|
| **Active** | Occurred in the last 7 days. |
| **Quiet** | Did not occur in the last 7 days, and the affected tests ran at least **500 times** in that period. |
| **Not enough runs** | Did not occur in the last 7 days, and the affected tests ran fewer than **500 times**. |
| **Resurfaced** | Occurred again after previously reaching **Quiet**. |

Rates are calculated **per 1,000 executions of the affected tests**, not raw counts, so reduced test volume cannot masquerade as improvement.

### False-Red Attribution

A lane counts as an E2E lane if it belongs to a PR (`gh_pr_number > 0`) and its lane `name` is in a configured E2E lane list. A lane is red if `completed_fail_count > 0` or the run timed out (matching commit-status rules). Each settled red lane receives one primary reason (first match wins):

1. **Went green on rerun** (later `gh_run_attempt` on the same commit + lane passed).
2. **Also failing elsewhere** (all of the lane's failed signatures also failed on `main`, or on 3+ other PRs, within 24 hours).
3. **Other**.

A red lane fixed by pushing a new commit is not counted as a rerun false-red, and the UI states this explicitly.

---

## Operational Views (TSIO) vs Executive Scorecard (Grafana)

### TSIO Operational Views (for QA & Developers)

Three server-rendered views with all filters persisted in the URL:

1. **Overview (`/kpi`):** Five KPI summary cards with trends and lane coverage notes, followed by ranked recurring failures with state (`Active`, `Quiet (9d)`, `Not enough runs`, `Resurfaced`).
2. **PR E2E (`/kpi/prs`):** PR false-red rate (`"at least X%"`), reason mix bar, and the **"Red now"** queue showing PR, lane, age, and whether the same signature is failing on `main` or other PRs.
3. **Failure detail (`/kpi/failures/:id`):** Daily occurrence/rate chart for one signature, before/after 14d rate comparison, affected tests and repos, first-seen PR/commit, and the latest AI triage summary/label.

UI principles: explicit empty and not-enough-data states; status always uses text as well as color; **no author names**; say `"E2E red"`, never `"blocked"`.

### Grafana Executive Scorecard (Phase 4 — for CEO / CTO / VP)

Once TSIO's pre-aggregated `/api/v1/kpi/*` endpoints are live, Grafana consumes them (never raw `test_cases`) for a 6-panel executive scorecard:

1. **Main Branch Health** — Weekly first-attempt pass rate by app vs target (e.g., 95%), with strict no-retry gap.
2. **PR Signal Reliability** — Weekly PR false-red rate + breakdown (*Green on rerun* / *Failing elsewhere* / *PR-specific*).
3. **Reruns & CI Hours Burned** — Unnecessary same-commit reruns and estimated CI hours wasted (`false-red reruns × p50 lane duration`).
4. **PR E2E Wait Time** — Weekly `p50` and `p90` PR E2E duration in minutes by app.
5. **Quality Debt Trend** — Flaky test count + `Active` / `Quiet` / `Resurfaced` signature counts over 90 days (no raw stack/error table).
6. **AI Triage ROI** — % of failures auto-triaged and % of verdicts reused via signature lookup.

Each Grafana panel deep-links to `/kpi` or `/kpi/prs` in TSIO when someone wants to inspect the underlying runs.
