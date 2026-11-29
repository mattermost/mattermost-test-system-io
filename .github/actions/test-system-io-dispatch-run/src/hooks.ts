/**
 * Per-unit hook commands (pre-unit-command, post-unit-command): a consumer's own setup and
 * teardown around each leased unit, e.g. resetting the app or patching and restoring server
 * config a spec needs. Each runs under bash (`-eo pipefail`, like a workflow `run:` step) from
 * repo-dir with the unit described in TSIO_* variables, and its failure marks the unit failed with
 * the reason, so a unit whose setup or teardown broke never reads as passed.
 */

import * as core from "@actions/core";
import { spawnWithDeadline, type SpawnOutcome } from "./spawn.ts";
import type { SpecResult, TestStatus } from "./types";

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
  const failure = hookFailure(kind, out, ctx.timeoutMs);
  if (failure) core.warning(`${failure.message} (${ctx.specPaths.join(", ")})`);
  return failure;
}

/** Why a hook run failed, or null when it exited 0. */
export function hookFailure(
  kind: HookKind,
  out: SpawnOutcome,
  timeoutMs: number,
): HookFailure | null {
  let message: string;
  if (out.error) {
    message = `${kind} failed to start: ${out.error.message}`;
  } else if (out.timedOut) {
    message = `${kind} timed out after ${timeoutMs}ms (unit-hook-timeout-ms) and was killed`;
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
