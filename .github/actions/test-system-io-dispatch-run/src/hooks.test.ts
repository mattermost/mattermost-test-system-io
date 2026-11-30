import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import {
  applyPostHookFailure,
  preHookFailedResults,
  runUnitHook,
  worstStatus,
  type UnitHookContext,
} from "./hooks.ts";
import type { SpecResult } from "./types";

function withTmpDir(fn: (dir: string) => Promise<void>): Promise<void> {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "unit-hook-"));
  return fn(dir).finally(() => fs.rmSync(dir, { recursive: true, force: true }));
}

function ctx(dir: string, over: Partial<UnitHookContext> = {}): UnitHookContext {
  return {
    framework: "maestro",
    specPaths: ["flows/a.yml"],
    outputDir: path.join(dir, "iter-0"),
    isRetest: false,
    cwd: dir,
    timeoutMs: 30_000,
    ...over,
  };
}

test("runUnitHook: a hook that exits 0 sees the unit in TSIO_* variables, from repo-dir", async () => {
  await withTmpDir(async (dir) => {
    const failure = await runUnitHook(
      "post-unit-command",
      'printf "%s|%s|%s|%s|%s|%s" "$TSIO_FRAMEWORK" "$TSIO_UNIT_SPEC_PATH" "$TSIO_UNIT_OUTPUT_DIR" "$TSIO_UNIT_IS_RETEST" "$TSIO_UNIT_STATUS" "$PWD" > seen',
      ctx(dir, { isRetest: true }),
      { TSIO_UNIT_STATUS: "passed" },
    );
    assert.equal(failure, null);
    assert.equal(
      fs.readFileSync(path.join(dir, "seen"), "utf8"),
      `maestro|flows/a.yml|${path.join(dir, "iter-0")}|true|passed|${fs.realpathSync(dir)}`,
    );
  });
});

test("runUnitHook: a failing step fails the hook (bash -e) with its exit code and last output", async () => {
  await withTmpDir(async (dir) => {
    const failure = await runUnitHook(
      "pre-unit-command",
      "echo patching config; echo 'config not writable' >&2; exit 3; echo unreachable",
      ctx(dir),
    );
    assert.equal(failure?.message, "pre-unit-command exited with code 3");
    // stdout and stderr arrive on separate pipes, in either order.
    assert.deepEqual(failure?.outputTail?.split("\n").sort(), [
      "config not writable",
      "patching config",
    ]);
  });
});

test("runUnitHook: a pipeline whose first command fails fails the hook (pipefail)", async () => {
  await withTmpDir(async (dir) => {
    const failure = await runUnitHook("pre-unit-command", "false | cat\necho after", ctx(dir));
    assert.equal(failure?.message, "pre-unit-command exited with code 1");
    assert.equal(failure?.outputTail, undefined);
  });
});

test("runUnitHook: a hook still running at unit-hook-timeout-ms is killed and named", async () => {
  await withTmpDir(async (dir) => {
    const failure = await runUnitHook(
      "post-unit-command",
      "sleep 30",
      ctx(dir, { timeoutMs: 200 }),
    );
    assert.equal(
      failure?.message,
      "post-unit-command timed out after 200ms (unit-hook-timeout-ms) and was killed",
    );
  });
});

test("preHookFailedResults: every spec of the unit is failed, not run, with the hook's reason", () => {
  const results = preHookFailedResults(["a.yml", "b.yml"], {
    message: "pre-unit-command exited with code 3",
    outputTail: "config not writable",
  });
  assert.equal(results.length, 2);
  assert.deepEqual(results[1], {
    spec_path: "b.yml",
    status: "failed",
    actual_duration_ms: 0,
    test_cases: [],
    error_message: "pre-unit-command exited with code 3; the unit did not run",
    error_stack: "config not writable",
  });
});

test("applyPostHookFailure: a passed spec becomes failed; a failed one keeps its error first", () => {
  const results: SpecResult[] = [
    { spec_path: "a.yml", status: "passed", actual_duration_ms: 5, test_cases: [] },
    {
      spec_path: "b.yml",
      status: "timedOut",
      actual_duration_ms: 5,
      test_cases: [],
      error_message: "boom",
      error_stack: "at step 4",
    },
  ];
  applyPostHookFailure(results, {
    message: "post-unit-command exited with code 1",
    outputTail: "restore unconfirmed",
  });
  assert.equal(results[0]!.status, "failed");
  assert.equal(results[0]!.error_message, "post-unit-command exited with code 1");
  assert.equal(results[0]!.error_stack, "restore unconfirmed");
  assert.equal(results[1]!.status, "timedOut");
  assert.equal(results[1]!.error_message, "boom\npost-unit-command exited with code 1");
  assert.equal(
    results[1]!.error_stack,
    "at step 4\n--- post-unit-command exited with code 1 ---\nrestore unconfirmed",
  );
});

test("worstStatus: failed outranks interrupted outranks passed", () => {
  const r = (status: SpecResult["status"]): SpecResult => ({
    spec_path: "x",
    status,
    actual_duration_ms: 0,
    test_cases: [],
  });
  assert.equal(worstStatus([r("passed"), r("interrupted")]), "interrupted");
  assert.equal(worstStatus([r("failed"), r("interrupted")]), "failed");
  assert.equal(worstStatus([]), "skipped");
});
