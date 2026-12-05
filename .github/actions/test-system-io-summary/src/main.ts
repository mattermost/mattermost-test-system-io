/**
 * test-system-io-summary: read /api/v1/orchestration/status and write a
 * Markdown job summary to $GITHUB_STEP_SUMMARY linking to the per-group
 * dashboard page. Per-shard report uploads already happened inside each
 * worker; the report_group auto-finalizes once total_reports_expected
 * uploads have landed (server-side count-based predicate).
 *
 * Exits non-zero when any unit ended in completed_fail or the run did not
 * reach `completed` (unless fail-on-test-failures=false).
 */

import * as fs from "node:fs";
import * as core from "@actions/core";
import { setCommitStatus, type CommitStatusState } from "./commit-status.ts";
import { buildReportURL } from "./report_url.ts";
import { retryFetch } from "./retry-fetch.ts";

export interface CompositeIdentity {
  repository: string;
  commit_sha: string;
  gh_run_id: string;
  gh_run_attempt: string;
  name: string;
  branch?: string;
  gh_pr_number?: number | string;
}

export interface OrchestrationStatus {
  status?: string;
  total_units?: number;
  counts?: {
    completed_pass?: number;
    completed_fail?: number;
    completed_skipped?: number;
    pending?: number;
    leased?: number;
    abandoned?: number;
  };
  // Per-test-case rollup, present once any attempt has reported
  // test_cases. Counts use the same any-passed-AND-any-failed → flaky
  // rule the dashboard's listing rows use, so this matches what the UI
  // shows for a finished run.
  tests?: {
    passed?: number;
    failed?: number;
    flaky?: number;
    skipped?: number;
    total?: number;
  };
  // Wall-clock split between the first-pass dispatch and any retest
  // dispatches. Both ms fields are optional: first_pass_ms is absent
  // until any first attempt reports; retest_ms is absent unless a unit
  // was re-leased after a fail. retest_unit_count is the distinct count
  // of dispatch units that had at least one retest. begin_at /
  // first_test_at are the absolute timestamps used to derive the setup
  // segment (begin → first checkout); first_test_at is absent until any
  // attempt is dispatched.
  durations?: {
    first_pass_ms?: number;
    retest_ms?: number;
    retest_unit_count?: number;
    begin_at?: string;
    first_test_at?: string;
  };
  // Per-unit detail returned alongside the run snapshot. Used here to
  // surface the failed-spec list in the PR comment.
  units?: Array<{
    spec_path?: string;
    state?: string;
    dispatch_seq?: number;
  }>;
}

const PRODUCTION_URL = "https://test-io.test.mattermost.com";
const STAGING_URL = "https://staging-test-io.test.mattermost.com";

export async function run(): Promise<void> {
  const baseURL = resolveBaseURL();
  const audience = core.getInput("oidc-audience") || "mattermost-test-system-io";
  const compositeIdentityRaw = core.getInput("composite-identity", { required: true });
  const framework = core.getInput("framework", { required: true });
  const contextName = core.getInput("commit-status-context", { required: true });
  const failOnTestFailures = core.getInput("fail-on-test-failures") !== "false";
  const failIfNoPassed = core.getInput("fail-if-no-passed").trim().toLowerCase() === "true";

  let compositeIdentity: CompositeIdentity;
  try {
    compositeIdentity = JSON.parse(compositeIdentityRaw) as CompositeIdentity;
  } catch (e) {
    throw new Error(`composite-identity is not valid JSON: ${(e as Error).message}`);
  }
  normalizeCompositeIdentity(compositeIdentity);

  const bearer = await core.getIDToken(audience);
  // Mark the JWT for the runner's output filter so subsequent `core.info`,
  // error messages, or stack traces involving it print as `***`.
  core.setSecret(bearer);

  const params = new URLSearchParams({
    repository: compositeIdentity.repository,
    commit_sha: compositeIdentity.commit_sha,
    gh_run_id: compositeIdentity.gh_run_id,
    name: compositeIdentity.name,
    gh_run_attempt: compositeIdentity.gh_run_attempt,
  });
  const status = await fetchOrchestrationStatus(
    `${baseURL}/api/v1/orchestration/status`,
    params,
    bearer,
  );
  // Whitelist only the fields we render — guards against accidental leakage
  // if the API ever evolves to include sensitive fields (signed URLs, debug
  // tokens, etc.) since this runs in consumer CI logs which are public.
  const counts = status.counts || {};
  core.info(
    `orchestration status: status=${status.status ?? "unknown"} total=${status.total_units ?? "?"} ` +
      `pass=${counts.completed_pass ?? 0} fail=${counts.completed_fail ?? 0} ` +
      `skip=${counts.completed_skipped ?? 0} pending=${counts.pending ?? 0} leased=${counts.leased ?? 0}`,
  );

  const unitPass = status.counts?.completed_pass ?? 0;
  const unitFail = status.counts?.completed_fail ?? 0;
  const unitSkip = status.counts?.completed_skipped ?? 0;
  const totalSpecs = unitPass + unitFail + unitSkip;

  const missedCount = computeMissedCount(status.total_units, totalSpecs);
  // Incomplete if status isn't completed, or units never reported.
  const incomplete = status.status !== "completed" || missedCount > 0;
  const noPassed = failIfNoPassed && unitPass === 0;

  // Headline pass/fail: prefer per-test rollup when present, but fall back to
  // unit counts when completed_fail > 0 and the rollup reports zero failures
  // (Maestro interrupted/parse-fail often uploads empty test_cases → a false
  // "100% passed" while the commit status is correctly red via unitFail).
  const { passed, failed, skipped, flaky } = resolveHeadlineCounts({
    unitPass,
    unitFail,
    unitSkip,
    tests: status.tests,
  });
  const rateDenom = passed + failed;
  const rate = rateDenom > 0 ? (passed * 100) / rateDenom : 0;
  const rateStr = rate === 100 ? "100%" : `${rate.toFixed(1)}%`;
  const commitStatusMessage = buildCommitStatusMessage({
    incomplete,
    rate,
    rateStr,
    passed,
    rateDenom,
    failed,
    totalSpecs,
    missedCount,
  });

  // Dashboard URLs use only the trailing segment of the repository slug
  // ("owner/repo" → "repo") and encode branch slashes as `~`, matching
  // /reports/consolidated and apps/web encodeBranchPathSegment.
  const reportURL = buildReportURL(baseURL, compositeIdentity);

  const summaryPath = process.env.GITHUB_STEP_SUMMARY;
  if (summaryPath) {
    const total = status.total_units ?? "?";
    const lines = [
      `## E2E Test Results — ${framework}`,
      "",
      `**Context:** \`${contextName}\``,
      "",
      `**Run status:** \`${status.status ?? "unknown"}\``,
      "",
      `**Result:** ${commitStatusMessage}`,
      "",
      "| metric | value |",
      "|---|---|",
      `| total units | ${total} |`,
      `| pass | ${counts.completed_pass ?? 0} |`,
      `| fail | ${counts.completed_fail ?? 0} |`,
      `| skipped | ${counts.completed_skipped ?? 0} |`,
      `| pending | ${counts.pending ?? 0} |`,
      `| leased | ${counts.leased ?? 0} |`,
      `| abandoned | ${counts.abandoned ?? 0} |`,
      "",
      `[Open Report Group](${reportURL})`,
      "",
    ];
    fs.appendFileSync(summaryPath, lines.join("\n"));
  }

  // Per-phase durations rendered as `(setup) + first-pass + (retest)`,
  // matching the dashboard. The /status endpoint returns first_pass_ms
  // spanning begin → first-pass end (it includes setup); subtract
  // setupMs to get the pure dispatch duration so the three segments sum
  // to actual elapsed wall-clock without double-counting setup.
  const setupMs = computeSetupMs(status.durations?.begin_at, status.durations?.first_test_at);
  const rawFirstPassMs = status.durations?.first_pass_ms ?? null;
  const firstPassMs =
    rawFirstPassMs != null && setupMs != null
      ? Math.max(0, rawFirstPassMs - setupMs)
      : rawFirstPassMs;
  const retestMs = status.durations?.retest_ms ?? null;
  const retestUnitCount = status.durations?.retest_unit_count ?? 0;
  const durationDisplay = formatDurationSegments(setupMs, firstPassMs, retestMs);

  // Inputs that drive the commit-status description and webhook payload.
  // All optional; missing segments degrade gracefully.
  const imageTag = core.getInput("image-tag");
  const imageAliases = core.getInput("image-aliases");
  const serverImage = core.getInput("server-image") || imageTag;
  const reportType = (core.getInput("report-type") || "PR").toUpperCase();
  const inputPRNumber = core.getInput("pr-number");
  const inputRefBranch = core.getInput("ref-branch");
  const webhookUsername = core.getInput("webhook-username") || "E2E Test";
  const webhookIconURL =
    core.getInput("webhook-icon-url") ||
    "https://mattermost.com/wp-content/uploads/2022/02/icon_WS.png";

  // Effective branch / PR number: explicit input wins, fall back to the
  // composite-identity values so the webhook source line still renders
  // correctly when callers only set composite-identity.
  const effectiveBranch = inputRefBranch || compositeIdentity.branch || "";
  const effectivePRNumber =
    inputPRNumber ||
    (compositeIdentity.gh_pr_number != null ? String(compositeIdentity.gh_pr_number) : "");

  // Final commit-status description: message + duration + image_tag.
  const aliasesSuffix = imageAliases ? ` (${imageAliases})` : "";
  const imageTagSegment = imageTag ? `, image_tag:${imageTag}${aliasesSuffix}` : "";
  const durationSegment = durationDisplay ? `, ${durationDisplay}` : "";
  const commitStatusDescription = `${commitStatusMessage}${durationSegment}${imageTagSegment}`;

  // Incomplete runs stay red even at 100% pass rate.
  const webhookColor = incomplete ? "#F44336" : colorForRate(rate);
  const retestDisplay = retestUnitCount > 0 ? `:repeat: re-run ${retestUnitCount} spec(s)` : "";
  const webhookPayload = renderWebhookPayload({
    username: webhookUsername,
    iconURL: webhookIconURL,
    color: webhookColor,
    contextName,
    reportType,
    repository: compositeIdentity.repository,
    commitSHA: compositeIdentity.commit_sha,
    refBranch: effectiveBranch,
    prNumber: effectivePRNumber,
    serverImage,
    commitStatusMessage,
    retestDisplay,
    setupMs,
    firstPassMs,
    retestMs,
    reportURL,
  });

  core.setOutput("passed", passed);
  core.setOutput("failed", failed);
  core.setOutput("flaky", flaky);
  core.setOutput("skipped", skipped);
  core.setOutput("total_specs", totalSpecs);
  core.setOutput("pass_rate", rateStr);
  core.setOutput("setup_duration_ms", setupMs ?? "");
  core.setOutput("first_pass_duration_ms", firstPassMs ?? "");
  core.setOutput("retest_duration_ms", retestMs ?? "");
  core.setOutput("retest_unit_count", retestUnitCount);
  core.setOutput("webhook_color", webhookColor);
  core.setOutput("commit_status_message", commitStatusMessage);
  core.setOutput("commit_status_description", commitStatusDescription);
  core.setOutput("webhook_payload", webhookPayload);
  core.setOutput("report_url", reportURL);

  // Commit status — best-effort, opt-in. Push the terminal state BEFORE
  // any throw below so a failing run still flips the pending row from
  // the begin action to `failure`/`error` rather than leaving it stuck.
  if (core.getInput("update-commit-status") === "true") {
    await finalizeCommitStatus({
      compositeIdentity,
      contextName,
      incomplete,
      failedUnitCount: unitFail,
      noPassed,
      description: commitStatusDescription,
      targetURL: reportURL,
    });
  }

  // Gate on unitFail (same signal as deriveCommitState), not the headline
  // `failed` count — interrupted units with empty test_cases must still fail CI.
  const failureMessage = buildFailureMessage(
    incomplete,
    status.status,
    missedCount,
    unitFail,
    noPassed,
  );
  if (failureMessage) {
    if (failOnTestFailures) throw new Error(failureMessage);
    core.warning(failureMessage);
  }
}

export interface HeadlineCountsArgs {
  unitPass: number;
  unitFail: number;
  unitSkip: number;
  tests?: {
    passed?: number;
    failed?: number;
    flaky?: number;
    skipped?: number;
    total?: number;
  };
}

export interface HeadlineCounts {
  passed: number;
  failed: number;
  skipped: number;
  flaky: number;
}

/** Pick test-rollup vs unit counts for the commit-status pass-rate headline. */
export function resolveHeadlineCounts(a: HeadlineCountsArgs): HeadlineCounts {
  const t = a.tests;
  const haveTestRollup = !!t && (t.total ?? 0) > 0;
  const testFailed = haveTestRollup ? (t!.failed ?? 0) : 0;
  if (!haveTestRollup || (a.unitFail > 0 && testFailed === 0)) {
    return {
      passed: a.unitPass,
      failed: a.unitFail,
      skipped: a.unitSkip,
      flaky: 0,
    };
  }
  // Flaky tests counted alongside passed in the pass-rate (a
  // flaky-but-eventually-passed test isn't a failure from the
  // commit-status perspective).
  return {
    passed: (t!.passed ?? 0) + (t!.flaky ?? 0),
    failed: testFailed,
    skipped: t!.skipped ?? 0,
    flaky: t!.flaky ?? 0,
  };
}

function resolveBaseURL(): string {
  const useStaging = core.getInput("use-staging").trim().toLowerCase() === "true";
  return useStaging ? STAGING_URL : PRODUCTION_URL;
}

// Units that never reached a terminal outcome (pending/leased/abandoned).
export function computeMissedCount(totalUnits: number | undefined, totalSpecs: number): number {
  return Math.max(0, (totalUnits ?? 0) - totalSpecs);
}

// Fail incomplete runs first, then failed units, then (fail-if-no-passed) a run where no unit
// passed. Null = success.
export function buildFailureMessage(
  incomplete: boolean,
  status: string | undefined,
  missedCount: number,
  failed: number,
  noPassed = false,
): string | null {
  if (incomplete) return `run incomplete: status=${status ?? "unknown"} missed=${missedCount}`;
  if (failed > 0) return `${failed} unit(s) failed`;
  if (noPassed) return "no unit passed (fail-if-no-passed)";
  return null;
}

interface CommitStatusMessageArgs {
  incomplete: boolean;
  rate: number;
  rateStr: string;
  passed: number;
  rateDenom: number;
  failed: number;
  totalSpecs: number;
  missedCount: number;
}

// Pass-rate headline; prefixes a callout when the run is incomplete.
export function buildCommitStatusMessage(args: CommitStatusMessageArgs): string {
  const { incomplete, rate, rateStr, passed, rateDenom, failed, totalSpecs, missedCount } = args;
  const specSuffix = totalSpecs > 0 ? `, ${totalSpecs} specs` : "";
  const missedClause =
    missedCount > 0
      ? `⚠ ${missedCount} spec(s) missed, the rest `
      : incomplete
        ? `⚠ run incomplete, `
        : "";
  return rate === 100
    ? `${missedClause}${rateStr} passed (${passed})${specSuffix}`
    : `${missedClause}${rateStr} passed (${passed}/${rateDenom})${specSuffix}, ${failed} failed`;
}

// fetchOrchestrationStatus calls /api/v1/orchestration/status and returns
// a validated body. Network/transient HTTP failures are retried via the
// shared retryFetch helper; any other failure throws with enough context
// (HTTP status + body excerpt, or raw text for non-JSON) to diagnose
// from the action log instead of bubbling up as `status: undefined`.
async function fetchOrchestrationStatus(
  endpoint: string,
  params: URLSearchParams,
  bearer: string,
): Promise<OrchestrationStatus> {
  const url = `${endpoint}?${params.toString()}`;
  const res = await retryFetch(
    url,
    { headers: { Authorization: `Bearer ${bearer}` } },
    "orchestration/status",
  );
  const text = await res.text();
  if (!res.ok) {
    throw new Error(`orchestration/status ${res.status} ${res.statusText}: ${text.slice(0, 500)}`);
  }
  let parsed: OrchestrationStatus;
  try {
    parsed = JSON.parse(text) as OrchestrationStatus;
  } catch (e) {
    throw new Error(
      `orchestration/status returned non-JSON body: ${(e as Error).message}; raw=${text.slice(0, 500)}`,
    );
  }
  if (typeof parsed.status !== "string" || parsed.status === "") {
    throw new Error(
      `orchestration/status response missing 'status' field; raw=${text.slice(0, 500)}`,
    );
  }
  return parsed;
}

// formatDuration renders a millisecond count, dropping zero components:
// `5m 30s`, `5m` (exact minute), `30s` (sub-minute). Returns null when
// the value rounds to zero so the caller can omit the chip entirely
// instead of rendering a stray `0s` next to real durations.
export function formatDuration(ms: number): string | null {
  const total = Math.max(0, Math.floor(ms / 1000));
  const m = Math.floor(total / 60);
  const s = total % 60;
  if (m === 0 && s === 0) return null;
  if (m === 0) return `${s}s`;
  if (s === 0) return `${m}m`;
  return `${m}m ${s}s`;
}

// computeSetupMs derives the begin → first-checkout segment from the
// absolute timestamps the /status endpoint surfaces. Returns null when
// either timestamp is missing or unparseable so the caller can suppress
// the setup chip.
export function computeSetupMs(beginAt?: string, firstTestAt?: string): number | null {
  if (!beginAt || !firstTestAt) return null;
  const begin = Date.parse(beginAt);
  const first = Date.parse(firstTestAt);
  if (!Number.isFinite(begin) || !Number.isFinite(first)) return null;
  return Math.max(0, first - begin);
}

// formatDurationSegments renders the per-phase duration chip:
// `(6m 43s setup) + 10m 46s + 2m 15s (retest)`. Each segment is dropped
// when its ms is null or rounds to zero, so a fresh run with no first
// attempt yet returns an empty string and the caller omits the
// `duration: ...` suffix entirely.
export function formatDurationSegments(
  setupMs: number | null,
  firstPassMs: number | null,
  retestMs: number | null,
): string {
  const parts: string[] = [];
  if (setupMs != null) {
    const d = formatDuration(setupMs);
    if (d) parts.push(`(${d} setup)`);
  }
  if (firstPassMs != null) {
    const d = formatDuration(firstPassMs);
    if (d) parts.push(d);
  }
  if (retestMs != null) {
    const d = formatDuration(retestMs);
    if (d) parts.push(`${d} (retest)`);
  }
  return parts.join(" + ");
}

// Attachment color bands keyed on pass-rate.
export function colorForRate(rate: number): string {
  if (rate === 100) return "#43A047";
  if (rate >= 99) return "#FFEB3B";
  if (rate >= 98) return "#FF9800";
  return "#F44336";
}

export interface WebhookFields {
  username: string;
  iconURL: string;
  color: string;
  contextName: string;
  reportType: string;
  repository: string;
  commitSHA: string;
  refBranch: string;
  prNumber: string;
  serverImage: string;
  commitStatusMessage: string;
  retestDisplay: string;
  setupMs: number | null;
  firstPassMs: number | null;
  retestMs: number | null;
  reportURL: string;
}

interface FinalizeCommitStatusArgs {
  compositeIdentity: CompositeIdentity;
  contextName: string;
  incomplete: boolean;
  failedUnitCount: number;
  noPassed: boolean;
  description: string;
  targetURL: string;
}

// success = complete + no fails; failure = complete + fails, or complete with no unit passed
// under fail-if-no-passed; error = incomplete.
export function deriveCommitState(
  incomplete: boolean,
  failedUnitCount: number,
  noPassed = false,
): CommitStatusState {
  if (incomplete) return "error";
  return failedUnitCount > 0 || noPassed ? "failure" : "success";
}

// finalizeCommitStatus flips the `pending` row the begin action
// pushed to a terminal state on the same commit + context, with the
// `target_url` still pointing at the Test System IO report page.
async function finalizeCommitStatus(a: FinalizeCommitStatusArgs): Promise<void> {
  const c = a.compositeIdentity;
  const [owner, repo] = (c.repository || "").split("/");
  if (!owner || !repo || !c.commit_sha) {
    core.warning("update-commit-status: missing repository or commit_sha; skipping.");
    return;
  }
  if (!a.contextName) {
    core.warning("update-commit-status is true but commit-status-context is empty; skipping.");
    return;
  }
  const state = deriveCommitState(a.incomplete, a.failedUnitCount, a.noPassed);
  await setCommitStatus({
    token: core.getInput("github-token"),
    owner,
    repo,
    sha: c.commit_sha,
    state,
    context: a.contextName,
    description: a.description,
    targetURL: a.targetURL,
  });
}

// LONG_RUN_THRESHOLD_MS — total wall-clock at which the webhook prefixes
// the duration line with :warning: so a reader can spot a slow run
// without scanning the numbers.
const LONG_RUN_THRESHOLD_MS = 15 * 60 * 1000;

// renderWebhookPayload builds the Mattermost-style webhook JSON body.
// Title is the caller-supplied commit-status-context (same one shown
// in the GitHub commit-status row); duration line uses the
// `(setup) + first + (retest)` shape that matches the dashboard.
export function renderWebhookPayload(f: WebhookFields): string {
  const title = `**Results - ${f.contextName}**`;

  // Source line: PR runs link the PR; everything else (MASTER, RELEASE,
  // RELEASE_CUT) links the commit + branch. RELEASE_CUT uses the
  // github_round icon to signal a tagged cut, MASTER/RELEASE use the
  // git_merge icon for an integration build.
  const commitShort = f.commitSHA ? f.commitSHA.slice(0, 7) : "";
  const commitURL = `https://github.com/${f.repository}/commit/${f.commitSHA}`;
  let sourceLine: string;
  if (f.reportType === "RELEASE_CUT") {
    sourceLine = `:github_round: [${commitShort}](${commitURL}) on \`${f.refBranch}\``;
  } else if (f.reportType === "MASTER" || f.reportType === "RELEASE") {
    sourceLine = `:git_merge: [${commitShort}](${commitURL}) on \`${f.refBranch}\``;
  } else {
    const repoTrailing = f.repository.split("/").pop() || f.repository;
    sourceLine = `:open-pull-request: [${repoTrailing}-pr-${f.prNumber}](https://github.com/${f.repository}/pull/${f.prNumber})`;
  }

  const retestPart = f.retestDisplay ? ` | ${f.retestDisplay}` : "";
  const dockerLine = f.serverImage ? `\n:docker: \`${f.serverImage}\`` : "";
  const durationSegments = formatDurationSegments(f.setupMs, f.firstPassMs, f.retestMs);
  const totalMs = (f.setupMs ?? 0) + (f.firstPassMs ?? 0) + (f.retestMs ?? 0);
  const longRunBadge = totalMs > LONG_RUN_THRESHOLD_MS ? ":warning: " : "";
  const durationLine = durationSegments ? `\n${longRunBadge}${durationSegments}` : "";
  const text = `${title}\n\n${sourceLine}${dockerLine}\n${f.commitStatusMessage}${retestPart} | [full report](${f.reportURL})${durationLine}`;

  return JSON.stringify({
    username: f.username,
    icon_url: f.iconURL,
    attachments: [{ color: f.color, text }],
  });
}

// normalizeCompositeIdentity coerces gh_pr_number to a number when it
// arrived as a string. Shell-built composite-identity payloads (jq
// `--arg pr "${PR_NUMBER}"`) emit it as a string, but the server's
// identityFields.GHPRNumber is *int and json.Decode rejects the string
// form. Normalizing once here keeps every downstream payload accepted.
export function normalizeCompositeIdentity(c: CompositeIdentity): void {
  if (typeof c.gh_pr_number === "string") {
    const n = Number.parseInt(c.gh_pr_number, 10);
    if (Number.isFinite(n)) {
      c.gh_pr_number = n;
    } else {
      delete c.gh_pr_number;
    }
  }
}
