import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { aggregateSpec, mapStatus, runUnit } from "./playwright.ts";

test("mapStatus: maps Playwright and canonical statuses fail-closed", () => {
  assert.equal(mapStatus("passed"), "passed");
  assert.equal(mapStatus("expected"), "passed");
  assert.equal(mapStatus("flaky"), "flaky");
  assert.equal(mapStatus("skipped"), "skipped");
  assert.equal(mapStatus("pending"), "skipped");
  assert.equal(mapStatus("failed"), "failed");
  assert.equal(mapStatus("unexpected"), "failed");
  assert.equal(mapStatus("timedOut"), "timedOut");
  assert.equal(mapStatus("interrupted"), "interrupted");
  assert.equal(mapStatus(""), "skipped");
  assert.equal(mapStatus("unknown"), "failed");
  assert.equal(mapStatus(undefined), "skipped");
});

test("aggregateSpec: normal passed spec", () => {
  const { result } = aggregateSpec(
    {
      suites: [
        {
          file: "specs/login.spec.ts",
          title: "login.spec.ts",
          specs: [
            {
              title: "logs in",
              tests: [{ status: "expected", results: [{ status: "passed", duration: 120 }] }],
            },
          ],
        },
      ],
    },
    "specs/login.spec.ts",
    50,
  );
  assert.equal(result.status, "passed");
  assert.equal(result.actual_duration_ms, 120);
  assert.equal(result.test_cases.length, 1);
  assert.equal(result.test_cases[0]!.status, "passed");
});

test("aggregateSpec: flaky retry chain (fail then pass, and test.fail() pass then fail)", () => {
  const { result } = aggregateSpec(
    {
      suites: [
        {
          file: "specs/flaky.spec.ts",
          specs: [
            {
              title: "retries then passes",
              tests: [
                {
                  status: "flaky",
                  results: [
                    { status: "failed", retry: 0, duration: 10 },
                    { status: "passed", retry: 1, duration: 20 },
                  ],
                },
              ],
            },
            {
              title: "test.fail() passes then fails",
              tests: [
                {
                  status: "flaky",
                  results: [
                    { status: "passed", retry: 0, duration: 15 },
                    { status: "failed", retry: 1, duration: 25 },
                  ],
                },
              ],
            },
          ],
        },
      ],
    },
    "specs/flaky.spec.ts",
    50,
  );
  assert.equal(result.status, "flaky");
  assert.equal(result.test_cases.length, 4);
});

test("aggregateSpec: test.fail() timedOut then failed fails like the server's per-test rollup", () => {
  // Playwright calls this "flaky" (the second attempt met expectedStatus), but
  // test_cases carry only timedOut and failed, which tsio_test_verdict rolls up
  // to failed. The spec must not report a passing status the counts contradict.
  const { result } = aggregateSpec(
    {
      suites: [
        {
          file: "specs/expected-fail.spec.ts",
          specs: [
            {
              title: "test.fail() times out then fails",
              tests: [
                {
                  status: "flaky",
                  results: [
                    { status: "timedOut", retry: 0, duration: 15 },
                    { status: "failed", retry: 1, duration: 25 },
                  ],
                },
              ],
            },
          ],
        },
      ],
    },
    "specs/expected-fail.spec.ts",
    50,
  );
  assert.equal(result.status, "timedOut");
  assert.deepEqual(
    result.test_cases.map((c) => c.status),
    ["timedOut", "failed"],
  );
});

test("aggregateSpec: timedOut, interrupted, and unknown statuses fail spec", () => {
  for (const [raw, want] of [
    ["timedOut", "timedOut"],
    ["interrupted", "interrupted"],
    ["unknown", "failed"],
  ] as const) {
    const { result } = aggregateSpec(
      {
        suites: [
          {
            file: "specs/err.spec.ts",
            specs: [
              {
                title: "errs",
                tests: [{ results: [{ status: raw, duration: 30 }] }],
              },
            ],
          },
        ],
      },
      "specs/err.spec.ts",
      10,
    );
    assert.equal(result.status, want);
    assert.equal(result.test_cases[0]!.status, want);
  }
});

test("aggregateSpec: test.skip() and pending produce skipped spec with test cases", () => {
  const { result } = aggregateSpec(
    {
      suites: [
        {
          file: "specs/skip.spec.ts",
          specs: [
            {
              title: "skipped test",
              tests: [{ status: "skipped", results: [{ status: "skipped", duration: 0 }] }],
            },
            {
              title: "pending test",
              tests: [{ status: "skipped", results: [{ status: "pending", duration: 0 }] }],
            },
          ],
        },
      ],
    },
    "specs/skip.spec.ts",
    10,
  );
  assert.equal(result.status, "skipped");
  assert.equal(result.test_cases.length, 2);
  assert.equal(result.test_cases[0]!.status, "skipped");
  assert.equal(result.test_cases[1]!.status, "skipped");
});

const NO_TESTS_FOUND = {
  message:
    'Error: No tests found.\nMake sure that arguments are regular expressions matching test files.\nYou may need to escape symbols like "$" or "*" and quote the arguments.',
};

test("aggregateSpec: zero tests with a load error (spec-did-not-run) emits failed", () => {
  const { result } = aggregateSpec(
    {
      suites: [],
      errors: [
        { message: "SyntaxError: specs/broken.spec.ts: Unexpected token (2:30)" },
        NO_TESTS_FOUND,
      ],
    },
    "specs/broken.spec.ts",
    50,
  );
  assert.equal(result.status, "failed");
  assert.equal(result.error_message, "spec-did-not-run");
  assert.deepEqual(result.test_cases, []);
});

test("aggregateSpec: suite present, specs: [], no errors emits failed", () => {
  const { result } = aggregateSpec(
    { suites: [{ file: "specs/empty.spec.ts", title: "empty.spec.ts", specs: [] }] },
    "specs/empty.spec.ts",
    50,
  );
  assert.equal(result.status, "failed");
  assert.equal(result.error_message, "spec-did-not-run");
  assert.deepEqual(result.test_cases, []);
});

test("aggregateSpec: no suites and no errors emits failed", () => {
  const { result } = aggregateSpec({ suites: [], errors: [] }, "specs/gone.spec.ts", 50);
  assert.equal(result.status, "failed");
});

test("aggregateSpec: spec excluded by the project (only No tests found) emits skipped", () => {
  const { result } = aggregateSpec(
    { suites: [], errors: [NO_TESTS_FOUND] },
    "specs/functional/subpath/search.spec.ts",
    50,
  );
  assert.equal(result.status, "skipped");
  assert.equal(result.error_message, "excluded by project (no tests found)");
  assert.deepEqual(result.test_cases, []);
});

test("aggregateSpec: spec with no tests batched with a spec that ran emits failed (no errors to prove exclusion)", () => {
  const { result } = aggregateSpec(
    {
      suites: [
        {
          file: "functional/ok/ok.spec.ts",
          title: "functional/ok/ok.spec.ts",
          specs: [{ title: "ok", tests: [{ results: [{ status: "passed", duration: 5 }] }] }],
        },
      ],
      errors: [],
    },
    "specs/functional/subpath/search.spec.ts",
    50,
  );
  assert.equal(result.status, "failed");
  assert.deepEqual(result.test_cases, []);
});

function runUnitWithFakeNpx(script: string, seedStale: boolean) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "pw-rununit-"));
  const bin = path.join(root, "bin");
  const playwrightDir = path.join(root, "pw");
  const resultsDir = path.join(playwrightDir, "results");
  fs.mkdirSync(bin);
  fs.mkdirSync(path.join(resultsDir, "reporter"), { recursive: true });
  if (seedStale) {
    fs.writeFileSync(
      path.join(resultsDir, "reporter", "results.json"),
      JSON.stringify({ suites: [], errors: [NO_TESTS_FOUND] }),
    );
  }
  fs.writeFileSync(path.join(bin, "npx"), `#!/bin/sh\n${script}\n`, { mode: 0o755 });
  const oldPath = process.env.PATH;
  process.env.PATH = `${bin}${path.delimiter}${oldPath}`;
  const run = runUnit(
    {
      playwrightDir,
      resultsDir,
      workerArtifacts: path.join(root, "artifacts"),
      playwrightRetries: 0,
      playwrightProject: "chrome",
    },
    1,
    ["specs/a.spec.ts"],
  ).finally(() => {
    process.env.PATH = oldPath;
  });
  return { run, root };
}

test("runUnit: a crashed run does not reuse a stale results.json and reports failed", async () => {
  const { run, root } = runUnitWithFakeNpx("exit 1", true);
  try {
    const out = await run;
    assert.equal(out.results.length, 1);
    assert.equal(out.results[0]!.status, "failed");
    assert.match(out.results[0]!.error_message ?? "", /no results\.json/);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("runUnit: reads the results.json the run wrote", async () => {
  const { run, root } = runUnitWithFakeNpx(
    `mkdir -p results/reporter\necho '{"suites":[{"file":"specs/a.spec.ts","specs":[{"title":"t","tests":[{"results":[{"status":"passed","duration":5}]}]}]}]}' > results/reporter/results.json`,
    true,
  );
  try {
    const out = await run;
    assert.equal(out.results[0]!.status, "passed");
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});
