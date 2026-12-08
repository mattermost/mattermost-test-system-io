/**
 * Drain this matrix entry's slice of the orchestration queue. For each
 * leased spec, dispatch Playwright via runUnit (archives per-iteration
 * results), then call /orchestration/complete. At queue-empty, upload
 * the worker's accumulated artifacts as one shard report. A worker that
 * never leased a unit records a no-work exit instead (see no_work.ts).
 *
 * Identity comes from `composite-identity` + the resolved gh_job_id (looked
 * up via the GitHub API from `gh-job-name`). The orchestrator finds the
 * worker's lease by (run, gh_job_id) — workers never see a lease_id.
 */

import * as fs from "node:fs";
import * as path from "node:path";
import * as core from "@actions/core";
import * as github from "@actions/github";
import { fetchWithAuthRetry, getBearer } from "./auth";
import { postCompletion, warnSuperseded } from "./completion";
import { resolveRegisterContext, stripBlankRunContext } from "./context";
import { runUnit as runPlaywrightUnit } from "./playwright";
import { runUnit as runCypressUnit } from "./cypress";
import { runUnit as runDetoxUnit } from "./detox";
import {
  runUnit as runMaestroUnit,
  maestroFlowName,
  parseMaestroEnv,
  parseMaestroEnvFile,
} from "./maestro";
import { screenshotContentType } from "./mime";
import {
  deadlineAtFrom,
  deadlineReached,
  parseDeadlineMinutes,
  specTimeoutMs,
  unitsLeftOf,
} from "./deadline";
import {
  applyPostHookFailure,
  preHookFailedLease,
  runUnitHook,
  worstStatus,
  type HookFailure,
} from "./hooks";
import { ranNoWork, recordNoWork } from "./no_work";
import { redactionNeedles, redactText, redactUnit, resolveRedactValues } from "./redact";
import { uniqueName } from "./shard";
import { LEASE_DEADLINE_MESSAGE } from "./spawn";
import { LEASE_TIMEOUT_LABEL, leaseEndsAt, withinLease, type LeaseBudget } from "./lease";
import { uploadShard, type UploadConfig } from "./upload";
import {
  activeLeaseWaitMs,
  clampToDeadline,
  isRetryableServerStatus,
  serverErrorRetryBudget,
  serverErrorRetryDelay,
  shouldLogActiveLeaseWait,
} from "./retry";
import type {
  CheckoutResponseBody,
  CompleteResponseBody,
  CompositeIdentity,
  DbPoolStats,
  InvocationRecord,
  QueueCounts,
  SpecResult,
  WorkerCounts,
} from "./types";

const PRODUCTION_URL = "https://test-io.test.mattermost.com";
const STAGING_URL = "https://staging-test-io.test.mattermost.com";
const MAX_CHECKOUT_BATCH_SIZE = 64;

/**
 * Entry point: leases spec units from the lane's orchestration run until the queue is empty or the
 * worker deadline passes, runs each with the framework's runner, and reports every lease's results.
 */
export async function run(): Promise<void> {
  const baseURL = resolveBaseURL();
  const audience = core.getInput("oidc-audience") || "mattermost-test-system-io";
  const compositeIdentityRaw = core.getInput("composite-identity", { required: true });
  const repoDir = core.getInput("repo-dir", { required: true });
  // Absolute, so TSIO_UNIT_OUTPUT_DIR names the same dir to a hook running from repo-dir.
  const artifactsRoot = path.resolve(core.getInput("artifacts-root", { required: true }));
  const githubToken = core.getInput("github-token", { required: true });
  // Mark the input value for the runner's output filter so it prints as
  // `***` even if a caller passed a non-GITHUB_TOKEN PAT (which the runner
  // wouldn't auto-mask on its own).
  core.setSecret(githubToken);
  const ghJobName = core.getInput("gh-job-name", { required: true });
  const framework = (core.getInput("framework") || "playwright").trim().toLowerCase();
  if (
    framework !== "playwright" &&
    framework !== "cypress" &&
    framework !== "detox" &&
    framework !== "maestro"
  ) {
    throw new Error(
      `framework must be "playwright", "cypress", "detox", or "maestro", got "${framework}"`,
    );
  }
  const playwrightRetries = intInput("playwright-retries", 1);
  const playwrightProject = core.getInput("playwright-project") || "chrome";
  const playwrightDirInput = core.getInput("playwright-dir") || "e2e-tests/playwright";
  const resultsDirInput = core.getInput("results-dir") || "results";
  const cypressDirInput = core.getInput("cypress-dir") || "e2e-tests/cypress";
  const detoxDirInput = core.getInput("detox-dir") || "detox";
  const detoxConfig = core.getInput("detox-config") || "ios.sim.debug";
  const batchSize = intInput("batch-size", 1);
  if (batchSize < 1) {
    throw new Error(`batch-size must be >= 1, got ${batchSize}`);
  }
  if (framework === "maestro" && batchSize > 1) {
    core.warning(`batch-size=${batchSize} ignored for maestro; checkout uses batch_size=1`);
  }
  // detox-max-workers is Detox-only (action.yml); ignore for other frameworks
  // so a stale/invalid value cannot fail Playwright/Cypress/Maestro runs.
  let detoxMaxWorkers = 1;
  if (framework === "detox") {
    detoxMaxWorkers = intInput("detox-max-workers", 1);
    if (detoxMaxWorkers < 1) {
      throw new Error(`detox-max-workers must be >= 1, got ${detoxMaxWorkers}`);
    }
  }
  const maestroDirInput = core.getInput("maestro-dir") || "detox/maestro";
  const maestroDevice = core.getInput("maestro-device");
  const maestroPlatform = core.getInput("maestro-platform");
  // maestro-env lines override the same key from maestro-env-file.
  const maestroEnvFile = core.getInput("maestro-env-file").trim();
  const maestroEnv =
    framework === "maestro"
      ? {
          ...(maestroEnvFile ? readMaestroEnvFile(path.resolve(repoDir, maestroEnvFile)) : {}),
          ...parseMaestroEnv(core.getInput("maestro-env")),
        }
      : {};
  // Default 9m — keep below begin's lease-timeout-ms default (10m).
  const maestroTimeoutMs = intInput("maestro-timeout-ms", 540_000);
  if (maestroTimeoutMs <= 0) {
    throw new Error(`maestro-timeout-ms must be > 0, got ${maestroTimeoutMs}`);
  }
  const redactValues = resolveRedactValues(
    core.getInput("redact-values"),
    core.getInput("redact-env-keys"),
    maestroEnv,
  );
  for (const v of redactValues) core.setSecret(v);
  const redactNeedles = redactionNeedles(redactValues);
  const preUnitCommand = core.getInput("pre-unit-command").trim();
  const postUnitCommand = core.getInput("post-unit-command").trim();
  const unitHookTimeoutMs = intInput("unit-hook-timeout-ms", 120_000);
  if (unitHookTimeoutMs <= 0) {
    throw new Error(`unit-hook-timeout-ms must be > 0, got ${unitHookTimeoutMs}`);
  }
  // 0 disables the cap; see drain()'s idlePolls.
  const maxIdlePolls = intInput("max-idle-polls", 5);
  // Longer than the server's retry_after_ms ceiling (~7s); see drain().
  const postFailureDelayMs = intInput("post-failure-delay-ms", 10000);
  // Worker deadline (empty = off). Measured from this run() call, which is
  // inside the step's timeout-minutes window.
  const deadlineMinutes = parseDeadlineMinutes(core.getInput("deadline-minutes"));
  const deadlineAt = deadlineAtFrom(Date.now(), deadlineMinutes);
  const platformInput = core.getInput("platform");

  let compositeIdentity: CompositeIdentity;
  try {
    compositeIdentity = JSON.parse(compositeIdentityRaw) as CompositeIdentity;
  } catch (e) {
    throw new Error(`composite-identity is not valid JSON: ${(e as Error).message}`);
  }
  normalizeCompositeIdentity(compositeIdentity);
  const runContext = resolveRegisterContext(
    {
      platform: platformInput,
      framework,
      maestroPlatform,
      detoxConfig,
    },
    compositeIdentity,
  );

  // resolved.name is the GitHub Jobs API's composed display name (may
  // differ from ghJobName for nested workflow_call chains) — persist it,
  // not the raw input.
  const resolved = await resolveJobId(githubToken, ghJobName);
  const ghJobId = resolved.id;
  const resolvedJobName = resolved.name;
  core.info(`resolved gh_job_id=${ghJobId} gh_job_name=${resolvedJobName} (input=${ghJobName})`);

  const playwrightDir = path.resolve(repoDir, playwrightDirInput);
  const resultsDir = path.resolve(playwrightDir, resultsDirInput);
  const cypressDir = path.resolve(repoDir, cypressDirInput);
  const detoxDir = path.resolve(repoDir, detoxDirInput);
  const maestroDir = path.resolve(repoDir, maestroDirInput);
  const workerArtifacts = path.join(artifactsRoot, ghJobId);
  fs.mkdirSync(workerArtifacts, { recursive: true });

  const invocations: InvocationRecord[] = [];
  let iterationSeq = 0;

  // Drain → uploadShard runs in a finally-style block so accumulated artifacts
  // upload to Test System IO even when the drain loop crashes mid-run (lease 401,
  // network drop, etc.). Otherwise everything ran so far is lost from the dashboard.
  let drainErr: Error | undefined;
  let leasesHeld = 0;
  try {
    leasesHeld = await drain({
      baseURL,
      audience,
      compositeIdentity,
      ghJobId,
      ghJobName: resolvedJobName,
      framework,
      playwrightDir,
      resultsDir,
      cypressDir,
      detoxDir,
      detoxConfig,
      detoxMaxWorkers,
      batchSize,
      maestroDir,
      maestroDevice,
      maestroPlatform,
      maestroEnv,
      maestroTimeoutMs,
      workerArtifacts,
      repoDir: path.resolve(repoDir),
      preUnitCommand,
      postUnitCommand,
      unitHookTimeoutMs,
      redactNeedles,
      playwrightRetries,
      playwrightProject,
      maxIdlePolls,
      postFailureDelayMs,
      deadlineAt,
      deadlineMinutes,
      invocations,
      nextIterationSeq: () => iterationSeq++,
    });
  } catch (err) {
    drainErr = err instanceof Error ? err : new Error(String(err));
    core.error(`drain loop failed: ${drainErr.message}`);
  }

  if (invocations.length > 0) {
    const uploadCfg: UploadConfig = {
      baseURL,
      audience,
      ghJobId,
      ghJobName: resolvedJobName,
      framework,
      compositeIdentity,
      runContext,
      redactNeedles,
    };
    try {
      await uploadShard(uploadCfg, invocations);
    } catch (err) {
      const e = err instanceof Error ? err : new Error(String(err));
      core.error(`uploadShard failed: ${e.message}`);
      if (!drainErr) drainErr = e;
    }
  } else if (ranNoWork(leasesHeld, drainErr)) {
    await recordNoWork(
      (urlPath, body) => postJSON({ baseURL, audience, deadlineAt }, urlPath, body),
      {
        ...(compositeIdentity as unknown as Record<string, unknown>),
        gh_job_name: resolvedJobName,
        gh_job_id: ghJobId,
      },
    );
  }

  if (drainErr) throw drainErr;
}

/**
 * Renders the optional counts/db_pool/workers fields (present on both
 * /checkout and /complete) as a compact log suffix. All best-effort —
 * degrades to "" if absent.
 */
function formatDiagnostics(body: {
  counts?: QueueCounts;
  db_pool?: DbPoolStats;
  workers?: WorkerCounts;
}): string {
  const parts: string[] = [];
  const c = body.counts;
  if (c) {
    parts.push(
      `queue: pending=${c.pending} leased=${c.leased} pass=${c.completed_pass} ` +
        `fail=${c.completed_fail} skip=${c.completed_skipped} retest_eligible=${c.retest_eligible} ` +
        `total=${c.total}`,
    );
  }
  const w = body.workers;
  if (w) {
    parts.push(`workers: active=${w.active} seen_total=${w.seen_total}`);
  }
  const p = body.db_pool;
  if (p) {
    parts.push(
      `db_pool: acquired=${p.acquired_conns} idle=${p.idle_conns} total=${p.total_conns}/${p.max_conns} ` +
        `empty_acquires=${p.empty_acquire_count}`,
    );
  }
  return parts.length > 0 ? ` [${parts.join(" | ")}]` : "";
}

interface DrainConfig {
  baseURL: string;
  audience: string;
  compositeIdentity: CompositeIdentity;
  ghJobId: string;
  ghJobName: string;
  framework: string;
  playwrightDir: string;
  resultsDir: string;
  cypressDir: string;
  detoxDir: string;
  detoxConfig: string;
  detoxMaxWorkers: number;
  batchSize: number;
  maestroDir: string;
  maestroDevice: string;
  maestroPlatform: string;
  maestroEnv: Record<string, string>;
  maestroTimeoutMs: number;
  workerArtifacts: string;
  // cwd of the unit hooks.
  repoDir: string;
  // Empty = no hook.
  preUnitCommand: string;
  postUnitCommand: string;
  unitHookTimeoutMs: number;
  // Empty = nothing to redact. See redact.ts.
  redactNeedles: string[];
  playwrightRetries: number;
  playwrightProject: string;
  // 0 disables the cap. See idlePolls in drain().
  maxIdlePolls: number;
  // Extra sleep after reporting a retest-eligible failure, before this
  // worker's next /checkout.
  postFailureDelayMs: number;
  // Absolute epoch ms; null = no deadline. See deadline.ts.
  deadlineAt: number | null;
  deadlineMinutes: number | null;
  invocations: InvocationRecord[];
  nextIterationSeq: () => number;
}

/**
 * Returns how many leases this worker held; 0 means it ran nothing.
 */
async function drain(cfg: DrainConfig): Promise<number> {
  let leasesHeld = 0;
  // Consecutive empty-poll count; reset to 0 whenever a unit is leased.
  let idlePolls = 0;
  // Units not yet done by any worker, from the latest counts snapshot. Only
  // used for the deadline log line.
  let unitsLeft: number | null = null;
  // Consecutive WORKER_HAS_ACTIVE_LEASE responses; reset on any other checkout answer.
  let activeLeaseWaits = 0;
  while (true) {
    if (deadlineReached(cfg.deadlineAt, Date.now())) {
      core.warning(
        `deadline reached after ${cfg.deadlineMinutes} min; stopped leasing; ` +
          `${unitsLeft ?? "unknown"} units left for other workers`,
      );
      break;
    }
    // Maestro runs one flow per invocation (runMaestroUnit only executes
    // specPaths[0]); never lease more than one unit for that framework.
    const checkoutBatchSize =
      cfg.framework === "maestro" ? 1 : Math.min(cfg.batchSize, MAX_CHECKOUT_BATCH_SIZE);
    // Checkout retries stop at the deadline: no new work starts after it.
    const checkout = await postJSON<CheckoutResponseBody>(
      cfg,
      "/api/v1/orchestration/checkout",
      {
        ...(cfg.compositeIdentity as unknown as Record<string, unknown>),
        gh_job_name: cfg.ghJobName,
        gh_job_id: cfg.ghJobId,
        batch_size: checkoutBatchSize,
      },
      { stopAtDeadline: true },
    );
    // After the deadline only an empty 200 stops cleanly. A lease that arrives late is still run and
    // reported, like one taken just before it (Playwright and Cypress stop at the deadline kill), so
    // this worker's report still counts; any other answer goes through the handling below.
    const emptyCheckout = checkout.status === 200 && (checkout.body?.units?.length ?? 0) === 0;
    if (emptyCheckout && deadlineReached(cfg.deadlineAt, Date.now())) {
      core.warning("deadline reached during checkout; stopped leasing");
      break;
    }

    // The Test System IO Error envelope uses `{error, message}` — the Go `Code`
    // field is JSON-tagged as "error". Match on `body.error`, not `body.code`.
    // Older servers answer 409 while a lease is still recorded (e.g. a checkout whose response was
    // lost); newer ones hand the same lease back. Back off so waiting workers don't load the server.
    if (checkout.status === 409 && checkout.body?.error === "WORKER_HAS_ACTIVE_LEASE") {
      const waitMs = clampToDeadline(
        activeLeaseWaitMs(activeLeaseWaits),
        Date.now(),
        cfg.deadlineAt,
      );
      if (shouldLogActiveLeaseWait(activeLeaseWaits)) {
        core.info(
          `active lease still recorded; waiting ${waitMs}ms (wait ${activeLeaseWaits + 1})`,
        );
      }
      activeLeaseWaits += 1;
      await sleep(waitMs);
      continue;
    }
    activeLeaseWaits = 0;
    if (checkout.status === 409 && checkout.body?.error === "RUN_NOT_IN_PROGRESS") {
      core.info("run no longer in_progress; exiting");
      break;
    }
    if (checkout.status !== 200) {
      throw new Error(`checkout failed: ${checkout.status} ${JSON.stringify(checkout.body)}`);
    }

    const body = checkout.body!;
    const diag = formatDiagnostics(body);
    if (body.counts) unitsLeft = unitsLeftOf(body.counts);
    if (body.queue_empty) {
      const retryAfterMs = Number(body.retry_after_ms);
      if (Number.isFinite(retryAfterMs) && retryAfterMs > 0) {
        idlePolls += 1;
        if (cfg.maxIdlePolls > 0 && idlePolls >= cfg.maxIdlePolls) {
          // Self-imposed: server would still have us poll, but we've waited
          // long enough. Other active workers can cover what remains.
          core.info(
            `queue empty after ${leasesHeld} unit(s); giving up after ${idlePolls} consecutive idle poll(s) ` +
              `(max-idle-polls=${cfg.maxIdlePolls})${diag}`,
          );
          break;
        }
        core.info(
          `queue empty; sleeping ${retryAfterMs}ms before re-polling ` +
            `(idle poll ${idlePolls}${cfg.maxIdlePolls > 0 ? `/${cfg.maxIdlePolls}` : ""})${diag}`,
        );
        await sleep(retryAfterMs);
        continue;
      }
      core.info(`queue empty after ${leasesHeld} unit(s); exiting cleanly${diag}`);
      break;
    }

    leasesHeld += 1;
    idlePolls = 0; // got real work; no longer in an idle stretch
    const isRetest = !!body.is_retest;
    const specPaths = (body.units || []).map((u) => u.spec_path);
    // Prefix with dispatch_seq (the run's FIFO order key) for log visibility.
    const specLabels = (body.units || []).map((u) => `${u.dispatch_seq} ${u.spec_path}`);
    core.info(`leased (${isRetest ? "retest" : "fresh"}): ${specLabels.join(", ")}${diag}`);

    const iterationSeq = cfg.nextIterationSeq();
    // Only a unit with hooks is held to its lease, so a run without them is timed as before.
    const leaseEnd =
      cfg.preUnitCommand || cfg.postUnitCommand
        ? leaseEndsAt(body.deadline, checkout.serverDate ?? null, checkout.sentAt ?? Date.now())
        : null;
    const postReserveMs = cfg.postUnitCommand ? cfg.unitHookTimeoutMs : 0;
    const hookCtx = {
      framework: cfg.framework,
      specPaths,
      outputDir: path.join(cfg.workerArtifacts, `iter-${iterationSeq}`),
      isRetest,
      cwd: cfg.repoDir,
    };
    if (leaseEnd !== null && leaseEnd - Date.now() <= postReserveMs) {
      core.warning(
        `the unit's lease (lease-timeout-ms) ends within unit-hook-timeout-ms of checkout; ` +
          `the post hook gets what is left and the unit does not run (${specPaths.join(", ")})`,
      );
    }
    let preFailure: HookFailure | null = null;
    if (cfg.preUnitCommand) {
      fs.mkdirSync(hookCtx.outputDir, { recursive: true });
      const budget = withinLease(cfg.unitHookTimeoutMs, leaseEnd, Date.now(), postReserveMs);
      preFailure = await runUnitHook("pre-unit-command", cfg.preUnitCommand, {
        ...hookCtx,
        ...hookTimeout(budget),
      });
    }
    const unitInvocationsFrom = cfg.invocations.length;
    let results: SpecResult[];
    let attachScreenshots = async () => {};
    if (preFailure) {
      const lease = preHookFailedLease({
        framework: cfg.framework,
        iterDir: hookCtx.outputDir,
        specPaths,
        failure: preFailure,
        at: Date.now(),
        needles: cfg.redactNeedles,
        maestroFlowName: (spec) =>
          maestroFlowName(readFileOrNull(path.join(cfg.maestroDir, spec)), spec),
      });
      if (lease.invocation) cfg.invocations.push(lease.invocation);
      results = lease.results;
    } else {
      ({ results, attachScreenshots } = await runLease(cfg, iterationSeq, specPaths, {
        leaseEnd,
        reserveMs: postReserveMs,
      }));
    }
    // Runs even when the pre hook failed, so it can undo whatever that got partway through.
    if (cfg.postUnitCommand) {
      fs.mkdirSync(hookCtx.outputDir, { recursive: true });
      const budget = withinLease(cfg.unitHookTimeoutMs, leaseEnd, Date.now());
      const postCtx = { ...hookCtx, ...hookTimeout(budget) };
      const postFailure = await runUnitHook("post-unit-command", cfg.postUnitCommand, postCtx, {
        TSIO_UNIT_STATUS: worstStatus(results),
        TSIO_UNIT_PRE_FAILED: String(preFailure !== null),
      });
      if (postFailure) applyPostHookFailure(results, postFailure);
    }
    try {
      await attachScreenshots();
    } catch (err) {
      core.warning(
        redactText(`screenshot attach failed: ${(err as Error).message}`, cfg.redactNeedles),
      );
    }
    if (cfg.redactNeedles.length > 0) {
      redactUnit({
        outputDir: hookCtx.outputDir,
        results,
        needles: cfg.redactNeedles,
        invocations: cfg.invocations,
        unitInvocationsFrom,
      });
    }

    const completeRes = await postCompletion(
      (body) => postJSON<CompleteResponseBody>(cfg, "/api/v1/orchestration/complete", body),
      {
        ...cfg.compositeIdentity,
        gh_job_name: cfg.ghJobName,
        gh_job_id: cfg.ghJobId,
        results,
      },
      core.warning,
    );
    if (completeRes.status !== 200) {
      throw new Error(`complete failed: ${completeRes.status} ${JSON.stringify(completeRes.body)}`);
    }
    warnSuperseded(completeRes.body?.superseded_unit_ids, core.warning);
    const transitions = (completeRes.body?.unit_states_changed || [])
      .map((c) => c.new_state)
      .join(",");
    core.info(
      `reported (${results.map((r) => r.status).join(",")}) → ${transitions || "(no transition)"}` +
        formatDiagnostics(completeRes.body || {}),
    );

    // Client-side only: delay this worker's next /checkout so another
    // worker's poll gets a chance at the retest first. Only once pending
    // fresh units are 0, since the server gates all retest dispatch on that.
    if (completeRes.body?.counts) unitsLeft = unitsLeftOf(completeRes.body.counts);
    const pendingElsewhere = completeRes.body?.counts?.pending;
    if (
      results.some((r) => RETEST_ELIGIBLE_STATUSES.has(r.status)) &&
      pendingElsewhere === 0 &&
      !deadlineReached(cfg.deadlineAt, Date.now())
    ) {
      core.info(
        `failed result reported; waiting ${cfg.postFailureDelayMs}ms before next checkout ` +
          "so another worker's poll can pick up the retest",
      );
      await sleep(cfg.postFailureDelayMs);
    }
  }
  return leasesHeld;
}

/**
 * Runs one lease's specs with the framework's runner and archives the invocation. Its screenshots are
 * matched to test cases but not uploaded: attachScreenshots does that, after post-unit-command, so
 * upload time never comes out of the post hook's reserve. A runner that throws makes every spec of
 * the lease failed with the error.
 */
async function runLease(
  cfg: DrainConfig,
  iterationSeq: number,
  specPaths: string[],
  lease: { leaseEnd: number | null; reserveMs: number },
): Promise<{ results: SpecResult[]; attachScreenshots: () => Promise<void> }> {
  let results: SpecResult[];
  let attachScreenshots = async () => {};
  const now = Date.now();
  // Playwright and Cypress already stop at the worker deadline; the lease can only bring that forward.
  const killTimer = withinLease(
    specTimeoutMs(cfg.deadlineAt, now) ?? Infinity,
    lease.leaseEnd,
    now,
    lease.reserveMs,
  );
  const specKill = {
    timeoutMs: Number.isFinite(killTimer.timeoutMs) ? killTimer.timeoutMs : undefined,
    timeoutMessage: killTimer.byLease ? LEASE_DEADLINE_MESSAGE : undefined,
  };
  const maestroKill = withinLease(cfg.maestroTimeoutMs, lease.leaseEnd, now, lease.reserveMs);
  // The lease's upload names per spec: Test System IO keys its screenshots by lease, spec and name.
  const shotCfg: ScreenshotUploadConfig = {
    ...cfg,
    screenshotNames: new Map<string, Set<string>>(),
    uploadsEndAt: lease.leaseEnd,
  };
  try {
    if (cfg.framework === "cypress") {
      const out = await runCypressUnit(
        {
          cypressDir: cfg.cypressDir,
          resultsDir: cfg.resultsDir,
          workerArtifacts: cfg.workerArtifacts,
          ...specKill,
        },
        iterationSeq,
        specPaths,
      );
      cfg.invocations.push(out.invocation);
      results = out.results;
      // Cypress only writes a bare (title-derived) filename to disk, with
      // no link back to the test that produced it, so failure screenshots
      // have to be matched by filename and uploaded out-of-band before
      // /complete sees them.
      attachScreenshots = () =>
        attachCypressScreenshots(shotCfg, out.results, out.screenshotsBySpec);
    } else if (cfg.framework === "detox") {
      const out = runDetoxUnit(
        {
          detoxDir: cfg.detoxDir,
          detoxConfig: cfg.detoxConfig,
          workerArtifacts: cfg.workerArtifacts,
          maxWorkers: cfg.detoxMaxWorkers,
        },
        iterationSeq,
        specPaths,
      );
      cfg.invocations.push(out.invocation);
      results = out.results;
      // Detox screenshots live under a folder named after the test's
      // fullName, so match on that instead of a filename substring.
      attachScreenshots = () => attachDetoxScreenshots(shotCfg, out.results, out.screenshotsBySpec);
    } else if (cfg.framework === "maestro") {
      const out = await runMaestroUnit(
        {
          maestroDir: cfg.maestroDir,
          maestroDevice: cfg.maestroDevice,
          maestroPlatform: cfg.maestroPlatform,
          maestroEnv: cfg.maestroEnv,
          maestroTimeoutMs: maestroKill.timeoutMs,
          timeoutLabel: maestroKill.byLease ? LEASE_TIMEOUT_LABEL : undefined,
          workerArtifacts: cfg.workerArtifacts,
        },
        iterationSeq,
        specPaths,
      );
      cfg.invocations.push(out.invocation);
      results = out.results;
      // batch_size is always 1 for Maestro, so every screenshot belongs to
      // the single spec/test_case this invocation ran — no matching needed.
      attachScreenshots = () =>
        attachMaestroScreenshots(shotCfg, out.results, out.screenshotsBySpec);
    } else {
      const out = await runPlaywrightUnit(
        {
          playwrightDir: cfg.playwrightDir,
          resultsDir: cfg.resultsDir,
          workerArtifacts: cfg.workerArtifacts,
          playwrightRetries: cfg.playwrightRetries,
          playwrightProject: cfg.playwrightProject,
          ...specKill,
        },
        iterationSeq,
        specPaths,
      );
      cfg.invocations.push(out.invocation);
      results = out.results;
      // Playwright's JSON reporter links each screenshot directly to the
      // test result that produced it, so no filename matching is needed —
      // just upload and attach to the (spec_path, ordinal) it names.
      attachScreenshots = () => attachPlaywrightScreenshots(shotCfg, out.results, out.screenshots);
    }
  } catch (err) {
    const e = err instanceof Error ? err : new Error(String(err));
    core.error(`dispatch error: ${e.message}`);
    results = specPaths.map((spec_path) => ({
      spec_path,
      status: "failed",
      actual_duration_ms: 0,
      test_cases: [],
      error_message: `worker dispatch failure: ${e.message}`,
    }));
    attachScreenshots = async () => {};
  }
  return { results, attachScreenshots };
}

/** A hook's kill timer from its lease budget. */
function hookTimeout(budget: LeaseBudget): { timeoutMs: number; timeoutLabel?: string } {
  return budget.byLease
    ? { timeoutMs: budget.timeoutMs, timeoutLabel: LEASE_TIMEOUT_LABEL }
    : { timeoutMs: budget.timeoutMs };
}

// Statuses the server's mapStatusesToUnitState (complete.go) treats as a
// unit failure — any of these makes the unit retest-eligible.
const RETEST_ELIGIBLE_STATUSES: ReadonlySet<string> = new Set([
  "failed",
  "timedOut",
  "interrupted",
]);

/**
 * Resolve the runner's gh_job_id from the workflow's rendered job name.
 *
 * GH Actions' GITHUB_JOB env var carries the *workflow-file* job key
 * (e.g. `e2e-orchestrated`), not the matrix-rendered name. The orchestrator
 * keys leases on the unique numeric job id, so we look it up by matching
 * the gh-job-name input against the runtime job names returned by
 * `listJobsForWorkflowRunAttempt`.
 */
async function resolveJobId(
  token: string,
  ghJobName: string,
): Promise<{ id: string; name: string }> {
  const octokit = github.getOctokit(token);
  const { owner, repo } = github.context.repo;
  const runId = github.context.runId;
  const attempt = Number(process.env.GITHUB_RUN_ATTEMPT || "1");
  const runnerName = process.env.RUNNER_NAME ?? "";

  // Retry transient failures (5xx, 429, network errors). gh_job_id is
  // load-bearing for orchestration leases, so we'd rather wait a few
  // seconds than fail the whole worker on a flaky API moment. GitHub's default
  // page size: a re-run attempt's 100-job page can 502 every time.
  const jobs = await retryGitHubCall(() =>
    octokit.paginate(octokit.rest.actions.listJobsForWorkflowRunAttempt, {
      owner,
      repo,
      run_id: runId,
      attempt_number: attempt,
    }),
  );

  // Exact match first — the flat-workflow case where the caller's
  // gh-job-name is identical to the runtime job name.
  let matches = jobs.filter((j) => j.name === ghJobName);
  if (matches.length === 0) {
    // Nested workflow_call composes the displayed job name as
    // `<parent> / <intermediate> / ... / <child>` with ` / ` (space-
    // slash-space) as the separator. Fall back to matching the trailing
    // segment so callers can pass the bare child name without having
    // to know the parent chain.
    matches = jobs.filter((j) => {
      const parts = j.name.split(" / ");
      return parts[parts.length - 1] === ghJobName;
    });
  }

  // Two parallel chains can produce identically-named children
  // (e.g. cypress matrix and playwright matrix each have `dispatch-run-1`).
  // Narrow by RUNNER_NAME — GH-hosted runners assign a unique name per
  // job, and our action runs from inside the calling job, so the
  // matching job's `runner_name` equals our `process.env.RUNNER_NAME`.
  if (matches.length > 1 && runnerName) {
    const narrowed = matches.filter((j) => j.runner_name === runnerName);
    if (narrowed.length > 0) matches = narrowed;
  }

  if (matches.length === 0) {
    const names = jobs.map((j) => j.name).join(", ");
    throw new Error(`no job matched gh-job-name=${ghJobName}; available: ${names}`);
  }
  if (matches.length > 1) {
    const names = matches.map((j) => j.name).join(", ");
    throw new Error(`gh-job-name=${ghJobName} matched multiple jobs: ${names}`);
  }
  const m = matches[0]!;
  return { id: String(m.id), name: m.name };
}

interface PostResponse<T> {
  status: number;
  body: T | null;
  /** The response's Date header: the server's clock when it answered. */
  serverDate?: string | null;
  /** The local time the answered request was sent, before the server stamped its Date. */
  sentAt?: number;
}

/**
 * postJSON wraps fetchWithAuthRetry with a 5xx-retry policy. The
 * underlying fetchWithAuthRetry handles network-layer errors and OIDC
 * 401 refresh, but passes HTTP responses through verbatim — appropriate
 * for upload endpoints whose callers branch on specific status codes.
 * For the orchestration JSON endpoints (/checkout, /complete) a 5xx is
 * always transient: the proxy timed out waiting for the backend, the
 * caller can re-send safely (orchestrator detects duplicate completion
 * on a lease). 4xx still passes through so business signals like 409
 * `WORKER_HAS_ACTIVE_LEASE` reach the caller intact.
 */
async function postJSON<T>(
  cfg: { baseURL: string; audience: string; deadlineAt?: number | null },
  urlPath: string,
  body: Record<string, unknown> | string,
  opts: { stopAtDeadline?: boolean } = {},
): Promise<PostResponse<T>> {
  const payload = typeof body === "string" ? body : JSON.stringify(body);
  const startedAt = Date.now();
  // stopAtDeadline drops the minimum budget, so no retry is sent past the deadline.
  const budgetMs = serverErrorRetryBudget(
    startedAt,
    cfg.deadlineAt,
    opts.stopAtDeadline ? 0 : undefined,
  );
  for (let attempt = 0; ; attempt++) {
    const sentAt = Date.now();
    const res = await fetchWithAuthRetry(async () => {
      const bearer = await getBearer(cfg.audience);
      return fetch(`${cfg.baseURL}${urlPath}`, {
        method: "POST",
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${bearer}` },
        body: payload,
      });
    });
    const text = await res.text();
    // Retry 5xx with backoff, bounded by the budget and the drain deadline (honoring Retry-After
    // from the server's /complete gate), so a briefly overloaded server doesn't end the worker.
    const elapsedMs = Date.now() - startedAt;
    let ms = isRetryableServerStatus(res.status)
      ? serverErrorRetryDelay(attempt, elapsedMs, Math.random, budgetMs, opts.stopAtDeadline)
      : null;
    if (ms !== null) {
      const retryAfterSec = Number(res.headers.get("retry-after"));
      if (Number.isFinite(retryAfterSec) && retryAfterSec > 0) {
        const retryAfterMs =
          Math.min(retryAfterSec * 1000, 30_000) + Math.floor(Math.random() * 250);
        ms = Math.min(Math.max(ms, retryAfterMs), Math.max(0, budgetMs - elapsedMs));
      }
      if (opts.stopAtDeadline && elapsedMs + ms >= budgetMs) {
        ms = null;
      }
    }
    if (ms !== null) {
      core.warning(
        `${urlPath}: HTTP ${res.status} (attempt ${attempt + 1}); ` +
          `retrying in ${ms}ms. body=${text.slice(0, 200)}`,
      );
      await sleep(ms);
      continue;
    }
    let parsed: T | null = null;
    if (text.length) {
      try {
        parsed = JSON.parse(text) as T;
      } catch {
        // tolerate non-JSON body
      }
    }
    return {
      status: res.status,
      body: parsed,
      serverDate: res.headers.get("date"),
      sentAt,
    };
  }
}

/** Resolves after ms milliseconds. */
function sleep(ms: number): Promise<void> {
  return new Promise((r) => setTimeout(r, ms));
}

/**
 * Upload each spec's Cypress failure screenshots to /api/v1/orchestration/
 * screenshots and attach the returned keys to the matching test_cases.
 *
 * Filename → test_case match: Cypress writes
 * `<Suite chain joined by " -- "> -- <test title> (failed)[ (attempt N)].png`,
 * stripping filesystem-invalid characters (`/\:*?"<>|`) from the title in
 * the process, so we strip the same characters from `tc.title` before
 * checking whether a screenshot's basename includes it. When multiple
 * tests in a spec share a title prefix, the longest matching title wins
 * (so "MM-T4417_1 ..." doesn't accidentally claim a "MM-T4417_10 ..."
 * shot).
 *
 * Best-effort: a screenshot upload error logs a warning and drops the
 * single file. The /complete payload still goes out — better to lose a
 * screenshot than to fail the orchestration step.
 */
const CYPRESS_INVALID_FILENAME_CHARS_RE = /[/\\:*?"<>|]/g;

/** A test title with the characters Cypress drops from screenshot file names removed. */
function stripCypressInvalidFilenameChars(title: string): string {
  return title.replace(CYPRESS_INVALID_FILENAME_CHARS_RE, "");
}

/**
 * Uploads the failure screenshots of each Cypress spec and attaches their keys to the spec's failed
 * test cases.
 */
async function attachCypressScreenshots(
  cfg: ScreenshotUploadConfig,
  results: SpecResult[],
  screenshotsBySpec: Record<string, string[]>,
): Promise<void> {
  for (const spec of results) {
    const files = screenshotsBySpec[spec.spec_path];
    if (!files || files.length === 0) continue;

    // Sort failing-eligible test_cases by descending sanitized-title length
    // so longer titles match before shorter prefixes of theirs.
    const candidates = spec.test_cases
      .filter(
        (tc) => tc.status === "failed" || tc.status === "timedOut" || tc.status === "interrupted",
      )
      .map((tc) => ({ tc, sanitizedTitle: stripCypressInvalidFilenameChars(tc.title) }))
      .sort((a, b) => b.sanitizedTitle.length - a.sanitizedTitle.length);
    if (candidates.length === 0) continue;

    for (const absPath of files) {
      const base = path.basename(absPath);
      const match = candidates.find((c) => c.sanitizedTitle && base.includes(c.sanitizedTitle));
      const tc = match?.tc;
      if (!tc) {
        core.warning(`no test_case match for screenshot ${base}; skipping`);
        continue;
      }
      const uploaded = await uploadOrchScreenshot(cfg, spec.spec_path, absPath);
      if (!uploaded) continue;
      tc.attachments ??= { screenshots: [] };
      tc.attachments.screenshots.push(uploaded);
    }
  }
}

/**
 * Upload each spec's Playwright failure screenshots and attach the
 * returned keys to the (spec_path, ordinal)-identified test_case —
 * Playwright's reporter links attachments to results directly, so no
 * filename-matching heuristic is needed here (unlike Cypress).
 */
async function attachPlaywrightScreenshots(
  cfg: ScreenshotUploadConfig,
  results: SpecResult[],
  screenshots: { specPath: string; ordinal: number; absPath: string }[],
): Promise<void> {
  const bySpecPath = new Map(results.map((r) => [r.spec_path, r]));
  for (const shot of screenshots) {
    const spec = bySpecPath.get(shot.specPath);
    const tc = spec?.test_cases.find((c) => c.ordinal === shot.ordinal);
    if (!tc) {
      core.warning(`no test_case match for screenshot ${path.basename(shot.absPath)}; skipping`);
      continue;
    }
    const uploaded = await uploadOrchScreenshot(cfg, shot.specPath, shot.absPath);
    if (!uploaded) continue;
    tc.attachments ??= { screenshots: [] };
    tc.attachments.screenshots.push(uploaded);
  }
}

/** Matches each screenshot's parent folder name against a test_case's full_title (Detox's fullName). */
async function attachDetoxScreenshots(
  cfg: ScreenshotUploadConfig,
  results: SpecResult[],
  screenshotsBySpec: Record<string, string[]>,
): Promise<void> {
  for (const spec of results) {
    const files = screenshotsBySpec[spec.spec_path];
    if (!files || files.length === 0) continue;

    for (const absPath of files) {
      const folderName = path.basename(path.dirname(absPath));
      // Hook failures (beforeAll/afterAll) write directly under the
      // session folder, not a per-test folder, so there's no full_title
      // to match — fall back to the spec's first failed test_case rather
      // than dropping a screenshot that's still useful for debugging.
      const tc =
        spec.test_cases.find((c) => c.full_title === folderName) ??
        spec.test_cases.find((c) => c.status === "failed");
      if (!tc) {
        core.warning(`no test_case match for screenshot folder ${folderName}; skipping`);
        continue;
      }
      const uploaded = await uploadOrchScreenshot(cfg, spec.spec_path, absPath);
      if (!uploaded) continue;
      tc.attachments ??= { screenshots: [] };
      tc.attachments.screenshots.push(uploaded);
    }
  }
}

/**
 * Attaches every screenshot from one Maestro invocation to the spec's sole
 * test_case. batch_size is always 1 for Maestro (one flow file per
 * invocation), so unlike Detox/Cypress there's no folder-name/full_title
 * ambiguity to resolve — the single test_case is the unambiguous owner.
 */
async function attachMaestroScreenshots(
  cfg: ScreenshotUploadConfig,
  results: SpecResult[],
  screenshotsBySpec: Record<string, string[]>,
): Promise<void> {
  for (const spec of results) {
    const files = screenshotsBySpec[spec.spec_path];
    if (!files || files.length === 0) continue;
    const tc = spec.test_cases[0];
    if (!tc) {
      core.warning(`no test_case to attach screenshots to for ${spec.spec_path}; skipping`);
      continue;
    }
    for (const absPath of files) {
      const uploaded = await uploadOrchScreenshot(cfg, spec.spec_path, absPath);
      if (!uploaded) continue;
      tc.attachments ??= { screenshots: [] };
      tc.attachments.screenshots.push(uploaded);
    }
  }
}

interface ScreenshotUploadConfig {
  baseURL: string;
  audience: string;
  compositeIdentity: CompositeIdentity;
  ghJobId: string;
  ghJobName: string;
  framework: string;
  redactNeedles: string[];
  /** The names already uploaded in this lease, per spec. */
  screenshotNames: Map<string, Set<string>>;
  /**
   * The lease end (see lease.ts) of a unit with hooks, or null. No upload starts after it, and one
   * still running then is aborted, so uploads leave the lease's margin to redaction and /complete.
   */
  uploadsEndAt: number | null;
}

/**
 * Uploads one screenshot to the orchestration screenshot endpoint and returns its storage key and file name.
 * The name is redacted (a Cypress screenshot is named after its test title); the image is uploaded as is.
 */
async function uploadOrchScreenshot(
  cfg: ScreenshotUploadConfig,
  specPath: string,
  absPath: string,
): Promise<{ key: string; relative_path: string } | null> {
  const { uploadsEndAt } = cfg;
  if (uploadsEndAt !== null && uploadsEndAt <= Date.now()) {
    core.warning(`screenshot ${path.basename(absPath)} not uploaded: the unit's lease is ending`);
    return null;
  }
  let buf: Buffer;
  try {
    buf = fs.readFileSync(absPath);
  } catch (err) {
    core.warning(`read screenshot ${absPath} failed: ${(err as Error).message}`);
    return null;
  }
  let used = cfg.screenshotNames.get(specPath);
  if (!used) cfg.screenshotNames.set(specPath, (used = new Set()));
  const relPath = uniqueName(redactText(path.basename(absPath), cfg.redactNeedles), used);
  const form = new FormData();
  for (const [k, v] of Object.entries(cfg.compositeIdentity)) {
    if (v !== undefined && v !== null) form.append(k, String(v));
  }
  form.append("gh_job_id", cfg.ghJobId);
  form.append("gh_job_name", cfg.ghJobName);
  form.append("framework", cfg.framework);
  form.append("spec_path", specPath);
  form.append("relative_path", relPath);
  // Wrap Node's Buffer in Uint8Array — same trick upload.ts uses to bridge
  // node:buffer to DOM Blob's BlobPart type.
  form.append(
    "file",
    new Blob([new Uint8Array(buf)], { type: screenshotContentType(absPath) }),
    relPath,
  );

  let res: Response;
  try {
    res = await fetchWithAuthRetry(async () => {
      const bearer = await getBearer(cfg.audience);
      return fetch(`${cfg.baseURL}/api/v1/orchestration/screenshots`, {
        method: "POST",
        headers: { Authorization: `Bearer ${bearer}` },
        body: form,
        ...(uploadsEndAt === null
          ? {}
          : { signal: AbortSignal.timeout(Math.max(1, uploadsEndAt - Date.now())) }),
      });
    });
  } catch (err) {
    core.warning(`screenshot upload error (${relPath}): ${(err as Error).message}`);
    return null;
  }
  if (!res.ok) {
    const text = await res.text().catch(() => "");
    core.warning(`screenshot upload ${relPath} failed: ${res.status} ${text}`);
    return null;
  }
  const body = (await res.json().catch(() => null)) as { key?: string } | null;
  if (!body?.key) {
    core.warning(`screenshot upload ${relPath} returned no key`);
    return null;
  }
  return { key: body.key, relative_path: relPath };
}

function readFileOrNull(file: string): string | null {
  try {
    return fs.readFileSync(file, "utf8");
  } catch {
    return null;
  }
}

/** Reads and parses maestro-env-file; a missing or malformed file fails the worker before it leases. */
function readMaestroEnvFile(file: string): Record<string, string> {
  let text: string;
  try {
    text = fs.readFileSync(file, "utf8");
  } catch (e) {
    throw new Error(`maestro-env-file ${file} could not be read: ${(e as Error).message}`);
  }
  const env = parseMaestroEnvFile(text);
  core.info(`maestro-env-file: ${Object.keys(env).length} variable(s) from ${file}`);
  return env;
}

/** The test-system-io base URL: staging when use-staging is "true", else production. */
function resolveBaseURL(): string {
  const useStaging = core.getInput("use-staging").trim().toLowerCase() === "true";
  return useStaging ? STAGING_URL : PRODUCTION_URL;
}

/**
 * A non-negative integer action input; fallback when it is empty. Throws on decimals, negatives or
 * trailing text.
 */
function intInput(name: string, fallback: number): number {
  const raw = core.getInput(name);
  if (raw === "") return fallback;
  // Reject decimals / trailing junk ("2.5", "2abc") — parseInt would truncate.
  const n = Number(raw);
  if (!Number.isInteger(n) || n < 0) {
    throw new Error(`input ${name}=${raw} is not a non-negative integer`);
  }
  return n;
}

/**
 * normalizeCompositeIdentity coerces gh_pr_number to a number when it
 * arrived as a string and strips empty/whitespace RunContext fields.
 * Shell-built composite-identity payloads (jq `--arg pr "${PR_NUMBER}"`)
 * emit empty strings or stringified numbers; stripping blank RunContext
 * fields once keeps /checkout, /complete, and /no-work payloads clean.
 */
function normalizeCompositeIdentity(c: CompositeIdentity): void {
  if (typeof c.gh_pr_number === "string") {
    const n = Number.parseInt(c.gh_pr_number, 10);
    if (Number.isFinite(n)) {
      c.gh_pr_number = n;
    } else {
      delete c.gh_pr_number;
    }
  }
  stripBlankRunContext(c);
}

/**
 * retryGitHubCall wraps an Octokit/REST API call with bounded retries on
 * transient failures (5xx, 429, network/abort errors). 4xx errors that
 * indicate a permanent problem — bad token, missing permissions, no
 * such job — fall through immediately so the action surfaces a clear
 * failure instead of pointlessly retrying.
 */
async function retryGitHubCall<T>(fn: () => Promise<T>): Promise<T> {
  const delays = [500, 1500, 4000]; // ms; 3 attempts after the first
  let lastErr: unknown;
  for (let attempt = 0; attempt <= delays.length; attempt++) {
    try {
      return await fn();
    } catch (err) {
      lastErr = err;
      if (!isRetryableGitHubError(err) || attempt === delays.length) break;
      const ms = delays[attempt]! + Math.floor(Math.random() * 250);
      core.warning(
        `GitHub API call failed (attempt ${attempt + 1}/${delays.length + 1}): ` +
          `${(err as Error).message}; retrying in ${ms}ms`,
      );
      await sleep(ms);
    }
  }
  throw lastErr;
}

/** Whether a GitHub API error is worth retrying: network errors, 408, 429 and 5xx. */
function isRetryableGitHubError(err: unknown): boolean {
  // Octokit RequestError exposes `.status`; native fetch / network
  // errors tend to lack it.
  const e = err as { status?: number; name?: string; message?: string };
  if (e.status == null) return true; // network / DNS / abort
  if (e.status === 408 || e.status === 429) return true;
  if (e.status >= 500 && e.status < 600) return true;
  return false;
}
