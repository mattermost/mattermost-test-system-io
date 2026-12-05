/**
 * Per-unit hook commands (pre-unit-command, post-unit-command): a consumer's own setup and
 * teardown around each leased unit, e.g. resetting the app or patching and restoring server
 * config a spec needs. Each runs under bash (`-eo pipefail`, like a workflow `run:` step) from
 * repo-dir with the unit described in TSIO_* variables, and its failure marks the unit failed with
 * the reason, so a unit whose setup or teardown broke never reads as passed.
 */

import * as fs from "node:fs";
import * as path from "node:path";
import * as core from "@actions/core";
import { redactText } from "./redact.ts";
import { spawnWithDeadline, type SpawnOutcome } from "./spawn.ts";
import type { InvocationRecord, SpecResult, TestStatus } from "./types";

export const HOOK_OUTPUT_TAIL_BYTES = 4096;

export type HookKind = "pre-unit-command" | "post-unit-command";

export interface UnitHookContext {
  framework: string;
  specPaths: string[];
  /** The unit's iteration dir, where its runner writes results; created before the pre hook. */
  outputDir: string;
  isRetest: boolean;
  cwd: string;
  timeoutMs: number;
  /** What set timeoutMs, in the failure of a hook it killed. Defaults to unit-hook-timeout-ms. */
  timeoutLabel?: string;
}

export interface HookFailure {
  message: string;
  outputTail?: string;
}

/**
 * Runs one hook command for a unit. Resolves to null when it exited 0, else to why it failed. Never
 * rejects.
 */
export async function runUnitHook(
  kind: HookKind,
  command: string,
  ctx: UnitHookContext,
  extraEnv: Record<string, string> = {},
): Promise<HookFailure | null> {
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    TSIO_FRAMEWORK: ctx.framework,
    TSIO_UNIT_SPEC_PATH: ctx.specPaths[0] ?? "",
    TSIO_UNIT_SPEC_PATHS: ctx.specPaths.join("\n"),
    TSIO_UNIT_OUTPUT_DIR: ctx.outputDir,
    TSIO_UNIT_IS_RETEST: String(ctx.isRetest),
    ...extraEnv,
  };
  core.startGroup(`${kind}: ${ctx.specPaths.join(", ")}`);
  let out: SpawnOutcome;
  try {
    out = await spawnWithDeadline(
      "bash",
      ["--noprofile", "--norc", "-eo", "pipefail", "-c", command],
      { cwd: ctx.cwd, env, timeoutMs: ctx.timeoutMs, captureTailBytes: HOOK_OUTPUT_TAIL_BYTES },
    );
  } finally {
    core.endGroup();
  }
  const failure = hookFailure(kind, out, ctx.timeoutMs, ctx.timeoutLabel);
  if (failure) core.warning(`${failure.message} (${ctx.specPaths.join(", ")})`);
  return failure;
}

/** Why a hook run failed, or null when it exited 0. */
export function hookFailure(
  kind: HookKind,
  out: SpawnOutcome,
  timeoutMs: number,
  timeoutLabel = "unit-hook-timeout-ms",
): HookFailure | null {
  let message: string;
  if (out.error) {
    message = `${kind} failed to start: ${out.error.message}`;
  } else if (out.timedOut) {
    message = `${kind} timed out after ${timeoutMs}ms (${timeoutLabel}) and was killed`;
  } else if (out.signal) {
    message = `${kind} was killed by ${out.signal}`;
  } else if (out.status !== 0) {
    message = `${kind} exited with code ${out.status}`;
  } else {
    return null;
  }
  const outputTail = out.outputTail?.trim();
  return outputTail ? { message, outputTail } : { message };
}

/** Every spec of a unit whose pre-unit-command failed: failed, not run, with the hook's reason. */
export function preHookFailedResults(specPaths: string[], failure: HookFailure): SpecResult[] {
  return specPaths.map((spec_path) => {
    const r: SpecResult = {
      spec_path,
      status: "failed",
      actual_duration_ms: 0,
      test_cases: [],
      error_message: `${failure.message}; the unit did not run`,
    };
    if (failure.outputTail) r.error_stack = failure.outputTail;
    return r;
  });
}

/** The test case a pre-hook-failed unit's report holds for each of its specs. */
export const PRE_HOOK_FAILED_TITLE = "pre-unit-command failed";

/**
 * What a unit whose pre-unit-command failed hands back: every spec failed (preHookFailedResults), and
 * an invocation whose report, in the unit's iteration dir, holds one failed test case per spec with the
 * hook's reason, so the specs are in the worker's shard and it uploads even when this was its only unit.
 * It never throws: a report it can't write leaves no invocation.
 */
export function preHookFailedLease(opts: {
  framework: string;
  iterDir: string;
  specPaths: string[];
  failure: HookFailure;
  at: number;
  /** A Maestro spec's flow name, the test case name Maestro itself would report. */
  maestroFlowName?: (specPath: string) => string;
  /**
   * Redact values, scrubbed out of the hook's reason and output before they go in the report: the
   * report escapes them again, and a value escaped more than once is past what the needles match.
   */
  needles: string[];
}): { invocation?: InvocationRecord; results: SpecResult[] } {
  const results = preHookFailedResults(opts.specPaths, opts.failure);
  const message = redactText(results[0]?.error_message ?? opts.failure.message, opts.needles);
  const stack =
    opts.failure.outputTail === undefined
      ? undefined
      : redactText(opts.failure.outputTail, opts.needles);
  const reportPath = path.join(
    opts.iterDir,
    opts.framework === "maestro" ? "pre-unit-command-failed.xml" : "pre-unit-command-failed.json",
  );
  try {
    fs.mkdirSync(opts.iterDir, { recursive: true });
    fs.writeFileSync(reportPath, preHookFailedReport({ ...opts, message, stack }));
  } catch (err) {
    // The unit still reports its specs failed and its post hook still runs; only the shard misses them.
    core.error(
      redactText(`could not write ${reportPath}: ${(err as Error).message}`, opts.needles),
    );
    return { results };
  }
  return {
    invocation: {
      specPath: opts.specPaths[0]!,
      iterDir: opts.iterDir,
      playwrightJsonPath: reportPath,
    },
    results,
  };
}

/**
 * The report, in the framework's own format, of a unit whose pre hook failed: one failed test case per
 * spec. A Maestro case is named after its flow and sits in Maestro's "Test Suite", as Maestro reports it,
 * so a passing retest of the flow rolls the two up as flaky. The other frameworks run many tests per
 * spec, so their case is named PRE_HOOK_FAILED_TITLE under the spec and stays a failure of its own.
 */
export function preHookFailedReport(opts: {
  framework: string;
  specPaths: string[];
  message: string;
  stack?: string;
  at: number;
  maestroFlowName?: (specPath: string) => string;
}): string {
  const { specPaths, message, stack } = opts;
  const at = new Date(opts.at).toISOString();
  const n = specPaths.length;
  const caseTitle = (spec: string) => `${spec} > ${PRE_HOOK_FAILED_TITLE}`;
  // Test System IO keeps a JSON report's error message only, so the hook's output goes in it too.
  const fullMessage = stack ? `${message}\n${stack}` : message;
  switch (opts.framework) {
    case "maestro": {
      const flowName = opts.maestroFlowName ?? ((spec: string) => path.parse(spec).name);
      const cases = specPaths.map((spec) => {
        const name = xmlEscape(flowName(spec));
        return (
          `    <testcase id="${name}" name="${name}" classname="${name}" file="${xmlEscape(spec)}" time="0" status="ERROR">` +
          `<failure message="${xmlEscape(message)}">${xmlEscape(stack ?? "")}</failure></testcase>\n`
        );
      });
      return (
        `<?xml version="1.0" encoding="UTF-8"?>\n<testsuites>\n` +
        `  <testsuite name="Test Suite" tests="${n}" failures="${n}" time="0" timestamp="${at}">\n` +
        `${cases.join("")}  </testsuite>\n</testsuites>\n`
      );
    }
    case "cypress":
      return JSON.stringify({
        stats: {
          suites: n,
          tests: n,
          passes: 0,
          pending: 0,
          failures: n,
          start: at,
          end: at,
          duration: 0,
        },
        results: specPaths.map((spec) => ({
          title: "",
          file: spec,
          fullFile: spec,
          suites: [],
          tests: [
            {
              title: PRE_HOOK_FAILED_TITLE,
              fullTitle: caseTitle(spec),
              duration: 0,
              state: "failed",
              pass: false,
              fail: true,
              pending: false,
              skipped: false,
              context: null,
              err: { message: fullMessage, estack: stack ?? "" },
            },
          ],
        })),
      });
    case "detox":
      return JSON.stringify({
        testResults: specPaths.map((spec) => ({
          testFilePath: spec,
          perfStats: { start: opts.at },
          testResults: [
            {
              ancestorTitles: [],
              title: PRE_HOOK_FAILED_TITLE,
              fullName: caseTitle(spec),
              status: "failed",
              duration: 0,
              failureMessages: [fullMessage],
            },
          ],
        })),
      });
    default:
      return JSON.stringify({
        config: {},
        suites: specPaths.map((spec) => ({
          title: spec,
          file: spec,
          suites: [],
          specs: [
            {
              title: PRE_HOOK_FAILED_TITLE,
              ok: false,
              tests: [
                {
                  projectName: "",
                  status: "unexpected",
                  results: [
                    {
                      status: "failed",
                      duration: 0,
                      retry: 0,
                      startTime: at,
                      errors: [{ message: fullMessage, stack: stack ?? "" }],
                      attachments: [],
                    },
                  ],
                },
              ],
            },
          ],
        })),
        errors: [],
        stats: { startTime: at, duration: 0, expected: 0, unexpected: n, flaky: 0, skipped: 0 },
      });
  }
}

/** s without the characters XML 1.0 has no form for (a hook's output tail carries ANSI escapes). */
function xmlChars(s: string): string {
  let out = "";
  for (const ch of s) {
    const c = ch.codePointAt(0)!;
    if (c === 0x9 || c === 0xa || c === 0xd || (c >= 0x20 && c !== 0xfffe && c !== 0xffff))
      out += ch;
  }
  return out;
}

function xmlEscape(s: string): string {
  return xmlChars(s)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&apos;");
}

/**
 * Marks every spec of a unit whose post-unit-command failed as failed (a failed or timed-out spec
 * keeps its status), adding the hook's reason after any error the spec already had.
 */
export function applyPostHookFailure(results: SpecResult[], failure: HookFailure): void {
  for (const r of results) {
    if (r.status !== "failed" && r.status !== "timedOut") r.status = "failed";
    r.error_message = r.error_message ? `${r.error_message}\n${failure.message}` : failure.message;
    if (failure.outputTail) {
      r.error_stack = r.error_stack
        ? `${r.error_stack}\n--- ${failure.message} ---\n${failure.outputTail}`
        : failure.outputTail;
    }
  }
}

const STATUS_RANK: Record<TestStatus, number> = {
  skipped: 0,
  passed: 1,
  flaky: 2,
  interrupted: 3,
  timedOut: 4,
  failed: 5,
};

/** The unit's worst spec status, as TSIO_UNIT_STATUS for post-unit-command. */
export function worstStatus(results: SpecResult[]): TestStatus {
  let worst: TestStatus = "skipped";
  for (const r of results) if (STATUS_RANK[r.status] > STATUS_RANK[worst]) worst = r.status;
  return worst;
}
