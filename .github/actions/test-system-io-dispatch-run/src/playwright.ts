/**
 * Per-spec Playwright invocation + JSON aggregation.
 *
 * `runUnit` shells out to `npx playwright test ...`, archives the raw
 * results dir to a per-iteration folder under `worker-artifacts/`,
 * parses the reporter JSON, and returns one Test System IO SpecResult
 * per spec_path the lease covered.
 *
 * `aggregateSpec` walks the suite tree and applies Playwright's flaky
 * semantics at the per-test level: a test that fails then passes via
 * `--retries` is "flaky" (counts as passed), not a hard failure. The
 * spec's overall status is the worst per-test outcome — so a spec
 * that recovers across retries reports `flaky` to the orchestrator
 * instead of `failed`, keeping it out of the retest queue. It also lifts
 * each result's `attachments[]` (Playwright links screenshots directly
 * to the result that produced them) into a flat `{ ordinal, absPath }`
 * list; main.ts uploads these the same way it does for Cypress.
 */

import * as fs from "node:fs";
import * as path from "node:path";
import * as core from "@actions/core";
import { DEADLINE_MESSAGE, deadlineLease, spawnWithDeadline } from "./spawn.ts";
import type { InvocationRecord, SpecResult, TestCaseResult, TestStatus } from "./types";

export interface RunUnitConfig {
  playwrightDir: string;
  resultsDir: string;
  workerArtifacts: string;
  playwrightRetries: number;
  playwrightProject: string;
  /** Kill the run at this many ms (worker deadline). Undefined = no kill timer. */
  timeoutMs?: number;
  /** Why the kill timer stopped the run, in its specs' results. Defaults to DEADLINE_MESSAGE. */
  timeoutMessage?: string;
}

export interface PlaywrightUnitResult {
  invocation: InvocationRecord;
  results: SpecResult[];
  // Failure screenshot paths, tagged with the (spec_path, ordinal) of the
  // TestCaseResult that produced them. main.ts uploads and attaches these.
  screenshots: { specPath: string; ordinal: number; absPath: string }[];
}

/**
 * Runs Playwright once over the lease's specs and returns each spec's result from the JSON report,
 * with the screenshots of its failed tests.
 */
export async function runUnit(
  cfg: RunUnitConfig,
  iterationSeq: number,
  specPaths: string[],
): Promise<PlaywrightUnitResult> {
  const iterDir = path.join(cfg.workerArtifacts, `iter-${iterationSeq}`);
  fs.mkdirSync(iterDir, { recursive: true });

  // ci/prepare-playwright runs `npm ci` + `npm run build` once per worker
  // job; the per-spec loop just dispatches Playwright directly.
  // --no-deps skips the `setup` project that the active project declares
  // as a dependency. ci/prepare-playwright already ran setup once at job
  // start, and its side effects (plugins loaded, server deployed) persist
  // on the long-running mattermost server, so every spec's worth of setup
  // re-runs is wasted time. Visual specs are filtered out at dispatch-begin
  // time via the testIgnore-style excludePaths, so no runtime --grep-invert
  // is needed.
  const args = ["playwright", "test", `--project=${cfg.playwrightProject}`, "--no-deps"];
  if (cfg.playwrightRetries > 0) args.push(`--retries=${cfg.playwrightRetries}`);
  args.push(...specPaths);

  fs.rmSync(cfg.resultsDir, { recursive: true, force: true });

  const startedAt = Date.now();
  const child = await spawnWithDeadline("npx", args, {
    cwd: cfg.playwrightDir,
    env: { ...process.env, PW_SNAPSHOT_ENABLE: "true" },
    timeoutMs: cfg.timeoutMs,
  });
  const durationMs = Date.now() - startedAt;
  const killMessage = cfg.timeoutMessage ?? DEADLINE_MESSAGE;
  core.info(
    `playwright exit ${child.status} in ${Math.round(durationMs / 1000)}s` +
      (child.timedOut ? ` (${killMessage})` : "") +
      (child.error ? ` error=${child.error.message}` : ""),
  );
  if (child.timedOut) {
    // SIGKILL leaves no reporter JSON. Every spec gets an interrupted result (the server needs full coverage
    // of the lease, and another worker retests it), and the lease leaves an empty report so the worker's
    // shard uploads even when this was its only lease (see deadlineLease in spawn.ts).
    core.warning(`playwright ${killMessage}; reporting interrupted for ${specPaths.join(", ")}`);
    return {
      ...deadlineLease({
        framework: "playwright",
        iterDir,
        specPaths,
        startedAt,
        endedAt: startedAt + durationMs,
        message: killMessage,
      }),
      screenshots: [],
    };
  }

  const archivedResults = path.join(iterDir, "results");
  const playwrightJsonPath = path.join(archivedResults, "reporter", "results.json");
  if (!fs.existsSync(path.join(cfg.resultsDir, "reporter", "results.json"))) {
    const message = `playwright produced no results.json (exit ${child.status})`;
    core.warning(`${message}; reporting failed for ${specPaths.join(", ")}`);
    return {
      invocation: { specPath: specPaths[0]!, iterDir: archivedResults, playwrightJsonPath },
      results: specPaths.map((p) => ({
        spec_path: p,
        status: "failed" as const,
        actual_duration_ms: durationMs,
        error_message: message,
        test_cases: [],
      })),
      screenshots: [],
    };
  }
  fs.cpSync(cfg.resultsDir, archivedResults, { recursive: true });

  const json = JSON.parse(fs.readFileSync(playwrightJsonPath, "utf8")) as PlaywrightJson;
  const results: SpecResult[] = [];
  const screenshots: { specPath: string; ordinal: number; absPath: string }[] = [];
  for (const p of specPaths) {
    const { result, screenshots: specScreenshots } = aggregateSpec(json, p, durationMs);
    results.push(result);
    for (const s of specScreenshots) screenshots.push({ specPath: p, ...s });
  }
  return {
    invocation: { specPath: specPaths[0]!, iterDir: archivedResults, playwrightJsonPath },
    results,
    screenshots,
  };
}

interface PlaywrightSuite {
  title?: string;
  file?: string;
  specs?: PlaywrightSpec[];
  suites?: PlaywrightSuite[];
}
interface PlaywrightSpec {
  title: string;
  tests?: PlaywrightTest[];
}
interface PlaywrightTest {
  status?: string;
  results?: PlaywrightResult[];
}
interface PlaywrightAttachment {
  name?: string;
  contentType?: string;
  path?: string;
}
interface PlaywrightResult {
  status?: string;
  retry?: number;
  duration?: number;
  errors?: { message?: string; stack?: string }[];
  error?: { message?: string; stack?: string };
  attachments?: PlaywrightAttachment[];
}
interface PlaywrightJson {
  suites?: PlaywrightSuite[];
  errors?: { message?: string }[];
}

const RANKS: Record<TestStatus, number> = {
  skipped: 0,
  passed: 1,
  flaky: 2,
  interrupted: 3,
  timedOut: 4,
  failed: 5,
};

/**
 * One spec's result from the Playwright JSON report: every test case of the spec's file, the total
 * duration (fallbackDurationMs when the report has none), the worst status, and the failed tests'
 * screenshots.
 */
export function aggregateSpec(
  json: PlaywrightJson,
  specPath: string,
  fallbackDurationMs: number,
): { result: SpecResult; screenshots: { ordinal: number; absPath: string }[] } {
  const cases: TestCaseResult[] = [];
  const screenshots: { ordinal: number; absPath: string }[] = [];
  let totalMs = 0;
  let worst: TestStatus = "skipped";

  /** Whether a report file path is this spec: equal, or one is a path suffix of the other. */
  function fileMatches(file: string | undefined): boolean {
    if (!file) return false;
    if (file === specPath) return true;
    if (file.endsWith("/" + specPath)) return true;
    if (specPath.endsWith("/" + file)) return true;
    return false;
  }

  /**
   * Collects the cases of the spec's file in this suite, then in its nested suites, keeping the
   * suite titles as the title path.
   */
  function visit(suite: PlaywrightSuite, ancestors: string[], currentFile: string): void {
    const here = suite.title ? [...ancestors, suite.title] : ancestors;
    const suiteFile = suite.file || currentFile;
    if (fileMatches(suiteFile)) {
      for (const s of suite.specs || []) {
        const specTitle = [...here, s.title];
        for (const t of s.tests || []) {
          // Aggregate per-test: any pass after a failure is "flaky"
          // (== passed) at the test level. Per-result rows still capture
          // every Playwright execution so the dashboard can show the full
          // retry history.
          let everPassed = false;
          let everFlaky = false;
          let everFailed = false;
          let everTimedOut = false;
          let everInterrupted = false;
          let everSkipped = false;
          // Playwright's test-level status is not used: test_cases carry only the
          // attempts, so a framework-only "flaky" (test.fail() timing out then
          // failing) would mark the spec passing while the server's per-test
          // rollup counts it failed.
          for (const r of t.results || []) {
            const status = mapStatus(r.status);
            if (status === "flaky") {
              everFlaky = true;
              everPassed = true;
            } else if (status === "passed") everPassed = true;
            else if (status === "failed") everFailed = true;
            else if (status === "timedOut") everTimedOut = true;
            else if (status === "interrupted") everInterrupted = true;
            else if (status === "skipped") everSkipped = true;

            const tc: TestCaseResult = {
              title: s.title,
              full_title: specTitle.join(" > "),
              status,
              retry_count: r.retry || 0,
              duration_ms: r.duration || 0,
              ordinal: cases.length,
            };
            const err = (r.errors && r.errors[0]) || r.error;
            if (err?.message) tc.error_message = err.message;
            if (err?.stack) tc.error_stack = err.stack;
            for (const a of r.attachments || []) {
              if (a.name === "screenshot" && a.path) {
                screenshots.push({ ordinal: tc.ordinal, absPath: a.path });
              }
            }
            cases.push(tc);
            totalMs += tc.duration_ms;
          }

          let testOutcome: TestStatus | null = null;
          if (everFlaky || (everPassed && (everFailed || everTimedOut || everInterrupted)))
            testOutcome = "flaky";
          else if (everInterrupted) testOutcome = "interrupted";
          else if (everTimedOut) testOutcome = "timedOut";
          else if (everFailed) testOutcome = "failed";
          else if (everPassed) testOutcome = "passed";
          else if (everSkipped) testOutcome = "skipped";
          if (testOutcome == null) continue;
          if (RANKS[testOutcome] > RANKS[worst]) worst = testOutcome;
        }
      }
    }
    for (const sub of suite.suites || []) visit(sub, here, suiteFile);
  }
  for (const s of json.suites || []) visit(s, [], "");

  if (cases.length === 0) {
    const errors = json.errors || [];
    if (errors.length > 0 && errors.every((e) => e.message?.includes("No tests found"))) {
      return {
        result: {
          spec_path: specPath,
          status: "skipped",
          actual_duration_ms: 0,
          error_message: "excluded by project (no tests found)",
          test_cases: [],
        },
        screenshots: [],
      };
    }
    return {
      result: {
        spec_path: specPath,
        status: "failed",
        actual_duration_ms: 0,
        error_message: "spec-did-not-run",
        test_cases: [],
      },
      screenshots: [],
    };
  }

  const out: SpecResult = {
    spec_path: specPath,
    status: worst,
    actual_duration_ms: totalMs || fallbackDurationMs,
    test_cases: cases,
  };
  const firstFail = cases.find(
    (c) => c.status === "failed" || c.status === "timedOut" || c.status === "interrupted",
  );
  if (firstFail?.error_message) out.error_message = firstFail.error_message;
  if (firstFail?.error_stack) out.error_stack = firstFail.error_stack;
  return { result: out, screenshots };
}

/** Maps a Playwright test or result status to test-system-io's status. */
export function mapStatus(s: string | undefined): TestStatus {
  switch (s) {
    case "expected":
    case "passed":
      return "passed";
    case "unexpected":
    case "failed":
      return "failed";
    case "flaky":
      return "flaky";
    case undefined:
    case "":
    case "skipped":
    case "pending":
      return "skipped";
    case "timedOut":
      return "timedOut";
    case "interrupted":
      return "interrupted";
    default:
      return "failed";
  }
}
