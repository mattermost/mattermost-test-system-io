# test-system-io-dispatch-run

GitHub composite-bundled JavaScript action that drains a single matrix entry's slice of the orchestration dispatch queue.

Supports Playwright (default) and Cypress via the `framework` input. For each lease, the action:

1. `POST /api/v1/orchestration/checkout` to lease a spec (or sleep on a non-empty retest pool).
2. Shells out to the framework's runner:
    - `framework: playwright` — `npx playwright test --project=<playwright-project> --grep-invert @visual --no-deps <specs>` inside `<repo-dir>/<playwright-dir>` (default `e2e-tests/playwright`), reading results from `<playwright-dir>/<results-dir>` (default `results`).
    - `framework: cypress` — `npx cypress run --reporter cypress-multi-reporters --reporter-options configFile=reporter-config.json --spec <specs>` inside `<repo-dir>/<cypress-dir>` (default `e2e-tests/cypress`), reading per-spec Mochawesome JSON from `results/mochawesome-report/json/tests/[name].json`.
3. Parses the reporter JSON, applying flaky-aware aggregation (a test that passes after a retry is `flaky`, not `failed`).
4. `POST /api/v1/orchestration/complete` with the per-spec outcome.

At queue-empty, the accumulated invocations are uploaded as one shard:

- `POST /api/v1/reports/register` to register the JSON + screenshot manifest. The dispatch-begin action created the report group earlier in the run, so the worker doesn't call `/reports/begin`; the register response carries the report-group UUID needed for the upload URLs.
- Multipart `POST /api/v1/reports/upload/<group>/<upload>/{json,screenshots}`.

A worker that drains cleanly without ever leasing a unit (it started after the queue drained, or gave up after `max-idle-polls` empty polls) has no report to upload. It calls `POST /api/v1/orchestration/no-work` instead, so the run's report group counts it toward `total_reports_expected` once the run is `completed`. A worker that leased units and has not uploaded keeps the group short, and no no-work record counts until its report arrives. A worker that failed talking to the orchestrator records nothing; if it never leased a unit, its re-run can record no work and fill its slot.

OIDC tokens are minted on demand and cached for 5 minutes; HTTP 401 invalidates the cache and retries once. Transient network errors back off exponentially.

The calling workflow MUST grant `permissions: id-token: write`.

## Inputs

| name | required | default | description |
|---|---|---|---|
| `use-staging` | no | `false` | When `true`, target staging (`https://staging-test-io.test.mattermost.com`) instead of production (`https://test-io.test.mattermost.com`). |
| `oidc-audience` | no | `mattermost-test-system-io` | OIDC audience claim. |
| `composite-identity` | yes | — | Same JSON the dispatch-begin action received. |
| `framework` | no | `playwright` | Test framework this worker drives. `playwright` or `cypress`. |
| `repo-dir` | yes | — | Path to the checked-out repo whose test suite this run covers (e.g. `mattermost/mattermost`), with the e2e stack already up. |
| `playwright-dir` | no | `e2e-tests/playwright` | Path to the Playwright project, relative to `repo-dir`. Ignored when `framework: cypress`. |
| `results-dir` | no | `results` | Path to Playwright's results output, relative to `playwright-dir`. Ignored when `framework: cypress`. |
| `cypress-dir` | no | `e2e-tests/cypress` | Path to the Cypress project, relative to `repo-dir`. Only consulted when `framework: cypress`. |
| `artifacts-root` | yes | — | Writable directory for per-iteration archived results. |
| `github-token` | yes | — | Token with `actions:read` — used to look up `gh_job_id` from the rendered job name. |
| `gh-job-name` | yes | — | Rendered matrix job name (e.g. `orch-worker-3`). MUST match the calling job's `name:` field. |
| `pre-unit-command` | no | `""` | Bash script run from `repo-dir` before each leased unit, with `TSIO_UNIT_SPEC_PATH`, `TSIO_UNIT_SPEC_PATHS`, `TSIO_UNIT_OUTPUT_DIR`, `TSIO_FRAMEWORK` and `TSIO_UNIT_IS_RETEST` set. A failure skips the unit and reports it `failed` with the reason and the hook's last output, also as failed test cases in the worker's shard report. |
| `post-unit-command` | no | `""` | Bash script run after each leased unit, also when the pre hook failed or the runner timed out, with `TSIO_UNIT_STATUS` and `TSIO_UNIT_PRE_FAILED` too. A failure marks the unit `failed` with the reason. |
| `unit-hook-timeout-ms` | no | `120000` | Ceiling for one hook run; on expiry its process group is killed and the hook fails. A background process the hook leaves running after it exits is not killed. A unit with a hook is held to its lease (checkout plus `lease-timeout-ms`, after which the server gives it to another worker): the pre hook and the run (not Detox) stop early enough to leave this much for the post hook and 30s for reporting; a spec cut that way is `interrupted` and retested. Screenshots upload after the post hook and stop when those 30s begin. |
| `redact-values` | no | `""` | Secret values, one per line, scrubbed (raw, JSON-escaped and URL-encoded, also with any character written as an XML or HTML reference) from each unit's reported error text and titles and from every text file under its iteration dir before anything is reported or uploaded; also masked in the log. A value under 8 characters fails the worker. Images are left alone. |
| `redact-env-keys` | no | `""` | Names whose values (Maestro `--env` values, then the step's environment) are scrubbed as `redact-values` are. A name with no value fails the worker. |
| `playwright-retries` | no | `1` | Value passed to `npx playwright test --retries=N`. Set to `0` to disable Playwright-internal retries. Ignored when `framework: cypress` (Cypress retries are configured project-side via `cypress.config.ts`'s `retries` field). |

## Why `gh-job-name`

`GITHUB_JOB` carries the workflow-file job key, not the matrix-rendered name. The orchestrator keys leases on the unique numeric `gh_job_id`, so the action resolves it by matching `gh-job-name` against `listJobsForWorkflowRunAttempt`.

## Pinning a version

When using this action from another repository, prefer pinning to a full commit SHA over `@main`:

```yaml
uses: mattermost/mattermost-test-system-io/.github/actions/test-system-io-dispatch-run@<40-char-sha>  # vX.Y.Z
```

`@main` tracks whatever lands on this branch, so a refactor here can change behavior in your CI without warning. Pinning a SHA freezes the action's source until you choose to update; Dependabot's `package-ecosystem: github-actions` opens a PR when a newer version is available — the same flow you'd use for any third-party action.

## Usage

```yaml
# Production (default)
- uses: ./.github/actions/test-system-io-dispatch-run
  with:
    composite-identity: ${{ needs.begin.outputs.composite-identity }}
    repo-dir: ./mattermost
    artifacts-root: ${{ runner.temp }}/test-system-io
    github-token: ${{ secrets.GITHUB_TOKEN }}
    gh-job-name: ${{ matrix.name }}

# Staging — set use-staging: "true"
- uses: ./.github/actions/test-system-io-dispatch-run
  with:
    use-staging: "true"
    composite-identity: ${{ needs.begin.outputs.composite-identity }}
    repo-dir: ./mattermost
    artifacts-root: ${{ runner.temp }}/test-system-io
    github-token: ${{ secrets.GITHUB_TOKEN }}
    gh-job-name: ${{ matrix.name }}
```

## Develop

```sh
npm install
npm run lint     # oxlint
npm run tsc      # type check (no emit)
npm run build    # tsup → dist/index.js (committed)
npm run format   # oxfmt
```

The `dist/` bundle is committed because GitHub Actions executes the artifact directly.
