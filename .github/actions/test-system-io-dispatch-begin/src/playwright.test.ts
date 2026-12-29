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
