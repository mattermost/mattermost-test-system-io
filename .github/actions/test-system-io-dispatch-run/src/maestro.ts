/** Per-flow Maestro invocation + JUnit XML aggregation. Mirrors detox.ts's runUnit shape. */

import * as fs from "node:fs";
import * as path from "node:path";
import * as core from "@actions/core";
import { XMLParser } from "fast-xml-parser";
import { spawnWithDeadline, type SpawnOutcome } from "./spawn.ts";
import type { InvocationRecord, SpecResult, TestCaseResult, TestStatus } from "./types";

// How much of Maestro's own output an interrupted or failed-to-report flow keeps as its
// error_stack, so the dashboard says why the flow left no result.
export const MAESTRO_OUTPUT_TAIL_BYTES = 4096;

export interface RunUnitConfig {
  maestroDir: string;
  maestroDevice: string;
  maestroPlatform: string;
  // Forwarded as `--env KEY=VALUE` per entry. Maestro flows template
  // `${SITE_1_URL}`, `${TEST_USER_EMAIL}`, etc. — the CLI only resolves
  // those from explicit --env flags, not the invoking process's ambient
  // environment, so this is required whenever a flow references a variable.
  maestroEnv: Record<string, string>;
  // Cap on a single `maestro test` invocation. Keep below the run's
  // lease-timeout-ms so the worker can /complete before the server reclaims.
  maestroTimeoutMs: number;
  /** What set maestroTimeoutMs, in the result of a flow it killed. Defaults to maestro-timeout-ms. */
  timeoutLabel?: string;
  workerArtifacts: string;
}

export interface MaestroUnitResult {
  invocation: InvocationRecord;
  results: SpecResult[];
  // Screenshot absolute paths, grouped by spec_path.
  screenshotsBySpec: Record<string, string[]>;
}

// batch_size is always 1 for Maestro (one flow file per invocation, mirroring
// mattermost-mobile's run_ci_batches.sh loop), so specPaths has exactly one
// entry; only the first is used defensively if a caller ever leases more.
export async function runUnit(
  cfg: RunUnitConfig,
  iterationSeq: number,
  specPaths: string[],
): Promise<MaestroUnitResult> {
  const specPath = specPaths[0]!;
  if (specPaths.length > 1) {
    core.warning(
      `maestro runUnit leased ${specPaths.length} specs; only running the first (${specPath})`,
    );
  }

  const iterDir = path.join(cfg.workerArtifacts, `iter-${iterationSeq}`);
  fs.mkdirSync(iterDir, { recursive: true });

  const artifactsDir = path.join(iterDir, "artifacts");
  const junitOutputPath = path.join(iterDir, "maestro-batch.xml");

  const debugDir = path.join(iterDir, "debug");
  const args = maestroTestArgs(cfg, { junitOutputPath, artifactsDir, debugDir, specPath });

  const startedAt = Date.now();
  const child = await spawnWithDeadline("maestro", args, {
    cwd: cfg.maestroDir,
    timeoutMs: cfg.maestroTimeoutMs,
    captureTailBytes: MAESTRO_OUTPUT_TAIL_BYTES,
  });
  const durationMs = Date.now() - startedAt;
  core.info(
    `maestro exit ${child.status} in ${Math.round(durationMs / 1000)}s` +
      (child.timedOut ? " timedOut=true" : "") +
      (child.error ? ` error=${child.error.message}` : "") +
      (child.signal ? ` signal=${child.signal}` : ""),
  );

  const result = maestroSpecResult(
    child,
    specPath,
    junitOutputPath,
    durationMs,
    cfg.maestroTimeoutMs,
    cfg.timeoutLabel,
  );

  // batch_size is always 1, so every screenshot under this invocation's
  // artifacts and debug dirs belongs to the single spec/test_case just run —
  // unlike Detox, no folder-name/full_title matching heuristic is needed.
  // Maestro writes its own failure screenshot to the debug dir.
  const screenshotsBySpec = collectMaestroScreenshots([artifactsDir, debugDir], specPath);

  return {
    invocation: { specPath, iterDir, playwrightJsonPath: junitOutputPath },
    results: [result],
    screenshotsBySpec,
  };
}

/**
 * The `maestro test` arguments for one flow. Maestro's debug output (commands JSON, maestro.log)
 * goes to debugDir inside the iteration dir rather than ~/.maestro/tests, so it is archived with
 * the flow's JUnit and screenshots.
 */
export function maestroTestArgs(
  cfg: Pick<RunUnitConfig, "maestroDevice" | "maestroPlatform" | "maestroEnv">,
  paths: { junitOutputPath: string; artifactsDir: string; debugDir: string; specPath: string },
): string[] {
  const args = ["test"];
  if (cfg.maestroDevice) args.push("--device", cfg.maestroDevice);
  if (cfg.maestroPlatform) args.push("--platform", cfg.maestroPlatform);
  for (const [key, value] of Object.entries(cfg.maestroEnv)) {
    args.push("--env", `${key}=${value}`);
  }
  args.push(
    "--format",
    "junit",
    "--output",
    paths.junitOutputPath,
    "--test-output-dir",
    paths.artifactsDir,
    "--debug-output",
    paths.debugDir,
    "--flatten-debug-output",
    paths.specPath,
  );
  return args;
}

/**
 * The spec result of one Maestro invocation: its JUnit when it wrote one, else failed (Maestro never
 * started) or interrupted (timed out, or exited without a readable JUnit). A result without JUnit
 * names the exit code or signal in error_message and keeps Maestro's last output as error_stack.
 */
export function maestroSpecResult(
  child: SpawnOutcome,
  specPath: string,
  junitOutputPath: string,
  durationMs: number,
  timeoutMs: number,
  timeoutLabel = "maestro-timeout-ms",
): SpecResult {
  if (child.error) {
    return {
      spec_path: specPath,
      status: "failed",
      actual_duration_ms: durationMs,
      test_cases: [],
      error_message: `maestro failed to start: ${child.error.message}`,
      error_stack: child.error.stack,
    };
  }
  let reason: string;
  if (child.timedOut) {
    reason = `maestro timed out after ${timeoutMs}ms (${timeoutLabel}) and was killed`;
    core.warning(`${reason}; returning interrupted for ${specPath}`);
  } else if (!fs.existsSync(junitOutputPath)) {
    reason = `maestro ${exitDescription(child)} without writing its JUnit report`;
    core.warning(`maestro junit xml missing: ${junitOutputPath} (${exitDescription(child)})`);
  } else {
    try {
      return aggregateMaestroReport(fs.readFileSync(junitOutputPath, "utf8"), specPath);
    } catch (e) {
      reason = `maestro ${exitDescription(child)}; its JUnit report could not be parsed: ${(e as Error).message}`;
      core.warning(`maestro junit xml parse failure: ${(e as Error).message}`);
    }
  }
  const result: SpecResult = {
    spec_path: specPath,
    status: "interrupted",
    actual_duration_ms: child.timedOut ? durationMs : 0,
    test_cases: [],
    error_message: reason,
  };
  const tail = child.outputTail?.trim();
  if (tail) result.error_stack = tail;
  return result;
}

function exitDescription(child: SpawnOutcome): string {
  if (child.signal) return `was killed by ${child.signal}`;
  return `exited with code ${child.status}`;
}

/**
 * Parses a `maestro-env` action input: one `KEY=VALUE` pair per line.
 * Blank lines and lines without `=` are ignored; a value may itself
 * contain `=` (only the first splits key from value).
 */
export function parseMaestroEnv(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const eq = trimmed.indexOf("=");
    if (eq === -1) continue;
    out[trimmed.slice(0, eq)] = trimmed.slice(eq + 1);
  }
  return out;
}

const ENV_KEY_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

/**
 * Parses a `maestro-env-file`: one `KEY=VALUE` assignment per line, optionally prefixed with
 * `export `, as a dotenv file or a POSIX shell script of assignments writes them. VALUE is one
 * shell word: single quotes are literal (`'it'\''s'` is `it's`), double quotes take `\"`, `\\`,
 * `\$` and `` \` `` escapes, and a backslash outside quotes escapes the next character. Blank lines
 * and `#` comments are skipped. Anything else (an expansion such as `$HOME`, a command, an
 * unterminated quote, a second word) throws with its line number, since the file is not run by a
 * shell and the value would silently differ.
 */
export function parseMaestroEnvFile(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  const lines = text.split("\n");
  for (let n = 0; n < lines.length; n++) {
    // Trailing whitespace is left for parseShellWord: an escaped trailing space is part of the value.
    const line = lines[n]!.replace(/\r$/, "").trimStart();
    if (!line || line.startsWith("#")) continue;
    const assignment = line.startsWith("export ") ? line.slice("export ".length).trimStart() : line;
    const eq = assignment.indexOf("=");
    const key = eq === -1 ? "" : assignment.slice(0, eq);
    if (!ENV_KEY_RE.test(key)) {
      throw new Error(`maestro-env-file line ${n + 1}: expected KEY=VALUE`);
    }
    try {
      out[key] = parseShellWord(assignment.slice(eq + 1));
    } catch (e) {
      throw new Error(`maestro-env-file line ${n + 1} (${key}): ${(e as Error).message}`);
    }
  }
  return out;
}

function parseShellWord(raw: string): string {
  let value = "";
  let i = 0;
  while (i < raw.length) {
    const ch = raw[i]!;
    if (ch === "'") {
      const end = raw.indexOf("'", i + 1);
      if (end === -1) throw new Error("unterminated single quote");
      value += raw.slice(i + 1, end);
      i = end + 1;
    } else if (ch === '"') {
      i++;
      while (true) {
        if (i >= raw.length) throw new Error("unterminated double quote");
        const c = raw[i]!;
        if (c === '"') break;
        if (c === "$" || c === "`") throw new Error("expansions are not supported");
        if (c === "\\" && i + 1 < raw.length && '"\\$`'.includes(raw[i + 1]!)) {
          value += raw[i + 1];
          i += 2;
        } else {
          value += c;
          i++;
        }
      }
      i++;
    } else if (ch === "\\") {
      if (i + 1 >= raw.length) throw new Error("trailing backslash");
      value += raw[i + 1];
      i += 2;
    } else if (ch === " " || ch === "\t") {
      const rest = raw.slice(i).trim();
      if (rest && !rest.startsWith("#")) throw new Error("expected a single value");
      break;
    } else if (ch === "$" || ch === "`" || ch === ";" || ch === "|" || ch === "&") {
      throw new Error("expansions and commands are not supported");
    } else {
      value += ch;
      i++;
    }
  }
  return value;
}

export function collectMaestroScreenshots(
  dirs: string | string[],
  specPath: string,
): Record<string, string[]> {
  const files: string[] = [];
  for (const dir of Array.isArray(dirs) ? dirs : [dirs]) {
    if (fs.existsSync(dir)) walkImages(dir, files);
  }
  return files.length > 0 ? { [specPath]: files } : {};
}

function walkImages(dir: string, out: string[]): void {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      walkImages(full, out);
    } else if (ent.isFile() && /\.(png|jpe?g)$/i.test(ent.name)) {
      out.push(full);
    }
  }
}

const RANKS: Record<TestStatus, number> = {
  skipped: 0,
  passed: 1,
  flaky: 2,
  interrupted: 3,
  timedOut: 4,
  failed: 5,
};

/** Maps Maestro's JUnit status attribute to the TestStatus union. */
export function maestroStatus(raw: string | undefined): TestStatus {
  switch ((raw ?? "").toUpperCase()) {
    case "SUCCESS":
    case "PASSED":
      return "passed";
    case "FAILED":
    case "ERROR":
      return "failed";
    case "SKIPPED":
    case "WARNING":
      return "skipped";
    // Canceled/stopped/in-progress FlowStatus values, plus unknown/missing.
    case "CANCELED":
    case "STOPPED":
    case "PENDING":
    case "PREPARING":
    case "INSTALLING":
    case "RUNNING":
    default:
      return "interrupted";
  }
}

interface MaestroJUnitTestCase {
  id?: string;
  name?: string;
  classname?: string;
  time?: string | number;
  status?: string;
  failure?: unknown;
  error?: unknown;
}

interface MaestroJUnitTestSuite {
  testcase?: MaestroJUnitTestCase | MaestroJUnitTestCase[];
}

/** Aggregates one `maestro test --format junit` invocation's output into a SpecResult. */
export function aggregateMaestroReport(xml: string, specPath: string): SpecResult {
  const parser = new XMLParser({ ignoreAttributes: false, attributeNamePrefix: "" });
  const parsed = parser.parse(xml) as {
    testsuites?: { testsuite?: MaestroJUnitTestSuite | MaestroJUnitTestSuite[] };
    testsuite?: MaestroJUnitTestSuite | MaestroJUnitTestSuite[];
  };
  const suites = toArray(parsed?.testsuites?.testsuite ?? parsed?.testsuite);

  const cases: TestCaseResult[] = [];
  let totalMs = 0;
  let ordinal = 0;
  for (const suite of suites) {
    for (const tc of toArray(suite?.testcase)) {
      const status = maestroStatus(tc?.status);
      const durationMs = parseDurationMs(tc?.time);
      const tcResult: TestCaseResult = {
        title: String(tc?.name ?? tc?.id ?? ""),
        full_title: String(tc?.classname ?? tc?.name ?? tc?.id ?? ""),
        status,
        retry_count: 0,
        duration_ms: durationMs,
        ordinal: ordinal++,
      };
      const errorText = extractErrorText(tc?.failure ?? tc?.error);
      if (errorText) {
        tcResult.error_message = errorText;
        tcResult.error_stack = errorText;
      }
      cases.push(tcResult);
      totalMs += durationMs;
    }
  }

  if (cases.length === 0) {
    return { spec_path: specPath, status: "skipped", actual_duration_ms: 0, test_cases: [] };
  }

  let worst: TestStatus = "skipped";
  for (const c of cases) if (RANKS[c.status] > RANKS[worst]) worst = c.status;

  const out: SpecResult = {
    spec_path: specPath,
    status: worst,
    actual_duration_ms: totalMs,
    test_cases: cases,
  };
  const firstFail = cases.find((c) => c.status === "failed");
  if (firstFail?.error_message) out.error_message = firstFail.error_message;
  if (firstFail?.error_stack) out.error_stack = firstFail.error_stack;
  return out;
}

function parseDurationMs(raw: string | number | undefined): number {
  const seconds = typeof raw === "number" ? raw : Number.parseFloat(raw ?? "");
  return Number.isFinite(seconds) ? Math.round(seconds * 1000) : 0;
}

/** Reads a JUnit <failure>/<error> element's message attribute or text content. */
function extractErrorText(node: unknown): string | undefined {
  if (node == null) return undefined;
  if (typeof node === "object") {
    const obj = node as { message?: unknown; "#text"?: unknown };
    const text = obj.message ?? obj["#text"];
    return text != null && String(text).length > 0 ? String(text) : undefined;
  }
  const s = String(node);
  return s.length > 0 ? s : undefined;
}

function toArray<T>(x: T | T[] | undefined): T[] {
  if (x === undefined || x === null) return [];
  return Array.isArray(x) ? x : [x];
}

/**
 * The name Maestro reports a flow under: the `name:` in the config section before the flow's `---`,
 * else the file name without its extension. flowYaml is null when the flow can't be read. The value is
 * read as a one-line YAML scalar (yamlLineScalar); one that isn't a usable name falls back too.
 */
export function maestroFlowName(flowYaml: string | null, specPath: string): string {
  const fallback = path.parse(specPath).name;
  if (flowYaml === null) return fallback;
  const lines = flowYaml.split(/\r?\n/);
  const end = lines.findIndex((l) => /^---\s*$/.test(l));
  for (const line of lines.slice(0, Math.max(0, end))) {
    const m = /^name:(?:[ \t]+(.*))?$/.exec(line);
    if (m) return yamlLineScalar(m[1] ?? "") || fallback;
  }
  return fallback;
}

const YAML_ESCAPES: Record<string, string> = {
  "0": "\0",
  a: "\x07",
  b: "\b",
  t: "\t",
  "\t": "\t",
  n: "\n",
  v: "\v",
  f: "\f",
  r: "\r",
  e: "\x1b",
  " ": " ",
  '"': '"',
  "/": "/",
  "\\": "\\",
  N: "\x85",
  _: "\xa0",
  L: "\u2028",
  P: "\u2029",
};
const YAML_HEX_ESCAPE_DIGITS: Record<string, number> = { x: 2, u: 4, U: 8 };

/**
 * A YAML 1.2 flow scalar written on one line (a mapping value with nothing after it but an optional
 * comment), as a string: double-quoted with its escapes decoded, single-quoted with `''` as `'`, or plain
 * up to a ` #` comment. Null for what isn't a one-line string scalar: empty, null (`~`, `null`), a
 * collection, an anchor, alias or tag, a block scalar, an unterminated quote, a bad escape, or text after
 * the closing quote.
 */
export function yamlLineScalar(raw: string): string | null {
  const v = raw.trim();
  const restIsComment = (rest: string) => /^(?:[ \t]+#.*)?[ \t]*$/.test(rest);
  if (v.startsWith('"')) {
    let out = "";
    for (let i = 1; i < v.length; i++) {
      const c = v[i]!;
      if (c === '"') return restIsComment(v.slice(i + 1)) ? out : null;
      if (c !== "\\") {
        out += c;
        continue;
      }
      const e = v[++i];
      if (e === undefined) return null;
      const digits = YAML_HEX_ESCAPE_DIGITS[e];
      if (digits !== undefined) {
        const hex = v.slice(i + 1, i + 1 + digits);
        if (!new RegExp(`^[0-9a-fA-F]{${digits}}$`).test(hex)) return null;
        const cp = parseInt(hex, 16);
        if (cp > 0x10ffff) return null;
        out += String.fromCodePoint(cp);
        i += digits;
      } else if (e in YAML_ESCAPES) {
        out += YAML_ESCAPES[e];
      } else {
        return null;
      }
    }
    return null;
  }
  if (v.startsWith("'")) {
    let out = "";
    for (let i = 1; i < v.length; i++) {
      if (v[i] !== "'") {
        out += v[i];
      } else if (v[i + 1] === "'") {
        out += "'";
        i++;
      } else {
        return restIsComment(v.slice(i + 1)) ? out : null;
      }
    }
    return null;
  }
  const plain = v.replace(/[ \t]+#.*$/, "");
  if (!plain || plain.startsWith("#") || /^(?:[[\]{}&*!|>%@`,]|[-?:](?:[ \t]|$))/.test(plain)) {
    return null;
  }
  if (/^(?:~|null|Null|NULL)$/.test(plain)) return null;
  return plain;
}
