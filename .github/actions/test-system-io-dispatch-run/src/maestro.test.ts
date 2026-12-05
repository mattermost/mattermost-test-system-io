import { test } from "node:test";
import { LEASE_TIMEOUT_LABEL } from "./lease.ts";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import {
  aggregateMaestroReport,
  collectMaestroScreenshots,
  maestroSpecResult,
  maestroTestArgs,
  maestroStatus,
  parseMaestroEnv,
  parseMaestroEnvFile,
} from "./maestro.ts";

function withTmpDir(fn: (dir: string) => void): void {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "maestro-run-"));
  try {
    fn(dir);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

test("maestroStatus: maps Maestro's JUnit status vocabulary to the closed TestStatus union", () => {
  assert.equal(maestroStatus("SUCCESS"), "passed");
  assert.equal(maestroStatus("PASSED"), "passed");
  assert.equal(maestroStatus("FAILED"), "failed");
  assert.equal(maestroStatus("ERROR"), "failed");
  assert.equal(maestroStatus("SKIPPED"), "skipped");
  assert.equal(maestroStatus("WARNING"), "skipped");
  assert.equal(maestroStatus("CANCELED"), "interrupted");
  assert.equal(maestroStatus("STOPPED"), "interrupted");
  assert.equal(maestroStatus("RUNNING"), "interrupted");
  assert.equal(maestroStatus("PENDING"), "interrupted");
  assert.equal(maestroStatus(undefined), "interrupted");
  assert.equal(maestroStatus("something-unknown"), "interrupted");
});

test("aggregateMaestroReport: a passing flow -> spec status passed, duration from time (seconds -> ms)", () => {
  const xml = `<testsuites>
  <testsuite name="Test Suite" device="detox_pixel_8_api_35" tests="1" failures="0" time="118.0">
    <testcase id="clock_display" name="clock_display" classname="clock_display" file="detox/maestro/flows/timezone/clock_display.yml" time="118.0" status="SUCCESS">
      <properties>
        <property name="tags" value="MM-T1325"/>
      </properties>
    </testcase>
  </testsuite>
</testsuites>`;
  const result = aggregateMaestroReport(xml, "detox/maestro/flows/timezone/clock_display.yml");
  assert.equal(result.status, "passed");
  assert.equal(result.actual_duration_ms, 118000);
  assert.equal(result.test_cases.length, 1);
  assert.equal(result.test_cases[0]!.title, "clock_display");
  assert.equal(result.test_cases[0]!.status, "passed");
  assert.equal(result.error_message, undefined);
});

test("aggregateMaestroReport: a failing flow surfaces the <failure> message and marks the spec failed", () => {
  const xml = `<testsuites>
  <testsuite name="Test Suite" device="ios-simulator" tests="1" failures="1" time="42.5">
    <testcase id="join_call" name="join_call" classname="join_call" file="detox/maestro/flows/calls/join_call.yml" time="42.5" status="FAILED">
      <failure message="element not found: Join Call button">assertVisible failed at step 4</failure>
    </testcase>
  </testsuite>
</testsuites>`;
  const result = aggregateMaestroReport(xml, "detox/maestro/flows/calls/join_call.yml");
  assert.equal(result.status, "failed");
  assert.equal(result.actual_duration_ms, 42500);
  assert.equal(result.error_message, "element not found: Join Call button");
  assert.equal(result.test_cases[0]!.status, "failed");
  assert.equal(result.test_cases[0]!.error_message, "element not found: Join Call button");
});

test("aggregateMaestroReport: ERROR status maps to failed even without a <failure> element", () => {
  const xml = `<testsuites>
  <testsuite name="Test Suite" tests="1" failures="0" errors="1" time="5.0">
    <testcase id="flaky_flow" name="flaky_flow" classname="flaky_flow" time="5.0" status="ERROR"/>
  </testsuite>
</testsuites>`;
  const result = aggregateMaestroReport(xml, "detox/maestro/flows/misc/flaky_flow.yml");
  assert.equal(result.status, "failed");
  assert.equal(result.test_cases[0]!.status, "failed");
});

test("aggregateMaestroReport: empty testsuites -> spec-level skipped, no test_cases", () => {
  const xml = `<testsuites></testsuites>`;
  const result = aggregateMaestroReport(xml, "detox/maestro/flows/timezone/clock_display.yml");
  assert.equal(result.status, "skipped");
  assert.equal(result.actual_duration_ms, 0);
  assert.deepEqual(result.test_cases, []);
});

test("aggregateMaestroReport: missing time attribute falls back to 0", () => {
  const xml = `<testsuites>
  <testsuite name="Test Suite" tests="1" failures="0">
    <testcase id="no_time" name="no_time" classname="no_time" status="SUCCESS"/>
  </testsuite>
</testsuites>`;
  const result = aggregateMaestroReport(xml, "detox/maestro/flows/misc/no_time.yml");
  assert.equal(result.test_cases[0]!.duration_ms, 0);
});

test("collectMaestroScreenshots: every image under the invocation's artifacts dir attaches to the single spec_path", () => {
  withTmpDir((dir) => {
    fs.mkdirSync(path.join(dir, "screenshots"), { recursive: true });
    fs.writeFileSync(path.join(dir, "screenshots", "join_call-1.png"), "");
    fs.writeFileSync(path.join(dir, "join_call-2.jpg"), "");
    fs.writeFileSync(path.join(dir, "notes.txt"), "");
    const bySpec = collectMaestroScreenshots(dir, "detox/maestro/flows/calls/join_call.yml");
    assert.deepEqual(Object.keys(bySpec), ["detox/maestro/flows/calls/join_call.yml"]);
    assert.equal(bySpec["detox/maestro/flows/calls/join_call.yml"]!.length, 2);
  });
});

test("collectMaestroScreenshots: missing artifacts directory returns empty map", () => {
  withTmpDir((dir) => {
    const bySpec = collectMaestroScreenshots(
      path.join(dir, "does-not-exist"),
      "detox/maestro/flows/calls/join_call.yml",
    );
    assert.deepEqual(bySpec, {});
  });
});

test("parseMaestroEnv: parses one KEY=VALUE pair per line", () => {
  const env = parseMaestroEnv("SITE_1_URL=https://example.com\nTEST_USER_EMAIL=a@b.com\n");
  assert.deepEqual(env, { SITE_1_URL: "https://example.com", TEST_USER_EMAIL: "a@b.com" });
});

test("parseMaestroEnv: ignores blank lines and lines without =", () => {
  const env = parseMaestroEnv("SITE_1_URL=https://example.com\n\nnotakeyvalue\n  \n");
  assert.deepEqual(env, { SITE_1_URL: "https://example.com" });
});

test("parseMaestroEnv: only the first = splits key from value", () => {
  const env = parseMaestroEnv("ADMIN_TOKEN=abc=def==");
  assert.deepEqual(env, { ADMIN_TOKEN: "abc=def==" });
});

test("parseMaestroEnv: empty input returns empty object", () => {
  assert.deepEqual(parseMaestroEnv(""), {});
});

test("maestroSpecResult: a flow that exited without JUnit is interrupted with its exit code and last output", () => {
  withTmpDir((dir) => {
    const result = maestroSpecResult(
      { status: 1, signal: null, timedOut: false, outputTail: "\nUnable to launch app\n" },
      "flows/a.yml",
      path.join(dir, "maestro-batch.xml"),
      1500,
      540_000,
    );
    assert.equal(result.status, "interrupted");
    assert.equal(
      result.error_message,
      "maestro exited with code 1 without writing its JUnit report",
    );
    assert.equal(result.error_stack, "Unable to launch app");
  });
});

test("maestroSpecResult: a timed-out flow is interrupted and names maestro-timeout-ms", () => {
  withTmpDir((dir) => {
    const result = maestroSpecResult(
      { status: null, signal: "SIGKILL", timedOut: true, outputTail: "" },
      "flows/a.yml",
      path.join(dir, "maestro-batch.xml"),
      9000,
      9000,
    );
    assert.equal(result.status, "interrupted");
    assert.equal(result.actual_duration_ms, 9000);
    assert.match(result.error_message ?? "", /timed out after 9000ms \(maestro-timeout-ms\)/);
    assert.equal(result.error_stack, undefined);
  });
});

test("maestroSpecResult: a flow cut short by its lease is interrupted and names the lease", () => {
  withTmpDir((dir) => {
    const result = maestroSpecResult(
      { status: null, signal: "SIGKILL", timedOut: true, outputTail: "" },
      "flows/a.yml",
      path.join(dir, "maestro-batch.xml"),
      4000,
      4000,
      LEASE_TIMEOUT_LABEL,
    );
    assert.equal(result.status, "interrupted");
    assert.match(
      result.error_message ?? "",
      /timed out after 4000ms \(the unit's lease, lease-timeout-ms\)/,
    );
  });
});

test("maestroSpecResult: an unparseable JUnit is interrupted with the parse error", () => {
  withTmpDir((dir) => {
    const junit = path.join(dir, "maestro-batch.xml");
    fs.writeFileSync(junit, "<<");
    const result = maestroSpecResult(
      { status: null, signal: "SIGTERM", timedOut: false, outputTail: "bye" },
      "flows/a.yml",
      junit,
      10,
      540_000,
    );
    assert.equal(result.status, "interrupted");
    assert.match(
      result.error_message ?? "",
      /^maestro was killed by SIGTERM; its JUnit report could not be parsed/,
    );
    assert.equal(result.error_stack, "bye");
  });
});

test("maestroSpecResult: a JUnit report is the result, whatever the exit code", () => {
  withTmpDir((dir) => {
    const junit = path.join(dir, "maestro-batch.xml");
    fs.writeFileSync(
      junit,
      '<testsuites><testsuite><testcase name="a" time="1" status="FAILED"><failure message="boom"/></testcase></testsuite></testsuites>',
    );
    const result = maestroSpecResult(
      { status: 1, signal: null, timedOut: false, outputTail: "noise" },
      "flows/a.yml",
      junit,
      10,
      540_000,
    );
    assert.equal(result.status, "failed");
    assert.equal(result.error_message, "boom");
  });
});

test("maestroTestArgs: keeps Maestro's debug output in the iteration's debug dir", () => {
  const args = maestroTestArgs(
    { maestroDevice: "emulator-5554", maestroPlatform: "android", maestroEnv: { A: "1" } },
    {
      junitOutputPath: "/w/iter-0/maestro-batch.xml",
      artifactsDir: "/w/iter-0/artifacts",
      debugDir: "/w/iter-0/debug",
      specPath: "flows/a.yml",
    },
  );
  assert.deepEqual(args, [
    "test",
    "--device",
    "emulator-5554",
    "--platform",
    "android",
    "--env",
    "A=1",
    "--format",
    "junit",
    "--output",
    "/w/iter-0/maestro-batch.xml",
    "--test-output-dir",
    "/w/iter-0/artifacts",
    "--debug-output",
    "/w/iter-0/debug",
    "--flatten-debug-output",
    "flows/a.yml",
  ]);
});

test("collectMaestroScreenshots: takes images from the artifacts and debug dirs", () => {
  withTmpDir((dir) => {
    fs.mkdirSync(path.join(dir, "artifacts"), { recursive: true });
    fs.mkdirSync(path.join(dir, "debug"), { recursive: true });
    fs.writeFileSync(path.join(dir, "artifacts", "step.png"), "x");
    fs.writeFileSync(path.join(dir, "debug", "screenshot-failed.png"), "x");
    fs.writeFileSync(path.join(dir, "debug", "maestro.log"), "x");
    const bySpec = collectMaestroScreenshots(
      [path.join(dir, "artifacts"), path.join(dir, "debug")],
      "flows/a.yml",
    );
    assert.deepEqual((bySpec["flows/a.yml"] ?? []).map((f) => path.relative(dir, f)).sort(), [
      "artifacts/step.png",
      "debug/screenshot-failed.png",
    ]);
  });
});

test("parseMaestroEnvFile: reads the export KEY='value' lines a seed script writes", () => {
  const env = parseMaestroEnvFile(
    [
      "#!/bin/bash",
      "# Auto-generated by fixtures/seed.ts — do not edit",
      "export SITE_1_URL='https://example.com'",
      "export TEST_USER_PASSWORD='it'\\''s a $ecret'",
      'TEST_TEAM_NAME="team \\"one\\""',
      "EMPTY=",
      "PLAIN=a\\ b # trailing comment",
      "",
    ].join("\r\n"),
  );
  assert.deepEqual(env, {
    SITE_1_URL: "https://example.com",
    TEST_USER_PASSWORD: "it's a $ecret",
    TEST_TEAM_NAME: 'team "one"',
    EMPTY: "",
    PLAIN: "a b",
  });
});

test("parseMaestroEnvFile: keeps an escaped or quoted trailing space and drops bare trailing whitespace", () => {
  const env = parseMaestroEnvFile(
    ["  ESCAPED=pass\\ ", "QUOTED='pass  '", "BARE=pass \t", "COMMENTED=pass\t# note  "].join(
      "\r\n",
    ),
  );
  assert.deepEqual(env, {
    ESCAPED: "pass ",
    QUOTED: "pass  ",
    BARE: "pass",
    COMMENTED: "pass",
  });
});

test("parseMaestroEnvFile: refuses what only a shell would resolve, naming the line", () => {
  assert.throws(() => parseMaestroEnvFile("A=1\nB=$HOME\n"), /line 2 \(B\): expansions/);
  assert.throws(() => parseMaestroEnvFile('A="x$(id)"'), /line 1 \(A\): expansions/);
  assert.throws(() => parseMaestroEnvFile("A='open"), /unterminated single quote/);
  assert.throws(() => parseMaestroEnvFile("A=one two"), /expected a single value/);
  assert.throws(() => parseMaestroEnvFile("echo hi"), /line 1: expected KEY=VALUE/);
});
