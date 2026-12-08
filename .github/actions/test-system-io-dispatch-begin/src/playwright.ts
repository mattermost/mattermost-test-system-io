/**
 * Playwright spec discovery driven by the consumer's playwright.config.
 *
 * Reads `testDir` and `testMatch` from `playwright.config.{ts,js,mjs,cjs}`
 * via static text parsing (no module evaluation, so we don't need to
 * resolve the consumer's full dep graph). Falls back to Playwright's
 * documented defaults when a value is missing or expressed as a runtime
 * computation.
 */

import * as fs from "node:fs";
import * as path from "node:path";
import * as core from "@actions/core";

// Playwright's documented default testMatch is `**/*.@(spec|test).?(c|m)[jt]s?(x)`.
// Node's fs.globSync only supports the standard glob alphabet (no extended
// `@(...)` / `?(...)`), so we expand it into brace form.
const PLAYWRIGHT_DEFAULT_TEST_MATCH = ["**/*.{spec,test}.{ts,tsx,js,jsx,mjs,cjs,mts,cts}"];
const PLAYWRIGHT_DEFAULT_TEST_DIR = ".";

type FilePattern = string | RegExp;

export interface PlaywrightSpecConfig {
  /** Resolved absolute path of the test root directory. */
  testDir: string;
  /** testMatch glob entries relative to testDir. */
  testMatch: string[];
  /** The project's testIgnore (else the top-level one), matched against absolute paths. */
  testIgnore: FilePattern[];
}

/**
 * Walk the Playwright test root for files matching `testMatch` and
 * return paths relative to playwrightDir with `/` separators.
 *
 * `excludePaths` is applied as a final pass — used by the controller
 * to drop framework-internal files (e.g. test_setup.ts that runs as a
 * project dependency, not as a dispatched unit) without forcing the
 * consumer to encode that in their config.
 *
 * Files the project's `testIgnore` matches are dropped too, so a spec the
 * project never runs is never queued or counted in the run.
 */
export function discoverPlaywrightSpecs(
  playwrightDir: string,
  excludePaths: string[] = [],
  project = "",
): string[] {
  const cfg = readPlaywrightSpecConfig(playwrightDir, project);
  const seen = new Set<string>();

  for (const pattern of cfg.testMatch) {
    for (const match of fs.globSync(pattern, { cwd: cfg.testDir })) {
      const abs = path.resolve(cfg.testDir, match);
      try {
        if (!fs.statSync(abs).isFile()) continue;
      } catch {
        continue;
      }
      if (matchesFile(abs, cfg.testIgnore)) continue;
      const rel = path.relative(playwrightDir, abs).split(path.sep).join("/");
      if (seen.has(rel)) continue;
      seen.add(rel);
    }
  }

  const isExcluded = (p: string): boolean =>
    excludePaths.some((ex) => p === ex || p.endsWith("/" + ex) || p.startsWith(ex));
  return [...seen].filter((p) => !isExcluded(p)).sort();
}

/**
 * Parse playwright.config for top-level `testDir` (default `"."`) and
 * `testMatch` (default Playwright's `**\/*.@(spec|test).@(c|m)?[jt]s?(x)`).
 *
 * `testIgnore` is read from the `project` entry of `projects: [...]`, else
 * from the top level (Playwright's precedence). A value that isn't string or
 * regex literals is reported as a warning and ignores nothing.
 * shortcut: per-project `testMatch`/`testDir` aren't read; read them when a
 * dispatched project narrows its specs with those instead of testIgnore.
 *
 * Regex `testMatch` (e.g. `/test_setup\.ts/`) is unsupported by the glob
 * matcher; falls back to the default. Callers handle file-name exclusions
 * via the `excludePaths` arg to discoverPlaywrightSpecs instead.
 */
export function readPlaywrightSpecConfig(
  playwrightDir: string,
  project = "",
): PlaywrightSpecConfig {
  let testDirRel = PLAYWRIGHT_DEFAULT_TEST_DIR;
  let testMatch: string[] = [...PLAYWRIGHT_DEFAULT_TEST_MATCH];
  let testIgnore: FilePattern[] = [];

  for (const name of [
    "playwright.config.ts",
    "playwright.config.js",
    "playwright.config.mjs",
    "playwright.config.cjs",
  ]) {
    const cfgPath = path.join(playwrightDir, name);
    if (!fs.existsSync(cfgPath)) continue;
    const raw = stripJSComments(fs.readFileSync(cfgPath, "utf8"));
    const text = topLevelConfigBody(raw);
    const dirVal = extractStringProp(text, "testDir");
    if (dirVal) testDirRel = dirVal;
    const matchVal = extractStringOrArrayProp(text, "testMatch");
    if (matchVal.length > 0) testMatch = matchVal;
    const projectBody = project ? findProjectBody(raw, project) : null;
    let ignoreVal =
      projectBody === null ? undefined : extractPatternProp(projectBody, "testIgnore");
    if (ignoreVal === undefined) ignoreVal = extractPatternProp(text, "testIgnore");
    if (ignoreVal === null) {
      core.warning(
        `${name}: testIgnore for project "${project}" is not string or regex literals; ` +
          "queuing its ignored specs too",
      );
    } else if (ignoreVal) testIgnore = ignoreVal;
    break;
  }

  return {
    testDir: path.resolve(playwrightDir, testDirRel),
    testMatch,
    testIgnore,
  };
}

/** Whether an absolute file path matches a pattern, the way Playwright's createFileMatcher does. */
function matchesFile(abs: string, patterns: FilePattern[]): boolean {
  const unixPath = abs.split(path.sep).join("/");
  return patterns.some((p) => {
    if (typeof p !== "string") {
      p.lastIndex = 0;
      return p.test(unixPath);
    }
    const glob = p.startsWith("**/") ? p : "**/" + p;
    // Playwright globs are case-insensitive (minimatch nocase).
    // shortcut: Playwright also sets minimatch dot:true, which path.matchesGlob lacks, so a glob
    // misses paths under a dot directory; switch to minimatch if a checkout lives under one.
    return path.posix.matchesGlob(unixPath.toLowerCase(), glob.toLowerCase());
  });
}

function topLevelConfigOpenIdx(raw: string): number | null {
  const m =
    /\b(?:export\s+default\b[^{;]*|module\.exports\s*=\s*(?:[A-Za-z_$][\w$]*\s*\(\s*)?)\{/.exec(
      raw,
    );
  return m ? m.index + m[0].length - 1 : null;
}

/**
 * Return the direct properties of the top-level Playwright config object
 * (nested `{ ... }` blocks such as `use`, `expect`, `metadata`, and project
 * objects inside `projects` are collapsed to `{}`).
 */
function topLevelConfigBody(raw: string): string {
  const openIdx = topLevelConfigOpenIdx(raw);
  if (openIdx !== null) {
    return extractDirectObjectBody(raw, openIdx).body;
  }
  return stripBlocks(raw, [
    [/\bprojects\s*:\s*\[/, "[", "]"],
    [/\buse\s*:\s*\{/, "{", "}"],
  ]);
}

/**
 * Extract the direct properties of the `{ ... }` object starting at `openIdx`,
 * skipping string/template/regex literals and replacing nested `{ ... }` blocks
 * with `{}` so property scans never read inside `metadata: {...}` or `use: {...}`.
 */
function extractDirectObjectBody(src: string, openIdx: number): { body: string; closeIdx: number } {
  let body = "";
  let depth = 0;
  let i = openIdx;
  let lastSig = "";
  while (i < src.length) {
    const ch = src[i]!;
    if (ch === "'" || ch === '"' || ch === "`") {
      const end = scanQuotedLiteral(src, i);
      if (depth === 1) body += src.slice(i, end);
      lastSig = ch;
      i = end;
      continue;
    }
    if (ch === "/" && (lastSig === "" || ":,=([!&|?{};\n".includes(lastSig))) {
      const end = scanRegexLiteral(src, i);
      if (depth === 1) body += src.slice(i, end);
      lastSig = "/";
      i = end;
      continue;
    }
    if (ch === "{") {
      depth++;
      if (depth === 2) body += "{}";
      lastSig = "{";
      i++;
      continue;
    }
    if (ch === "}") {
      depth--;
      if (depth === 0) return { body, closeIdx: i };
      lastSig = "}";
      i++;
      continue;
    }
    if (depth === 1) body += ch;
    if (ch !== " " && ch !== "\t" && ch !== "\r") lastSig = ch;
    i++;
  }
  return { body, closeIdx: src.length - 1 };
}

function scanQuotedLiteral(src: string, start: number): number {
  const quote = src[start]!;
  let j = start + 1;
  while (j < src.length) {
    if (src[j] === "\\") {
      j += 2;
      continue;
    }
    if (src[j] === quote) return j + 1;
    j++;
  }
  return j;
}

function scanRegexLiteral(src: string, start: number): number {
  let j = start + 1;
  let inClass = false;
  while (j < src.length) {
    const rc = src[j]!;
    if (rc === "\\") {
      j += 2;
      continue;
    }
    if (rc === "[") inClass = true;
    else if (rc === "]" && inClass) inClass = false;
    else if (rc === "/" && !inClass) {
      j++;
      while (j < src.length && /[dgimsuvy]/.test(src[j]!)) j++;
      return j;
    } else if (rc === "\n") {
      return j;
    }
    j++;
  }
  return j;
}

function skipWs(src: string, idx: number, endIdx: number): number {
  let i = idx;
  while (i < endIdx && (src[i] === " " || src[i] === "\t" || src[i] === "\r" || src[i] === "\n")) {
    i++;
  }
  return i;
}

/**
 * Locate the value start index (past `:` and whitespace) for a direct property
 * `key` (unquoted or single/double quoted) inside `src[startIdx..endIdx)`,
 * skipping string, template, and regex literals as well as nested `{}` / `[]`.
 */
function findObjectPropValueStart(
  src: string,
  startIdx: number,
  endIdx: number,
  key: string,
): number | null {
  let braceDepth = 0;
  let bracketDepth = 0;
  let atKeyPos = true;
  let lastSig = "";
  let i = startIdx;

  while (i < endIdx) {
    const ch = src[i]!;
    if (ch === " " || ch === "\t" || ch === "\r" || ch === "\n") {
      if (ch === "\n") lastSig = "\n";
      i++;
      continue;
    }
    if (ch === "'" || ch === '"') {
      const litEnd = scanQuotedLiteral(src, i);
      if (braceDepth === 0 && bracketDepth === 0 && atKeyPos) {
        const ws = skipWs(src, litEnd, endIdx);
        if (ws < endIdx && src[ws] === ":") {
          if (src.slice(i + 1, litEnd - 1) === key) {
            return skipWs(src, ws + 1, endIdx);
          }
          atKeyPos = false;
          lastSig = ":";
          i = ws + 1;
          continue;
        }
      }
      atKeyPos = false;
      lastSig = ch;
      i = litEnd;
      continue;
    }
    if (ch === "`") {
      const litEnd = scanQuotedLiteral(src, i);
      atKeyPos = false;
      lastSig = ch;
      i = litEnd;
      continue;
    }
    if (ch === "/" && (lastSig === "" || ":,=([!&|?{};\n".includes(lastSig))) {
      const litEnd = scanRegexLiteral(src, i);
      atKeyPos = false;
      lastSig = "/";
      i = litEnd;
      continue;
    }
    if (ch === "{") {
      braceDepth++;
      atKeyPos = false;
      lastSig = "{";
      i++;
      continue;
    }
    if (ch === "}") {
      if (braceDepth > 0) braceDepth--;
      atKeyPos = false;
      lastSig = "}";
      i++;
      continue;
    }
    if (ch === "[") {
      bracketDepth++;
      atKeyPos = false;
      lastSig = "[";
      i++;
      continue;
    }
    if (ch === "]") {
      if (bracketDepth > 0) bracketDepth--;
      atKeyPos = false;
      lastSig = "]";
      i++;
      continue;
    }
    if (braceDepth === 0 && bracketDepth === 0) {
      if (ch === "," || ch === ";") {
        atKeyPos = true;
        lastSig = ch;
        i++;
        continue;
      }
      if (atKeyPos && /[A-Za-z_$]/.test(ch)) {
        let idEnd = i + 1;
        while (idEnd < endIdx && /[A-Za-z0-9_$]/.test(src[idEnd]!)) idEnd++;
        const ws = skipWs(src, idEnd, endIdx);
        if (ws < endIdx && src[ws] === ":") {
          if (src.slice(i, idEnd) === key) {
            return skipWs(src, ws + 1, endIdx);
          }
          atKeyPos = false;
          lastSig = ":";
          i = ws + 1;
          continue;
        }
        atKeyPos = false;
        lastSig = src[idEnd - 1]!;
        i = idEnd;
        continue;
      }
    }
    atKeyPos = false;
    lastSig = ch;
    i++;
  }
  return null;
}

/**
 * The direct properties of the `projects: [...]` entry named `project`, or null
 * when there is none. Nested blocks (`use: {...}`, `metadata: {...}`) are omitted.
 */
function findProjectBody(raw: string, project: string): string | null {
  const openIdx = topLevelConfigOpenIdx(raw);
  let arrayStart: number | null = null;
  let searchEnd = raw.length;
  if (openIdx !== null) {
    const { closeIdx } = extractDirectObjectBody(raw, openIdx);
    searchEnd = closeIdx;
    arrayStart = findObjectPropValueStart(raw, openIdx + 1, closeIdx, "projects");
  } else {
    arrayStart = findObjectPropValueStart(raw, 0, raw.length, "projects");
  }
  if (arrayStart === null || raw[arrayStart] !== "[") return null;

  let i = arrayStart + 1;
  let bracketDepth = 1;
  let lastSig = "[";
  while (i < searchEnd) {
    const ch = raw[i]!;
    if (ch === "'" || ch === '"' || ch === "`") {
      i = scanQuotedLiteral(raw, i);
      lastSig = ch;
      continue;
    }
    if (ch === "/" && (lastSig === "" || ":,=([!&|?{};\n".includes(lastSig))) {
      i = scanRegexLiteral(raw, i);
      lastSig = "/";
      continue;
    }
    if (ch === "[") {
      bracketDepth++;
      lastSig = "[";
      i++;
      continue;
    }
    if (ch === "]") {
      bracketDepth--;
      if (bracketDepth === 0) break;
      lastSig = "]";
      i++;
      continue;
    }
    if (ch === "{" && bracketDepth === 1) {
      const obj = extractDirectObjectBody(raw, i);
      if (extractStringProp(obj.body, "name") === project) {
        return obj.body;
      }
      lastSig = "}";
      i = obj.closeIdx + 1;
      continue;
    }
    if (ch !== " " && ch !== "\t" && ch !== "\r") lastSig = ch;
    i++;
  }
  return null;
}

// A string literal (groups 1-2) or a regex literal (groups 3-4).
const PATTERN_LITERAL =
  /\s*(?:(['"`])((?:\\.|(?!\1)[^\\])*)\1|\/((?:\\.|\[(?:\\.|[^\]\\\n])*\]|[^/\\\n[])+)\/([dgimsuvy]*))/y;

/**
 * The patterns of `key` in text: undefined when the key is absent, null when its
 * value isn't a string or regex literal or an array of them.
 */
function extractPatternProp(text: string, key: string): FilePattern[] | null | undefined {
  let pos = findObjectPropValueStart(text, 0, text.length, key);
  if (pos === null) return undefined;
  const isArray = text[pos] === "[";
  if (isArray) pos++;
  const out: FilePattern[] = [];
  for (;;) {
    PATTERN_LITERAL.lastIndex = pos;
    const t = PATTERN_LITERAL.exec(text);
    if (!t) break;
    try {
      out.push(t[3] !== undefined ? new RegExp(t[3], t[4]) : t[2]!);
    } catch {
      return null;
    }
    pos = PATTERN_LITERAL.lastIndex;
    if (!isArray) {
      return /^\s*(?:,|}|$)/.test(text.slice(pos)) ? out : null;
    }
    const ws = /^\s*/.exec(text.slice(pos));
    pos += ws ? ws[0].length : 0;
    if (text[pos] === ",") {
      pos++;
      continue;
    }
    break;
  }
  return isArray && /^\s*\]\s*(?:,|}|$)/.test(text.slice(pos)) ? out : null;
}

/**
 * Strip JS/TS `//` and `/* ... *\/` comments while keeping string, template,
 * and regex literals intact so URLs or globs inside literals are preserved.
 */
function stripJSComments(src: string): string {
  let out = "";
  let i = 0;
  let lastSig = "";
  while (i < src.length) {
    const ch = src[i]!;
    if (ch === "'" || ch === '"' || ch === "`") {
      const quote = ch;
      let j = i + 1;
      while (j < src.length) {
        if (src[j] === "\\") {
          j += 2;
          continue;
        }
        if (src[j] === quote) {
          j++;
          break;
        }
        j++;
      }
      out += src.slice(i, j);
      lastSig = quote;
      i = j;
      continue;
    }
    if (ch === "/") {
      const next = src[i + 1];
      if (next === "/") {
        const nl = src.indexOf("\n", i + 2);
        if (nl === -1) break;
        out += "\n";
        lastSig = "\n";
        i = nl + 1;
        continue;
      }
      if (next === "*") {
        const end = src.indexOf("*/", i + 2);
        if (end === -1) break;
        out += " ";
        i = end + 2;
        continue;
      }
      if (lastSig === "" || ":,=([!&|?{};\n".includes(lastSig)) {
        let j = i + 1;
        let inClass = false;
        while (j < src.length) {
          const rc = src[j]!;
          if (rc === "\\") {
            j += 2;
            continue;
          }
          if (rc === "[") inClass = true;
          else if (rc === "]" && inClass) inClass = false;
          else if (rc === "/" && !inClass) {
            j++;
            while (j < src.length && /[dgimsuvy]/.test(src[j]!)) j++;
            break;
          } else if (rc === "\n") {
            break;
          }
          j++;
        }
        out += src.slice(i, j);
        lastSig = "/";
        i = j;
        continue;
      }
    }
    out += ch;
    if (ch !== " " && ch !== "\t" && ch !== "\r") {
      lastSig = ch;
    }
    i++;
  }
  return out;
}

/**
 * Replace each matching nested block (header regex + opener char +
 * matching closer at the same nesting level) with a single space, so
 * subsequent property scans don't see values that belong to the inner
 * block. Multiple passes are run for each opener/closer pair.
 */
function stripBlocks(
  text: string,
  rules: ReadonlyArray<readonly [RegExp, "{" | "[", "}" | "]"]>,
): string {
  let out = text;
  for (const [headerRe, opener, closer] of rules) {
    while (true) {
      const m = headerRe.exec(out);
      if (!m) break;
      const start = m.index + m[0].length - 1; // index of opener
      let depth = 1;
      let i = start + 1;
      while (i < out.length && depth > 0) {
        const ch = out[i];
        if (ch === opener) depth++;
        else if (ch === closer) depth--;
        i++;
      }
      if (depth !== 0) break; // unbalanced — bail to avoid infinite loop
      out = out.slice(0, m.index) + " " + out.slice(i);
    }
  }
  return out;
}

function extractStringProp(text: string, key: string): string | null {
  const pos = findObjectPropValueStart(text, 0, text.length, key);
  if (pos === null) return null;
  const m = /^(['"`])([^'"`]+)\1(?=\s*(?:,|}|$))/.exec(text.slice(pos));
  return m ? m[2]! : null;
}

function extractStringOrArrayProp(text: string, key: string): string[] {
  const pos = findObjectPropValueStart(text, 0, text.length, key);
  if (pos === null) return [];
  const rest = text.slice(pos);
  if (rest[0] === "[") {
    const close = rest.indexOf("]");
    if (close === -1) return [];
    const inner = rest.slice(1, close);
    return [...inner.matchAll(/['"`]([^'"`]+)['"`]/g)].map((m) => m[1]!);
  }
  const str = /^(['"`])([^'"`]+)\1(?=\s*(?:,|}|$))/.exec(rest);
  return str ? [str[2]!] : [];
}
