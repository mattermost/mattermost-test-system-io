import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { redactionNeedles } from "./redact.ts";
import { shardJsonParts, shardScreenshotParts, uniqueName } from "./shard.ts";
import { deadlineLease } from "./spawn.ts";

/** A fresh worker-artifacts dir, removed when the test ends. */
function artifacts(t: { after: (fn: () => void) => void }): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "tsio-shard-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

const SPECS = ["specs/functional/channels/a.spec.ts", "specs/functional/channels/b.spec.ts"];

for (const framework of ["playwright", "cypress"] as const) {
  test(`deadline: a ${framework} worker whose only lease was killed still uploads a report`, (t) => {
    const iterDir = path.join(artifacts(t), "iter-1");
    // runUnit's deadline path: the spec was killed before it wrote any report.
    const lease = deadlineLease({
      framework,
      iterDir,
      specPaths: SPECS,
      startedAt: 1_000,
      endedAt: 61_000,
    });

    // The orchestration still learns every spec of the lease is interrupted, so another worker retests it.
    assert.deepEqual(
      lease.results.map((r) => [r.spec_path, r.status, r.actual_duration_ms]),
      SPECS.map((s) => [s, "interrupted", 60_000]),
    );
    // The shard has a report to register (json_files is not empty), so the group gets this worker's shard.
    const parts = shardJsonParts([lease.invocation]);
    assert.equal(parts.length, 1);
    assert.equal(parts[0]!.relPath, "playwright-results.json");
    assert.ok(parts[0]!.size > 0);

    // The report is the framework's own format, with no test in it: the retest's shard carries the specs'
    // real results, and nothing here can read as a failure after the retest passes.
    const report = JSON.parse(fs.readFileSync(parts[0]!.absPath, "utf8"));
    if (framework === "playwright") {
      assert.deepEqual(report.suites, []);
      assert.equal(
        report.stats.expected + report.stats.unexpected + report.stats.flaky + report.stats.skipped,
        0,
      );
    } else {
      assert.deepEqual(report.results, []);
      assert.equal(report.stats.tests, 0);
      assert.equal(report.stats.start, new Date(1_000).toISOString());
      assert.equal(report.stats.end, new Date(61_000).toISOString());
    }
    assert.deepEqual(report.killedAtDeadline.specs, SPECS);
    assert.match(report.killedAtDeadline.reason, /killed at worker deadline/);
  });
}

test("shard: a killed lease after reported ones adds its empty report to theirs", (t) => {
  const root = artifacts(t);
  const earlier = path.join(root, "iter-1", "results", "reporter", "results.json");
  fs.mkdirSync(path.dirname(earlier), { recursive: true });
  fs.writeFileSync(
    earlier,
    JSON.stringify({ suites: [{ title: "a.spec.ts", file: "a.spec.ts", specs: [] }] }),
  );
  const killed = deadlineLease({
    framework: "playwright",
    iterDir: path.join(root, "iter-2"),
    specPaths: ["b.spec.ts"],
    startedAt: 0,
    endedAt: 5,
  });
  const parts = shardJsonParts([
    { specPath: "a.spec.ts", iterDir: path.join(root, "iter-1"), playwrightJsonPath: earlier },
    killed.invocation,
  ]);
  assert.deepEqual(
    parts.map((p) => [p.absPath, p.relPath]),
    [
      [earlier, "playwright-results-0.json"],
      [killed.invocation.playwrightJsonPath, "playwright-results-1.json"],
    ],
  );
});

test("shard: a listed report missing on disk is left out, and the names reflect what uploads", (t) => {
  const root = artifacts(t);
  const present = path.join(root, "present.json");
  fs.writeFileSync(present, "{}");
  const parts = shardJsonParts([
    {
      specPath: "a",
      iterDir: root,
      playwrightJsonPath: path.join(root, "missing.json"),
      additionalJsonPaths: [present],
    },
  ]);
  assert.deepEqual(
    parts.map((p) => p.relPath),
    ["playwright-results.json"],
  );
});

test("shard: screenshot names have the redact values scrubbed out, and the images upload unchanged", (t) => {
  const root = artifacts(t);
  const secret = "seeded-password-0123";
  const shot = (iter: string, rel: string) => {
    const abs = path.join(root, iter, "results", "output", ...rel.split("/"));
    fs.mkdirSync(path.dirname(abs), { recursive: true });
    fs.writeFileSync(abs, `png ${secret}`);
    return abs;
  };
  const a = shot("iter-1", `login-as-${secret}-chromium/test-failed-1.png`);
  const b = shot("iter-2", `other-chromium/${secret}.jpg`);
  shot("iter-2", "other-chromium/trace.zip");
  const inv = (iter: string) => ({
    specPath: `${iter}.spec.ts`,
    iterDir: path.join(root, iter, "results"),
    playwrightJsonPath: path.join(root, iter, "results", "reporter", "results.json"),
  });

  const parts = shardScreenshotParts([inv("iter-1"), inv("iter-2")], redactionNeedles([secret]));
  assert.deepEqual(
    parts.map((p) => [p.absPath, p.relPath, p.contentType]),
    [
      [a, "iter-0/login-as-[REDACTED]-chromium/test-failed-1.png", "image/png"],
      [b, "iter-1/other-chromium/[REDACTED].jpg", "image/jpeg"],
    ],
  );
  assert.equal(fs.readFileSync(a, "utf8"), `png ${secret}`);
});

test("shard: screenshots that redact to the same name still upload under distinct names", (t) => {
  const root = artifacts(t);
  const out = path.join(root, "iter-1", "results", "output", "login");
  fs.mkdirSync(out, { recursive: true });
  for (const name of [
    "login-alpha-secret-0123.png",
    "login-beta-secret-0123.png",
    "login-[REDACTED].png",
  ]) {
    fs.writeFileSync(path.join(out, name), name);
  }
  const parts = shardScreenshotParts(
    [
      {
        specPath: "a.spec.ts",
        iterDir: path.join(root, "iter-1", "results"),
        playwrightJsonPath: path.join(root, "nope.json"),
      },
    ],
    redactionNeedles(["alpha-secret-0123", "beta-secret-0123"]),
  );
  const names = parts.map((p) => p.relPath);
  assert.equal(parts.length, 3);
  assert.equal(new Set(names).size, 3, names.join(", "));
  assert.ok(
    names.every((n) => /^login\/login-\[REDACTED\](-\d+)?\.png$/.test(n)),
    names.join(", "),
  );
  assert.equal(names.join(",").includes("secret-0123"), false);
});

test("uniqueName: a taken name gets the first free -<n> before its extension", () => {
  const used = new Set<string>();
  assert.equal(uniqueName("a/shot.png", used), "a/shot.png");
  assert.equal(uniqueName("a/shot.png", used), "a/shot-2.png");
  used.add("a/shot-3.png");
  assert.equal(uniqueName("a/shot.png", used), "a/shot-4.png");
  assert.equal(uniqueName("a.b/noext", used), "a.b/noext");
  assert.equal(uniqueName("a.b/noext", used), "a.b/noext-2");
});
