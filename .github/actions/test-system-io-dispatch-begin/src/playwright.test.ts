import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import {
  discoverPlaywrightSpecs,
  readPlaywrightSpecConfig,
  readPlaywrightSpecTags,
  sortPlaywrightSpecsByTags,
  selectPlaywrightSpecs,
  excludePlaywrightSpecs,
  parseSpecPatterns,
} from "./playwright.ts";
import { orderLongestFirst } from "./durations.ts";

function withTmpDir(fn: (dir: string) => void): void {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pw-discover-"));
  try {
    fn(dir);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

function writeFile(root: string, relPath: string, body: string): void {
  const abs = path.join(root, relPath);
  fs.mkdirSync(path.dirname(abs), { recursive: true });
  fs.writeFileSync(abs, body);
}

// ── readPlaywrightSpecConfig ────────────────────────────────────────────

test("readPlaywrightSpecConfig: reads testDir, falls back to default testMatch", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `
import {defineConfig} from '@playwright/test';
export default defineConfig({
  testDir: 'specs',
  projects: [
    {name: 'setup', testMatch: /test_setup\\.ts/},
    {name: 'chrome', use: {}, dependencies: ['setup']},
  ],
});
`,
    );
    const cfg = readPlaywrightSpecConfig(dir);
    assert.equal(cfg.testDir, path.resolve(dir, "specs"));
    assert.deepEqual(cfg.testMatch, ["**/*.{spec,test}.{ts,tsx,js,jsx,mjs,cjs,mts,cts}"]);
  });
});

test("readPlaywrightSpecConfig: explicit testMatch (single string) wins over default", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `
export default {
  testDir: 'tests',
  testMatch: '**/*.spec.ts',
};
`,
    );
    const cfg = readPlaywrightSpecConfig(dir);
    assert.equal(cfg.testDir, path.resolve(dir, "tests"));
    assert.deepEqual(cfg.testMatch, ["**/*.spec.ts"]);
  });
});

test("readPlaywrightSpecConfig: array testMatch", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `
export default {
  testDir: 'specs',
  testMatch: ['**/*.spec.ts', '**/*.e2e.ts'],
};
`,
    );
    const cfg = readPlaywrightSpecConfig(dir);
    assert.deepEqual(cfg.testMatch, ["**/*.spec.ts", "**/*.e2e.ts"]);
  });
});

test("readPlaywrightSpecConfig: no config file falls back to defaults", () => {
  withTmpDir((dir) => {
    const cfg = readPlaywrightSpecConfig(dir);
    assert.equal(cfg.testDir, path.resolve(dir, "."));
    assert.deepEqual(cfg.testMatch, ["**/*.{spec,test}.{ts,tsx,js,jsx,mjs,cjs,mts,cts}"]);
  });
});

test("readPlaywrightSpecConfig: per-project testMatch ignored at top level", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `
export default {
  testDir: 'specs',
  projects: [
    {name: 'a', testMatch: '**/*.alpha.spec.ts'},
    {name: 'b', testMatch: '**/*.beta.spec.ts'},
  ],
};
`,
    );
    const cfg = readPlaywrightSpecConfig(dir);
    // Top-level testMatch is unset, so we use the default — NOT the
    // per-project values, which only gate `--project=` invocations.
    assert.deepEqual(cfg.testMatch, ["**/*.{spec,test}.{ts,tsx,js,jsx,mjs,cjs,mts,cts}"]);
  });
});

// ── discoverPlaywrightSpecs ─────────────────────────────────────────────

test("discoverPlaywrightSpecs: globs config-declared testMatch", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default { testDir: 'specs', testMatch: '**/*.spec.ts' };`,
    );
    writeFile(dir, "specs/login.spec.ts", "// pw test");
    writeFile(dir, "specs/sub/notifications.spec.ts", "// pw test");
    writeFile(dir, "specs/utils/helper.ts", "// not a spec");
    writeFile(dir, "other/random.spec.ts", "// outside testDir");

    const out = discoverPlaywrightSpecs(dir);
    assert.deepEqual(out, ["specs/login.spec.ts", "specs/sub/notifications.spec.ts"]);
  });
});

test("discoverPlaywrightSpecs: applies excludePaths post-filter", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default { testDir: 'specs', testMatch: '**/*.spec.ts' };`,
    );
    writeFile(dir, "specs/test_setup.ts.spec.ts", "// would also match");
    writeFile(dir, "specs/login.spec.ts", "");
    writeFile(dir, "specs/test_setup.ts", "");
    writeFile(dir, "specs/visual/regression.spec.ts", "");

    const out = discoverPlaywrightSpecs(dir, ["test_setup.ts", "specs/visual/"]);
    // login passes; test_setup.ts is excluded; specs/visual/* prefix-excluded.
    assert.deepEqual(out, ["specs/login.spec.ts", "specs/test_setup.ts.spec.ts"]);
  });
});

test("discoverPlaywrightSpecs: default testMatch picks both .spec and .test files", () => {
  withTmpDir((dir) => {
    // No config file → defaults to testDir='.', testMatch the Playwright glob.
    writeFile(dir, "alpha.spec.ts", "");
    writeFile(dir, "beta.test.ts", "");
    writeFile(dir, "ignored.txt", "");

    const out = discoverPlaywrightSpecs(dir);
    assert.deepEqual([...out].sort(), ["alpha.spec.ts", "beta.test.ts"]);
  });
});

// ── readPlaywrightSpecTags ──────────────────────────────────────────────

test("readPlaywrightSpecTags: single, array, describe, quotes and multiline", () => {
  const src = `
test('a', {tag: '@one'}, async () => {});
test("b", { tag: ["@two", '@three'] }, async () => {});
test.describe('d', {
  tag: [
    '@four',
    \`@five\`,
  ],
}, () => {});
`;
  assert.deepEqual(readPlaywrightSpecTags(src), ["@one", "@two", "@three", "@four", "@five"]);
});

test("readPlaywrightSpecTags: ignores comments, strings that mention tag, and non-tag props", () => {
  const src = `
// {tag: '@commented'}
/* tag: ['@block'] */
test('title tag: "@intitle"', {annotation: '@notatag'}, async () => {});
const x = {mytag: '@nope', 'tag': '@quoted'};
obj.tag = '@assign';
`;
  assert.deepEqual(readPlaywrightSpecTags(src), ["@quoted"]);
});

test("readPlaywrightSpecTags: nested brackets and mixed identifiers keep the literals", () => {
  const src = `
test('a', {tag: ['@system_console', LICENSE_REMOVAL_TAG, ...fn(['@x'])]}, () => {});
test('b', {tag: [MY_TAG]}, () => {});
test('c', {tag: cond ? '@yes' : '@no'}, () => {});
test('d', {tag: '@after'}, () => {});
`;
  assert.deepEqual(readPlaywrightSpecTags(src), ["@system_console", "@x", "@yes", "@no", "@after"]);
});

test("readPlaywrightSpecTags: no tags and unterminated input do not throw", () => {
  assert.deepEqual(readPlaywrightSpecTags("test('a', async () => {});"), []);
  assert.deepEqual(readPlaywrightSpecTags("test('a', {tag: ['@a', "), ["@a"]);
});

// ── sortPlaywrightSpecsByTags ───────────────────────────────────────────

function sortFixture(dir: string): string[] {
  writeFile(dir, "specs/a.spec.ts", "test('a', {tag: '@plain'}, () => {});");
  writeFile(
    dir,
    "specs/b.spec.ts",
    "test('b', {tag: ['@system_console', '@license_removal']}, () => {});",
  );
  writeFile(dir, "specs/c.spec.ts", "test('c', () => {});");
  writeFile(dir, "specs/d.spec.ts", "test.describe('d', {tag: ['@slow']}, () => {});");
  writeFile(dir, "specs/e.spec.ts", "test('e', {tag: '@license_removal'}, () => {});");
  return [
    "specs/a.spec.ts",
    "specs/b.spec.ts",
    "specs/c.spec.ts",
    "specs/d.spec.ts",
    "specs/e.spec.ts",
  ];
}

test("sortPlaywrightSpecsByTags: first | middle | last keeping alphabetical order", () => {
  withTmpDir((dir) => {
    const specs = sortFixture(dir);
    const out = sortPlaywrightSpecsByTags(dir, specs, {
      sortFirst: ["@slow"],
      sortLast: ["@license_removal"],
    });
    assert.deepEqual(out, [
      "specs/d.spec.ts",
      "specs/a.spec.ts",
      "specs/c.spec.ts",
      "specs/b.spec.ts",
      "specs/e.spec.ts",
    ]);
  });
});

test("sortPlaywrightSpecsByTags: duration ordering applies within each group only", () => {
  withTmpDir((dir) => {
    const specs = sortFixture(dir);
    const durations = new Map<string, number>([
      ["specs/e.spec.ts", 1],
      ["specs/b.spec.ts", 100],
      ["specs/c.spec.ts", 5000],
      ["specs/a.spec.ts", 10],
    ]);
    const out = sortPlaywrightSpecsByTags(
      dir,
      specs,
      { sortFirst: ["@slow"], sortLast: ["@license_removal"] },
      (b) => orderLongestFirst(b, (s) => s, durations),
    );
    assert.deepEqual(out, [
      "specs/d.spec.ts",
      "specs/c.spec.ts",
      "specs/a.spec.ts",
      "specs/b.spec.ts",
      "specs/e.spec.ts",
    ]);
  });
});

test("sortPlaywrightSpecsByTags: one group per tag, in list order, for both lists", () => {
  withTmpDir((dir) => {
    writeFile(dir, "specs/a.spec.ts", "test('a', {tag: '@plain'}, () => {});");
    writeFile(dir, "specs/b.spec.ts", "test('b', {tag: '@mfa'}, () => {});");
    writeFile(dir, "specs/c.spec.ts", "test('c', {tag: '@domain'}, () => {});");
    writeFile(dir, "specs/d.spec.ts", "test('d', {tag: '@license'}, () => {});");
    writeFile(dir, "specs/e.spec.ts", "test('e', {tag: '@email'}, () => {});");
    writeFile(dir, "specs/f.spec.ts", "test('f', {tag: '@slow'}, () => {});");
    writeFile(dir, "specs/g.spec.ts", "test('g', {tag: '@fast'}, () => {});");
    const specs = ["a", "b", "c", "d", "e", "f", "g"].map((n) => `specs/${n}.spec.ts`);
    const out = sortPlaywrightSpecsByTags(dir, specs, {
      sortFirst: ["@fast", "@slow"],
      sortLast: ["@domain", "@email", "@mfa", "@license"],
    });
    // Specs of an earlier listed tag dispatch earlier, whatever their file names
    assert.deepEqual(out, [
      "specs/g.spec.ts",
      "specs/f.spec.ts",
      "specs/a.spec.ts",
      "specs/c.spec.ts",
      "specs/e.spec.ts",
      "specs/b.spec.ts",
      "specs/d.spec.ts",
    ]);
  });
});

test("sortPlaywrightSpecsByTags: a spec with several listed tags goes with its latest (last) or earliest (first)", () => {
  withTmpDir((dir) => {
    writeFile(dir, "specs/a.spec.ts", "test('a', {tag: ['@email', '@mfa']}, () => {});");
    writeFile(dir, "specs/b.spec.ts", "test('b', {tag: '@email'}, () => {});");
    writeFile(dir, "specs/c.spec.ts", "test('c', {tag: ['@license', '@email']}, () => {});");
    writeFile(dir, "specs/d.spec.ts", "test('d', {tag: ['@slow', '@fast']}, () => {});");
    writeFile(dir, "specs/e.spec.ts", "test('e', {tag: '@slow'}, () => {});");
    const specs = ["a", "b", "c", "d", "e"].map((n) => `specs/${n}.spec.ts`);
    const out = sortPlaywrightSpecsByTags(dir, specs, {
      sortFirst: ["@fast", "@slow"],
      sortLast: ["@email", "@mfa", "@license"],
    });
    assert.deepEqual(out, [
      "specs/d.spec.ts",
      "specs/e.spec.ts",
      "specs/b.spec.ts",
      "specs/a.spec.ts",
      "specs/c.spec.ts",
    ]);
  });
});

test("sortPlaywrightSpecsByTags: duration ordering applies within each tag group only", () => {
  withTmpDir((dir) => {
    writeFile(dir, "specs/a.spec.ts", "test('a', {tag: '@email'}, () => {});");
    writeFile(dir, "specs/b.spec.ts", "test('b', {tag: '@email'}, () => {});");
    writeFile(dir, "specs/c.spec.ts", "test('c', {tag: '@mfa'}, () => {});");
    writeFile(dir, "specs/d.spec.ts", "test('d', {tag: '@mfa'}, () => {});");
    const specs = ["a", "b", "c", "d"].map((n) => `specs/${n}.spec.ts`);
    const durations = new Map<string, number>([
      ["specs/a.spec.ts", 1],
      ["specs/b.spec.ts", 2],
      ["specs/c.spec.ts", 100],
      ["specs/d.spec.ts", 200],
    ]);
    const out = sortPlaywrightSpecsByTags(
      dir,
      specs,
      { sortFirst: [], sortLast: ["@email", "@mfa"] },
      (b) => orderLongestFirst(b, (s) => s, durations),
    );
    assert.deepEqual(out, [
      "specs/b.spec.ts",
      "specs/a.spec.ts",
      "specs/d.spec.ts",
      "specs/c.spec.ts",
    ]);
  });
});

test("sortPlaywrightSpecsByTags: empty inputs leave the order to orderBucket", () => {
  withTmpDir((dir) => {
    const specs = sortFixture(dir);
    const none = { sortFirst: [], sortLast: [] };
    assert.deepEqual(sortPlaywrightSpecsByTags(dir, specs, none), specs);
    const durations = new Map<string, number>([["specs/e.spec.ts", 9]]);
    const out = sortPlaywrightSpecsByTags(dir, specs, none, (b) =>
      orderLongestFirst(b, (s) => s, durations),
    );
    assert.equal(out[0], "specs/e.spec.ts");
  });
});

test("sortPlaywrightSpecsByTags: a spec matching both lists fails, listing at most 10", () => {
  withTmpDir((dir) => {
    const specs: string[] = [];
    for (let i = 0; i < 12; i++) {
      const p = `specs/s${String(i).padStart(2, "0")}.spec.ts`;
      writeFile(dir, p, "test('x', {tag: ['@slow', '@license_removal']}, () => {});");
      specs.push(p);
    }
    assert.throws(
      () =>
        sortPlaywrightSpecsByTags(dir, specs, {
          sortFirst: ["@slow"],
          sortLast: ["@license_removal"],
        }),
      (e: Error) =>
        e.message.includes("12 playwright spec(s) match both") &&
        e.message.includes("specs/s09.spec.ts") &&
        !e.message.includes("specs/s10.spec.ts") &&
        e.message.includes("...and 2 more"),
    );
  });
});

// ── selectPlaywrightSpecs ───────────────────────────────────────────────

const manySpecs = Array.from(
  { length: 60 },
  (_, i) => `specs/f/s${String(i).padStart(2, "0")}.spec.ts`,
);

test("selectPlaywrightSpecs: same seed same result regardless of input order, sorted output", () => {
  const a = selectPlaywrightSpecs(manySpecs, {
    maxSpecs: "10",
    seed: "123",
    include: [],
    mode: "hash",
  });
  const b = selectPlaywrightSpecs([...manySpecs].reverse(), {
    mode: "hash",
    maxSpecs: "10",
    seed: "123",
    include: [],
  });
  assert.equal(a.length, 10);
  assert.deepEqual(a, b);
  assert.deepEqual(a, [...a].sort());
});

test("selectPlaywrightSpecs: different seeds differ", () => {
  const a = selectPlaywrightSpecs(manySpecs, {
    maxSpecs: "10",
    seed: "1",
    include: [],
    mode: "hash",
  });
  const b = selectPlaywrightSpecs(manySpecs, {
    maxSpecs: "10",
    seed: "2",
    include: [],
    mode: "hash",
  });
  assert.notDeepEqual(a, b);
});

test("selectPlaywrightSpecs: adding a spec changes at most one pick", () => {
  const base = selectPlaywrightSpecs(manySpecs, {
    maxSpecs: "10",
    seed: "abc",
    include: [],
    mode: "hash",
  });
  const more = selectPlaywrightSpecs([...manySpecs, "specs/f/new.spec.ts"], {
    mode: "hash",
    maxSpecs: "10",
    seed: "abc",
    include: [],
  });
  assert.ok(base.filter((s) => !more.includes(s)).length <= 1);
});

test("selectPlaywrightSpecs: included specs and globs are always present", () => {
  const out = selectPlaywrightSpecs(manySpecs, {
    mode: "hash",
    maxSpecs: "5",
    seed: "7",
    include: ["specs/f/s00.spec.ts", "specs/f/s1?.spec.ts"]
      .slice(0, 1)
      .concat(["specs/**/s59.spec.ts"]),
  });
  assert.equal(out.length, 5);
  assert.ok(out.includes("specs/f/s00.spec.ts"));
  assert.ok(out.includes("specs/f/s59.spec.ts"));
  const glob = selectPlaywrightSpecs(manySpecs, {
    mode: "hash",
    maxSpecs: "20",
    seed: "7",
    include: ["specs/f/s1?.spec.ts"],
  });
  for (let i = 10; i < 20; i++) assert.ok(glob.includes(`specs/f/s${i}.spec.ts`));
});

test("selectPlaywrightSpecs: includes above the cap are ranked and truncated", () => {
  const out = selectPlaywrightSpecs(manySpecs, {
    mode: "hash",
    maxSpecs: "3",
    seed: "7",
    include: ["specs/f/s0?.spec.ts"],
  });
  assert.equal(out.length, 3);
  assert.ok(out.every((s) => /s0\d\.spec/.test(s)));
});

test("selectPlaywrightSpecs: cap larger than list returns all; empty cap is a no-op", () => {
  assert.deepEqual(
    selectPlaywrightSpecs(manySpecs, { maxSpecs: "500", seed: "1", include: [], mode: "hash" }),
    [...manySpecs].sort(),
  );
  assert.deepEqual(
    selectPlaywrightSpecs(manySpecs, { maxSpecs: "", seed: "", include: [], mode: "hash" }),
    manySpecs,
  );
});

test("selectPlaywrightSpecs: invalid inputs fail", () => {
  for (const bad of ["0", "-3", "1.5", "abc", "10x"]) {
    assert.throws(
      () =>
        selectPlaywrightSpecs(manySpecs, { maxSpecs: bad, seed: "1", include: [], mode: "hash" }),
      /positive integer/,
    );
  }
  assert.throws(
    () => selectPlaywrightSpecs(manySpecs, { maxSpecs: "5", seed: " ", include: [], mode: "hash" }),
    /playwright-select-seed is required/,
  );
});

test("selectPlaywrightSpecs: cap runs before sorting, which can drop a sort-last spec", () => {
  withTmpDir((dir) => {
    const specs: string[] = [];
    for (let i = 0; i < 20; i++) {
      const p = `specs/s${String(i).padStart(2, "0")}.spec.ts`;
      writeFile(
        dir,
        p,
        i % 5 === 0 ? "test('x', {tag: '@last'}, () => {});" : "test('x', () => {});",
      );
      specs.push(p);
    }
    const capped = selectPlaywrightSpecs(specs, {
      mode: "hash",
      maxSpecs: "8",
      seed: "9",
      include: ["specs/s05.spec.ts"],
    });
    const out = sortPlaywrightSpecsByTags(dir, capped, { sortFirst: [], sortLast: ["@last"] });
    assert.equal(out.length, 8);
    assert.ok(out.includes("specs/s05.spec.ts"));
    const lastCount = out.filter((s) => /s(00|05|10|15)\./.test(s)).length;
    assert.deepEqual(
      out.slice(out.length - lastCount).every((s) => /s(00|05|10|15)\./.test(s)),
      true,
    );
  });
});

test("parseSpecPatterns: newline and comma separated", () => {
  assert.deepEqual(parseSpecPatterns("a.spec.ts, ./b.spec.ts\n\n c/*.spec.ts \n"), [
    "a.spec.ts",
    "b.spec.ts",
    "c/*.spec.ts",
  ]);
});

// ── selectPlaywrightSpecs: rotate mode ──────────────────────────────────

function rot(specs: string[], max: string, index: string, include: string[] = []): string[] {
  return selectPlaywrightSpecs(specs, { maxSpecs: max, seed: "", include, mode: "rotate", index });
}

test("rotate: windows cover every spec exactly once when W divides the count", () => {
  const seen = new Map<string, number>();
  for (let i = 0; i < 6; i++) {
    const w = rot(manySpecs, "10", String(i));
    assert.equal(w.length, 10);
    for (const sp of w) seen.set(sp, (seen.get(sp) ?? 0) + 1);
  }
  assert.equal(seen.size, 60);
  assert.ok([...seen.values()].every((c) => c === 1));
});

test("rotate: wrap-around fills the last window, all specs covered, sizes equal W", () => {
  const seen = new Set<string>();
  for (let i = 0; i < 4; i++) {
    const w = rot(manySpecs, "17", String(i)); // K = 4, last window wraps
    assert.equal(w.length, 17);
    for (const sp of w) seen.add(sp);
  }
  assert.equal(seen.size, 60);
});

test("rotate: same index same result regardless of order; index and index+K agree", () => {
  const a = rot(manySpecs, "10", "2");
  assert.deepEqual(a, rot([...manySpecs].reverse(), "10", "2"));
  assert.deepEqual(a, rot(manySpecs, "10", "8"));
  assert.notDeepEqual(a, rot(manySpecs, "10", "3"));
  assert.deepEqual(a, [...a].sort());
});

test("rotate: included specs are always present and shrink the window", () => {
  const inc = ["specs/f/s00.spec.ts", "specs/f/s01.spec.ts"];
  for (let i = 0; i < 8; i++) {
    const w = rot(manySpecs, "10", String(i), inc);
    assert.equal(w.length, 10);
    for (const sp of inc) assert.ok(w.includes(sp));
  }
  const over = rot(manySpecs, "3", "5", ["specs/f/s0?.spec.ts"]);
  assert.equal(over.length, 3);
  assert.ok(over.every((sp) => /s0\d\.spec/.test(sp)));
});

test("rotate: candidates <= W returns all; logs the window", () => {
  assert.deepEqual(rot(manySpecs, "100", "7"), [...manySpecs].sort());
  const logs: string[] = [];
  selectPlaywrightSpecs(manySpecs, {
    maxSpecs: "10",
    seed: "",
    include: [],
    mode: "rotate",
    index: "8",
    log: (m) => logs.push(m),
  });
  assert.deepEqual(logs, ["rotate window 2 of 6 (kept 10 of 60)"]);
});

test("rotate: invalid mode, index and missing cap fail; seed is not required", () => {
  assert.throws(
    () =>
      selectPlaywrightSpecs(manySpecs, { maxSpecs: "5", seed: "1", include: [], mode: "random" }),
    /must be "hash" or "rotate"/,
  );
  for (const bad of ["", "-1", "1.5", "x"]) {
    assert.throws(() => rot(manySpecs, "5", bad), /non-negative integer/);
  }
  assert.deepEqual(rot(manySpecs, "", "1"), manySpecs);
  assert.equal(rot(manySpecs, "5", "0").length, 5);
});

test("rotate: window then sort-last grouping", () => {
  withTmpDir((dir) => {
    const specs: string[] = [];
    for (let i = 0; i < 20; i++) {
      const p = `specs/s${String(i).padStart(2, "0")}.spec.ts`;
      writeFile(
        dir,
        p,
        i % 4 === 0 ? "test('x', {tag: '@last'}, () => {});" : "test('x', () => {});",
      );
      specs.push(p);
    }
    const out = sortPlaywrightSpecsByTags(dir, rot(specs, "10", "1"), {
      sortFirst: [],
      sortLast: ["@last"],
    });
    assert.equal(out.length, 10);
    const isLast = (sp: string) => Number(sp.slice(7, 9)) % 4 === 0;
    const n = out.filter(isLast).length;
    assert.ok(out.slice(out.length - n).every(isLast));
  });
});

test("default mode is rotate: empty max-specs is no cap and needs no index or seed", () => {
  assert.deepEqual(
    selectPlaywrightSpecs(manySpecs, { maxSpecs: "", seed: "", include: [] }),
    manySpecs,
  );
  assert.deepEqual(
    selectPlaywrightSpecs(manySpecs, { maxSpecs: "", seed: "", include: [], mode: "hash" }),
    manySpecs,
  );
});

test("default mode is rotate: max-specs set without an index fails; with an index rotates", () => {
  assert.throws(
    () => selectPlaywrightSpecs(manySpecs, { maxSpecs: "10", seed: "1", include: [] }),
    /playwright-select-index must be a non-negative integer/,
  );
  assert.deepEqual(
    selectPlaywrightSpecs(manySpecs, { maxSpecs: "10", seed: "", include: [], index: "2" }),
    rot(manySpecs, "10", "2"),
  );
});

// ── readPlaywrightSpecTags: review findings ─────────────────────────────

test("readPlaywrightSpecTags: comments between key and colon", () => {
  assert.deepEqual(readPlaywrightSpecTags("test('a', {tag /* why */: '@slow'}, () => {});"), [
    "@slow",
  ]);
  assert.deepEqual(readPlaywrightSpecTags("test('a', {'tag' // why\n: '@slow'}, () => {});"), [
    "@slow",
  ]);
  assert.deepEqual(readPlaywrightSpecTags("test('a', {tag: '@slow'}, () => {});"), ["@slow"]);
});

test("readPlaywrightSpecTags: nested template literals are one opaque unit", () => {
  const src = "const title = `outer ${`tag: '@ghost'`}`; test('a', {tag: '@real'}, () => {});";
  assert.deepEqual(readPlaywrightSpecTags(src), ["@real"]);
  const deep =
    "const t = `a ${ fn('`', `b ${'}'} tag: '@g1'`) /* ` */ } tag: '@g2'`; test('a', {tag: '@real'}, () => {});";
  assert.deepEqual(readPlaywrightSpecTags(deep), ["@real"]);
});

test("readPlaywrightSpecTags: string escapes are decoded", () => {
  assert.deepEqual(readPlaywrightSpecTags("test('a', {tag: '@\\u0073low'}, () => {});"), ["@slow"]);
  assert.deepEqual(
    readPlaywrightSpecTags(
      "test('a', {tag: ['@\\u{73}low', '@\\x73ub', '@a\\\nb', '@t\\u00e9']}, () => {});",
    ),
    ["@slow", "@sub", "@ab", "@té"],
  );
  assert.deepEqual(readPlaywrightSpecTags("test('a', {tag: '@slow'}, () => {});"), ["@slow"]);
});

// ── excludePlaywrightSpecs ───────────────────────────

const EXCLUDE_SPECS = [
  "specs/functional/a.spec.ts",
  "specs/functional/subpath/b.spec.ts",
  "specs/functional/unlicensed/system_console/c.spec.ts",
  "specs/functional/unlicensed/d.spec.ts",
];

test("excludePlaywrightSpecs: no patterns keeps every spec", () => {
  assert.deepEqual(excludePlaywrightSpecs(EXCLUDE_SPECS, []), EXCLUDE_SPECS);
});

test("excludePlaywrightSpecs: a ** glob drops a whole folder, nested files included", () => {
  assert.deepEqual(excludePlaywrightSpecs(EXCLUDE_SPECS, ["specs/functional/unlicensed/**"]), [
    "specs/functional/a.spec.ts",
    "specs/functional/subpath/b.spec.ts",
  ]);
});

test("excludePlaywrightSpecs: several patterns combine and a plain path matches exactly", () => {
  assert.deepEqual(
    excludePlaywrightSpecs(EXCLUDE_SPECS, [
      "specs/functional/subpath/**",
      "specs/functional/a.spec.ts",
    ]),
    [
      "specs/functional/unlicensed/system_console/c.spec.ts",
      "specs/functional/unlicensed/d.spec.ts",
    ],
  );
});

test("excludePlaywrightSpecs: a single * does not cross folders", () => {
  assert.deepEqual(
    excludePlaywrightSpecs(EXCLUDE_SPECS, ["specs/functional/unlicensed/*.spec.ts"]),
    [
      "specs/functional/a.spec.ts",
      "specs/functional/subpath/b.spec.ts",
      "specs/functional/unlicensed/system_console/c.spec.ts",
    ],
  );
});

test("excludePlaywrightSpecs: excluded specs never count against the cap", () => {
  const specs = Array.from({ length: 30 }, (_, i) => `specs/keep/${i}.spec.ts`).concat(
    Array.from({ length: 20 }, (_, i) => `specs/unlicensed/${i}.spec.ts`),
  );
  const kept = excludePlaywrightSpecs(specs, ["specs/unlicensed/**"]);
  const picked = selectPlaywrightSpecs(kept, {
    maxSpecs: "10",
    seed: "",
    include: [],
    mode: "rotate",
    index: "0",
  });
  assert.equal(picked.length, 10);
  assert.ok(picked.every((s) => s.startsWith("specs/keep/")));
});
