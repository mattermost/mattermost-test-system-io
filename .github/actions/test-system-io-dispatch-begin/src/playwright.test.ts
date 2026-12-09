import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { discoverPlaywrightSpecs, readPlaywrightSpecConfig } from "./playwright.ts";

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

// ── project testIgnore ──────────────────────────────────────────────────

// mattermost/mattermost e2e-tests/playwright/playwright.config.ts (projects block, verbatim shape).
const MM_CONFIG = `
export default defineConfig({
    testDir: 'specs',
    expect: {toMatchAriaSnapshot: {pathTemplate: '{testDir}/{testFilePath}-snapshots-a11y/{arg}{ext}'}},
    use: {baseURL: testConfig.baseURL},
    projects: [
        {name: 'setup', testMatch: /test_setup\\.ts/},
        {
            name: 'ipad',
            use: {
                browserName: 'chromium',
                ...devices['iPad Pro 11'],
                permissions: ['notifications', 'clipboard-read', 'clipboard-write'],
            },
            dependencies: ['setup'],
            testIgnore: /functional\\/subpath\\//,
        },
        {
            name: 'chrome',
            use: chromeUse,
            dependencies: ['setup'],
            testIgnore: /functional\\/subpath\\//,
        },
        // Runs the full suite (not just specs/functional/subpath) against a server booted under
        // PW_SERVER_DEPLOY=subpath — setup's "ensure server deployment" step, and every
        // specs/functional/subpath spec's requireSubpathServer(), both fail fast otherwise.
        {
            name: 'subpath',
            use: chromeUse,
            dependencies: ['setup'],
        },
    ],
});
`;

function withMMLayout(fn: (dir: string) => void): void {
  withTmpDir((dir) => {
    fs.writeFileSync(path.join(dir, "playwright.config.ts"), MM_CONFIG);
    writeFile(dir, "specs/test_setup.ts", "");
    writeFile(dir, "specs/functional/channels/a.spec.ts", "");
    writeFile(dir, "specs/functional/subpath/b.spec.ts", "");
    fn(dir);
  });
}

test("discoverPlaywrightSpecs: drops specs the project's testIgnore regex excludes", () => {
  withMMLayout((dir) => {
    assert.deepEqual(discoverPlaywrightSpecs(dir, ["test_setup.ts"], "chrome"), [
      "specs/functional/channels/a.spec.ts",
    ]);
    assert.deepEqual(discoverPlaywrightSpecs(dir, ["test_setup.ts"], "ipad"), [
      "specs/functional/channels/a.spec.ts",
    ]);
  });
});

test("discoverPlaywrightSpecs: a project without testIgnore keeps every spec", () => {
  withMMLayout((dir) => {
    assert.deepEqual(discoverPlaywrightSpecs(dir, ["test_setup.ts"], "subpath"), [
      "specs/functional/channels/a.spec.ts",
      "specs/functional/subpath/b.spec.ts",
    ]);
  });
});

test("discoverPlaywrightSpecs: project testIgnore replaces the top-level one; globs match like Playwright", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  testIgnore: 'legacy/**',
  projects: [
    {name: 'own', testIgnore: ['**/slow/*.spec.ts', /flaky_[a-z]+\\.spec\\.ts$/i]},
    {name: 'inherits'},
  ],
};`,
    );
    writeFile(dir, "specs/a.spec.ts", "");
    writeFile(dir, "specs/legacy/b.spec.ts", "");
    writeFile(dir, "specs/slow/c.spec.ts", "");
    writeFile(dir, "specs/FLAKY_x.spec.ts", "");
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "own"), [
      "specs/a.spec.ts",
      "specs/legacy/b.spec.ts",
    ]);
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "inherits"), [
      "specs/FLAKY_x.spec.ts",
      "specs/a.spec.ts",
      "specs/slow/c.spec.ts",
    ]);
    // A project missing from the config gets the top-level testIgnore.
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "nope"), [
      "specs/FLAKY_x.spec.ts",
      "specs/a.spec.ts",
      "specs/slow/c.spec.ts",
    ]);
  });
});

test("discoverPlaywrightSpecs: an unreadable testIgnore keeps every spec", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default { testDir: 'specs', projects: [{name: 'chrome', testIgnore: IGNORED}] };`,
    );
    writeFile(dir, "specs/a.spec.ts", "");
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), ["specs/a.spec.ts"]);
  });
});

test("discoverPlaywrightSpecs: a project testIgnore glob with braces is read whole", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default { testDir: 'specs', projects: [{name: 'chrome', testIgnore: '**/*{.wip,.skip}.spec.ts'}] };`,
    );
    writeFile(dir, "specs/a.spec.ts", "");
    writeFile(dir, "specs/b.wip.spec.ts", "");
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), ["specs/a.spec.ts"]);
  });
});

test("discoverPlaywrightSpecs: ignores commented testIgnore and rejects concatenated scalar expression", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  projects: [{
    name: 'chrome',
    // testIgnore: '**/critical/**',
    /* testIgnore: 'critical/**', */
    testIgnore: '**/legacy/**',
  }],
};`,
    );
    writeFile(dir, "specs/critical/a.spec.ts", "");
    writeFile(dir, "specs/legacy/b.spec.ts", "");
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), ["specs/critical/a.spec.ts"]);

    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  projects: [{
    name: 'chrome',
    testIgnore: '**/*.spec.ts' + '.disabled',
  }],
};`,
    );
    writeFile(dir, "specs/other/c.test.ts", "");
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), [
      "specs/critical/a.spec.ts",
      "specs/legacy/b.spec.ts",
      "specs/other/c.test.ts",
    ]);
  });
});

test("discoverPlaywrightSpecs: ignores nested metadata.testIgnore and array suffix expressions", () => {
  withTmpDir((dir) => {
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  projects: [{
    name: 'chrome',
    metadata: { testIgnore: '**/critical/**' },
  }],
};`,
    );
    writeFile(dir, "specs/critical/a.spec.ts", "");
    writeFile(dir, "specs/other/b.spec.ts", "");
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), [
      "specs/critical/a.spec.ts",
      "specs/other/b.spec.ts",
    ]);

    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  projects: [{
    name: 'chrome',
    testIgnore: ['**/critical/**'].filter(() => false),
  }],
};`,
    );
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), [
      "specs/critical/a.spec.ts",
      "specs/other/b.spec.ts",
    ]);
  });
});

test("discoverPlaywrightSpecs: ignores metadata.projects, string-embedded keys, and honors quoted testIgnore", () => {
  withTmpDir((dir) => {
    writeFile(dir, "specs/critical/a.spec.ts", "");
    writeFile(dir, "specs/legacy/b.spec.ts", "");

    // 1. metadata.projects precedes real projects array
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  metadata: {
    projects: [{ name: 'chrome', testIgnore: '**/critical/**' }],
  },
  projects: [{
    name: 'chrome',
    testIgnore: '**/legacy/**',
  }],
};`,
    );
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), ["specs/critical/a.spec.ts"]);

    // 2. String value containing `testIgnore: '...'` before real testIgnore
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  projects: [{
    name: 'chrome',
    outputDir: "testIgnore: '**/critical/**',",
    testIgnore: '**/legacy/**',
  }],
};`,
    );
    assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), ["specs/critical/a.spec.ts"]);

    // 3. Quoted property keys ('testIgnore': [] and "testIgnore": []) override top-level testIgnore
    for (const quoted of ["'testIgnore'", '"testIgnore"']) {
      fs.writeFileSync(
        path.join(dir, "playwright.config.ts"),
        `export default {
  testDir: 'specs',
  testIgnore: '**/critical/**',
  projects: [{
    name: 'chrome',
    ${quoted}: [],
  }],
};`,
      );
      assert.deepEqual(discoverPlaywrightSpecs(dir, [], "chrome"), [
        "specs/critical/a.spec.ts",
        "specs/legacy/b.spec.ts",
      ]);
    }
  });
});

test("discoverPlaywrightSpecs: supports character-class [jt] globs inside testMatch arrays", () => {
  withTmpDir((dir) => {
    writeFile(dir, "specs/a.spec.ts", "");
    writeFile(dir, "specs/b.test.js", "");
    writeFile(dir, "specs/c.other.ts", "");
    fs.writeFileSync(
      path.join(dir, "playwright.config.ts"),
      `export default {
  testDir: 'specs',
  testMatch: ['**/*.@(spec|test).[jt]s'],
};`,
    );
    assert.deepEqual(discoverPlaywrightSpecs(dir), ["specs/a.spec.ts", "specs/b.test.js"]);
  });
});
