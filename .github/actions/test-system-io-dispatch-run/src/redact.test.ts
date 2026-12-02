import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import {
  REDACTED,
  redactDir,
  redactionNeedles,
  redactResults,
  redactText,
  redactUnit,
  resolveRedactValues,
} from "./redact.ts";
import type { InvocationRecord, SpecResult } from "./types";

const SECRET = "s3cr3t&<pass>/x";

test("resolveRedactValues: literal lines plus the values of the named env keys, de-duplicated", () => {
  const values = resolveRedactValues("literal-value-1\n\nliteral-value-1\r\n", "ADMIN_TOKEN", {
    ADMIN_TOKEN: "token-from-env-file",
  });
  assert.deepEqual(values, ["literal-value-1", "token-from-env-file"]);
});

test("resolveRedactValues: a named key without a value, or a too-short value, fails", () => {
  assert.throws(
    () => resolveRedactValues("", "NOPE_NOT_SET_ANYWHERE", {}),
    /NOPE_NOT_SET_ANYWHERE has no value/,
  );
  assert.throws(
    () => resolveRedactValues("", "PW", { PW: "short" }),
    /redact-env-keys PW is shorter than 8 characters/,
  );
  assert.throws(() => resolveRedactValues("1234567", "", {}), /redact-values line 1 is shorter/);
});

test("redactText: scrubs the raw, JSON-, XML- and URL-encoded forms", () => {
  const needles = redactionNeedles([SECRET]);
  const text = [
    `raw ${SECRET}`,
    `json ${JSON.stringify({ p: SECRET })}`,
    `xml <failure message="s3cr3t&amp;&lt;pass&gt;/x"/>`,
    `url https://h/?p=${encodeURIComponent(SECRET)}`,
  ].join("\n");
  const out = redactText(text, needles);
  assert.equal(out.includes("s3cr3t"), false);
  assert.equal(out.split(REDACTED).length - 1, 4);
});

test("redactText: scrubs a value XML-escaped for text content or either attribute quote", () => {
  const secret = `abcd'12&34"x>y`;
  const xml = [
    `<a v="abcd'12&amp;34&quot;x>y"/>`,
    `<a v='abcd&apos;12&amp;34"x&gt;y'/>`,
    `<a v='abcd&#39;12&amp;34"x>y'/>`,
    `<a v="abcd'12&amp;34&#34;x&gt;y"/>`,
    `<t>abcd'12&amp;34"x&gt;y</t>`,
    `<t>abcd'12&amp;34"x>y</t>`,
    `<t>abcd&apos;12&amp;34&quot;x&gt;y</t>`,
  ];
  const out = redactText(xml.join("\n"), redactionNeedles([secret]));
  assert.equal(out.includes("abcd"), false, out);
  assert.equal(out.split(REDACTED).length - 1, xml.length);
});

test("redactText: scrubs a value written with character references, decimal or hex, per character", () => {
  const secret = "abcd'12&34";
  const forms = [
    `<a v="abcd'12&#38;34"/>`,
    `<a v="abcd'12&#x26;34"/>`,
    `<a v="abcd'12&#X26;34"/>`,
    `<a v="abcd'12&#000038;34"/>`,
    `<a v="abcd'12&#x0026;34"/>`,
    `<a v='abcd&#39;12&amp;34'/>`,
    `<a v='&#x61;bcd&apos;1&#50;&#x26;3&#52;'/>`,
    `<t>abcd'12&#38;34</t>`,
    `<t>&#97;&#x62;c&#X64;&#x27;12&AMP;34</t>`,
    // HTML reads a numeric or legacy reference without its semicolon, and names more characters.
    `<p title="abcd&#39;12&amp34">abcd&#x27;12&amp34</p>`,
  ];
  const out = redactText(forms.join("\n"), redactionNeedles([secret]));
  assert.equal(out.split(REDACTED).length - 1, forms.length + 1, out);
  assert.equal(/bcd|12&|&#|&amp/.test(out), false, out);
  const html = redactText(
    `<p>pa&excl;ss&num;w&#x6F;rd&quest;</p>`,
    redactionNeedles(["pa!ss#word?"]),
  );
  assert.equal(html, `<p>${REDACTED}</p>`);
  // A JSON-escaped value inside XML (a hook's JSON output in a JUnit attribute).
  const nested = redactText(
    `<f m="{&quot;p&quot;:&quot;x\\&quot;y-secret&quot;}"/>`,
    redactionNeedles(['x"y-secret']),
  );
  assert.equal(nested, `<f m="{&quot;p&quot;:&quot;${REDACTED}&quot;}"/>`);
  // References that spell something else are left alone.
  const other = `<a v="abcd'12&#38;35"/> &#38; &amp;`;
  assert.equal(redactText(other, redactionNeedles([secret])), other);
});

test("redactDir: scrubs XML and HTML files whose writer escaped the value with references", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "redact-"));
  try {
    const secret = "abcd'12&34";
    fs.writeFileSync(
      path.join(dir, "junit.xml"),
      `<testcase><failure message="abcd'12&#x26;34">abcd&#39;12&#38;34</failure></testcase>`,
    );
    fs.writeFileSync(path.join(dir, "report.html"), `<pre>abcd&#x27;12&amp34</pre>`);
    assert.equal(redactDir(dir, redactionNeedles([secret])), 2);
    assert.equal(
      fs.readFileSync(path.join(dir, "junit.xml"), "utf8"),
      `<testcase><failure message="${REDACTED}">${REDACTED}</failure></testcase>`,
    );
    assert.equal(fs.readFileSync(path.join(dir, "report.html"), "utf8"), `<pre>${REDACTED}</pre>`);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("redactResults: scrubs spec and test-case error text, titles and screenshot names", () => {
  const results: SpecResult[] = [
    {
      spec_path: "flows/a.yml",
      status: "failed",
      actual_duration_ms: 1,
      error_message: `login with ${SECRET} failed`,
      test_cases: [
        {
          title: `types ${SECRET}`,
          full_title: `a > types ${SECRET}`,
          status: "failed",
          retry_count: 0,
          duration_ms: 1,
          ordinal: 0,
          error_stack: `at ${SECRET}`,
          attachments: {
            screenshots: [{ key: "k1", relative_path: `types ${SECRET} (failed).png` }],
          },
        },
      ],
    },
  ];
  redactResults(results, redactionNeedles([SECRET]));
  assert.equal(JSON.stringify(results).includes("s3cr3t"), false);
  assert.equal(results[0]!.error_message, `login with ${REDACTED} failed`);
  assert.equal(results[0]!.error_stack, undefined);
  assert.equal(results[0]!.test_cases[0]!.error_message, undefined);
  assert.deepEqual(results[0]!.test_cases[0]!.attachments, {
    screenshots: [{ key: "k1", relative_path: `types ${REDACTED} (failed).png` }],
  });
});

test("redactDir: rewrites text files anywhere under the dir and leaves images and binaries alone", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "redact-"));
  try {
    fs.mkdirSync(path.join(dir, "debug", "nested"), { recursive: true });
    fs.writeFileSync(path.join(dir, "maestro-batch.xml"), `<failure message="${SECRET}"/>`);
    fs.writeFileSync(path.join(dir, "debug", "nested", "maestro.log"), `token ${SECRET}\n`);
    fs.writeFileSync(path.join(dir, "debug", "clean.json"), "{}");
    const png = Buffer.concat([Buffer.from([0x89, 0x50, 0x4e, 0x47]), Buffer.from(SECRET)]);
    fs.writeFileSync(path.join(dir, "debug", "shot.png"), png);
    const bin = Buffer.concat([Buffer.from([0]), Buffer.from(SECRET)]);
    fs.writeFileSync(path.join(dir, "debug", "blob.bin"), bin);

    assert.equal(redactDir(dir, redactionNeedles([SECRET])), 2);
    assert.equal(
      fs.readFileSync(path.join(dir, "maestro-batch.xml"), "utf8"),
      `<failure message="${REDACTED}"/>`,
    );
    assert.equal(
      fs.readFileSync(path.join(dir, "debug", "nested", "maestro.log"), "utf8"),
      `token ${REDACTED}\n`,
    );
    assert.deepEqual(fs.readFileSync(path.join(dir, "debug", "shot.png")), png);
    assert.deepEqual(fs.readFileSync(path.join(dir, "debug", "blob.bin")), bin);
    assert.equal(redactDir(path.join(dir, "missing"), redactionNeedles([SECRET])), 0);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("redactUnit: a dir that can't be redacted drops every invocation the unit archived and withholds its results", () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "redact-unit-"));
  const iterDir = path.join(root, "iter-1");
  const locked = path.join(iterDir, "results", "locked");
  try {
    fs.mkdirSync(path.join(iterDir, "results", "reporter"), { recursive: true });
    fs.mkdirSync(locked);
    const reporter = path.join(iterDir, "results", "reporter", "results.json");
    fs.writeFileSync(reporter, JSON.stringify({ error: SECRET }));
    fs.chmodSync(locked, 0);
    const earlier: InvocationRecord = {
      specPath: "earlier.spec.ts",
      iterDir: path.join(root, "iter-0", "results"),
      playwrightJsonPath: path.join(root, "iter-0", "results", "reporter", "results.json"),
    };
    // Playwright archives each iteration under <iteration dir>/results, not the iteration dir.
    const invocations: InvocationRecord[] = [
      earlier,
      {
        specPath: "a.spec.ts",
        iterDir: path.join(iterDir, "results"),
        playwrightJsonPath: reporter,
      },
    ];
    const results: SpecResult[] = [
      { spec_path: "a.spec.ts", status: "passed", actual_duration_ms: 5, test_cases: [] },
    ];

    redactUnit({
      outputDir: iterDir,
      results,
      needles: redactionNeedles([SECRET]),
      invocations,
      unitInvocationsFrom: 1,
    });

    assert.deepEqual(invocations, [earlier]);
    assert.equal(results.length, 1);
    assert.equal(results[0]!.status, "failed");
    assert.match(results[0]!.error_message ?? "", /^results withheld: .* could not be redacted/);
  } finally {
    fs.chmodSync(locked, 0o700);
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("redactUnit: the withheld-results message is redacted, including the error naming the path", () => {
  const secret = "path-secret-0123456";
  const root = fs.mkdtempSync(path.join(os.tmpdir(), `redact-${secret}-`));
  const locked = path.join(root, `locked-${secret}`);
  try {
    fs.mkdirSync(locked);
    fs.chmodSync(locked, 0);
    const results: SpecResult[] = [
      { spec_path: "a.spec.ts", status: "passed", actual_duration_ms: 1, test_cases: [] },
    ];
    redactUnit({
      outputDir: root,
      results,
      needles: redactionNeedles([secret]),
      invocations: [],
      unitInvocationsFrom: 0,
    });
    assert.match(
      results[0]!.error_message ?? "",
      /^results withheld: .*could not be redacted \(EACCES/,
    );
    assert.equal(results[0]!.error_message?.includes(secret), false, results[0]!.error_message);
  } finally {
    fs.chmodSync(locked, 0o700);
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("redactDir: scrubs a secret JSON-escaped twice in a JSON report, keeping the report valid JSON", () => {
  const secret = 'pa"ss\\word-0123';
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "redact-json-"));
  try {
    const hookOutput = JSON.stringify({ password: secret });
    const report = JSON.stringify(
      { errors: [{ message: `hook said ${hookOutput}` }], n: 1 },
      null,
      2,
    );
    fs.writeFileSync(path.join(dir, "report.json"), report);
    fs.writeFileSync(path.join(dir, "broken.json"), `{"cut": "${secret}`);

    assert.equal(redactDir(dir, redactionNeedles([secret])), 2);
    const out = fs.readFileSync(path.join(dir, "report.json"), "utf8");
    assert.equal(out.includes("word-0123"), false, out);
    assert.deepEqual(JSON.parse(out), {
      errors: [{ message: `hook said {"password":"${REDACTED}"}` }],
      n: 1,
    });
    assert.equal(out, JSON.stringify(JSON.parse(out), null, 2));
    assert.equal(fs.readFileSync(path.join(dir, "broken.json"), "utf8"), `{"cut": "${REDACTED}`);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("redactDir: replaces a JSON number holding a secret with the redacted string, by its source text", () => {
  // Past 2^53, so JSON.parse rounds it and only the source text still matches.
  const pin = "123456789012345678901";
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "redact-json-number-"));
  try {
    fs.writeFileSync(
      path.join(dir, "report.json"),
      `{"pin": ${pin}, "duration": 42, "pins": [${pin}]}`,
    );

    assert.equal(redactDir(dir, redactionNeedles([pin])), 1);
    const out = fs.readFileSync(path.join(dir, "report.json"), "utf8");
    assert.deepEqual(JSON.parse(out), { pin: REDACTED, duration: 42, pins: [REDACTED] });
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
