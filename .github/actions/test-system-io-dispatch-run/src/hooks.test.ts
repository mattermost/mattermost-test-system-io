import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import {
  applyPostHookFailure,
  preHookFailedLease,
  preHookFailedReport,
  preHookFailedResults,
  runUnitHook,
  worstStatus,
  type UnitHookContext,
} from "./hooks.ts";
import { LEASE_TIMEOUT_LABEL } from "./lease.ts";
import { maestroFlowName } from "./maestro.ts";
import { redactionNeedles } from "./redact.ts";
import { shardJsonParts } from "./shard.ts";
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

test("runUnitHook: a hook cut short by its lease names the lease", async () => {
  await withTmpDir(async (dir) => {
    const failure = await runUnitHook(
      "pre-unit-command",
      "sleep 30",
      ctx(dir, { timeoutMs: 200, timeoutLabel: LEASE_TIMEOUT_LABEL }),
    );
    assert.equal(
      failure?.message,
      "pre-unit-command timed out after 200ms (the unit's lease, lease-timeout-ms) and was killed",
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

// The reports preHookFailedReport writes for these inputs, byte for byte. The server's ingest test
// (apps/server/internal/ingest/pre_hook_report_test.go) parses the same files.
const FIXTURES = path.resolve(
  import.meta.dirname,
  "../../../../apps/server/internal/ingest/testdata/pre_hook_failed",
);
const FIXTURE_INPUT = {
  message: "pre-unit-command exited with code 3; the unit did not run",
  stack: "patching config\n\u001b[31mconfig not writable\u001b[0m",
  at: 1_000,
};
const FIXTURE_SPECS: Record<string, string[]> = {
  maestro: ["flows/account/login.yml", "flows/account/logout.yml"],
  playwright: ["specs/a.spec.ts", "specs/b.spec.ts"],
  cypress: ["e2e/a.cy.ts", "e2e/b.cy.ts"],
  detox: ["e2e/test/a.e2e.ts", "e2e/test/b.e2e.ts"],
};
const FLOW_NAMES: Record<string, string> = { "flows/account/login.yml": "Login as admin" };

for (const [framework, specPaths] of Object.entries(FIXTURE_SPECS)) {
  test(`preHookFailedReport: ${framework} report matches the fixture the server's ingest test parses`, () => {
    const report = preHookFailedReport({
      framework,
      specPaths,
      ...FIXTURE_INPUT,
      maestroFlowName: (spec) => FLOW_NAMES[spec] ?? path.parse(spec).name,
    });
    const file = path.join(FIXTURES, framework === "maestro" ? "maestro.xml" : `${framework}.json`);
    assert.equal(report, fs.readFileSync(file, "utf8"));
  });
}

test("preHookFailedLease: the unit's specs are failed and its report is in the worker's shard", async () => {
  await withTmpDir(async (dir) => {
    const iterDir = path.join(dir, "iter-3");
    const lease = preHookFailedLease({
      framework: "maestro",
      iterDir,
      specPaths: ["flows/account/login.yml"],
      failure: {
        message: "pre-unit-command exited with code 3",
        outputTail: "config not writable",
      },
      at: 1_000,
      needles: [],
    });
    assert.deepEqual(
      lease.results.map((r) => [r.spec_path, r.status, r.error_message]),
      [
        [
          "flows/account/login.yml",
          "failed",
          "pre-unit-command exited with code 3; the unit did not run",
        ],
      ],
    );
    assert.equal(lease.invocation.iterDir, iterDir);
    const parts = shardJsonParts([lease.invocation]);
    assert.equal(parts.length, 1);
    const xml = fs.readFileSync(parts[0]!.absPath, "utf8");
    assert.match(
      xml,
      /<testcase id="login" name="login" classname="login" file="flows\/account\/login.yml"/,
    );
    assert.match(
      xml,
      /<failure message="pre-unit-command exited with code 3; the unit did not run">config not writable<\/failure>/,
    );
  });
});

test("maestroFlowName: the config section's name, else the file name", () => {
  const spec = "flows/account/login.yml";
  assert.equal(
    maestroFlowName("appId: x\nname: Login as admin\n---\n- launchApp\n", spec),
    "Login as admin",
  );
  assert.equal(maestroFlowName("name: 'it''s quoted'\r\n---\r\n", spec), "it's quoted");
  assert.equal(maestroFlowName('name: "double" \n---\n', spec), "double");
  assert.equal(maestroFlowName("name: plain # note\n---\n", spec), "plain");
  assert.equal(maestroFlowName("appId: x\n---\n- name: not the config\n", spec), "login");
  assert.equal(maestroFlowName("- launchApp\n", spec), "login");
  assert.equal(maestroFlowName(null, spec), "login");
});

test("maestroFlowName: reads the name as a YAML scalar, quotes, escapes and comments included", () => {
  const spec = "flows/account/login.yml";
  const name = (value: string) =>
    maestroFlowName(`appId: x\nname: ${value}\n---\n- launchApp\n`, spec);
  assert.equal(name('"Login" # note'), "Login");
  assert.equal(name("'it''s' # note"), "it's");
  assert.equal(name('"Tab\\there \\"q\\" \\u00e9\\x41\\\\"'), 'Tab\there "q" \u00e9A\\');
  assert.equal(name('"a # not a comment"'), "a # not a comment");
  assert.equal(name("a#b"), "a#b");
  assert.equal(name("plain words\t# note"), "plain words");
  for (const unusable of [
    "~",
    "null",
    "",
    "[a, b]",
    "{a: b}",
    "- x",
    "|",
    "&anchor x",
    "!!str x",
    '"unterminated',
    '"x" trailing',
    '"bad \\q escape"',
  ]) {
    assert.equal(name(unusable), "login", unusable);
  }
});

test("preHookFailedLease: the hook output is redacted before it is put in the report, whatever its encoding", async () => {
  const secret = 'pa"ss\\word-0123';
  await withTmpDir(async (dir) => {
    for (const framework of ["maestro", "playwright"]) {
      const lease = preHookFailedLease({
        framework,
        iterDir: path.join(dir, framework),
        specPaths: ["flows/a.yml"],
        failure: {
          message: "pre-unit-command exited with code 3",
          outputTail: `server said ${JSON.stringify({ password: secret })}`,
        },
        at: 1_000,
        needles: redactionNeedles([secret]),
      });
      const report = fs.readFileSync(lease.invocation.playwrightJsonPath, "utf8");
      assert.equal(report.includes("word-0123"), false, `${framework}: ${report}`);
      assert.match(report, /\[REDACTED\]/);
    }
  });
});

test("preHookFailedLease: a report it can't write leaves the failed results and no invocation, without throwing", async () => {
  await withTmpDir(async (dir) => {
    const iterDir = path.join(dir, "iter-1");
    fs.mkdirSync(iterDir);
    // A pre hook that broke its own output dir before failing.
    fs.chmodSync(iterDir, 0o500);
    try {
      const lease = preHookFailedLease({
        framework: "maestro",
        iterDir,
        specPaths: ["flows/a.yml"],
        failure: { message: "pre-unit-command exited with code 1" },
        at: 1_000,
        needles: [],
      });
      assert.equal(lease.invocation, undefined);
      assert.deepEqual(
        lease.results.map((r) => [r.spec_path, r.status]),
        [["flows/a.yml", "failed"]],
      );
    } finally {
      fs.chmodSync(iterDir, 0o700);
    }
  });
});
