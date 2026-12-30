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
import * as crypto from "node:crypto";
import * as path from "node:path";

// Playwright's documented default testMatch is `**/*.@(spec|test).?(c|m)[jt]s?(x)`.
// Node's fs.globSync only supports the standard glob alphabet (no extended
// `@(...)` / `?(...)`), so we expand it into brace form.
const PLAYWRIGHT_DEFAULT_TEST_MATCH = ["**/*.{spec,test}.{ts,tsx,js,jsx,mjs,cjs,mts,cts}"];
const PLAYWRIGHT_DEFAULT_TEST_DIR = ".";

export interface PlaywrightSpecConfig {
  /** Resolved absolute path of the test root directory. */
  testDir: string;
  /** testMatch glob entries relative to testDir. */
  testMatch: string[];
}

/**
 * Walk the Playwright test root for files matching `testMatch` and
 * return paths relative to playwrightDir with `/` separators.
 *
 * `excludePaths` is applied as a final pass — used by the controller
 * to drop framework-internal files (e.g. test_setup.ts that runs as a
 * project dependency, not as a dispatched unit) without forcing the
 * consumer to encode that in their config.
 */
export function discoverPlaywrightSpecs(
  playwrightDir: string,
  excludePaths: string[] = [],
): string[] {
  const cfg = readPlaywrightSpecConfig(playwrightDir);
  const seen = new Set<string>();

  for (const pattern of cfg.testMatch) {
    for (const match of fs.globSync(pattern, { cwd: cfg.testDir })) {
      const abs = path.resolve(cfg.testDir, match);
      try {
        if (!fs.statSync(abs).isFile()) continue;
      } catch {
        continue;
      }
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
 * Per-project `testMatch` overrides aren't read — those gate which specs
 * a `--project=name` invocation runs, not which files exist on disk.
 * Workers pass `--project=` themselves at run time.
 *
 * Regex `testMatch` (e.g. `/test_setup\.ts/`) is unsupported by the glob
 * matcher; falls back to the default. Callers handle file-name exclusions
 * via the `excludePaths` arg to discoverPlaywrightSpecs instead.
 */
export function readPlaywrightSpecConfig(playwrightDir: string): PlaywrightSpecConfig {
  let testDirRel = PLAYWRIGHT_DEFAULT_TEST_DIR;
  let testMatch: string[] = [...PLAYWRIGHT_DEFAULT_TEST_MATCH];

  for (const name of [
    "playwright.config.ts",
    "playwright.config.js",
    "playwright.config.mjs",
    "playwright.config.cjs",
  ]) {
    const cfgPath = path.join(playwrightDir, name);
    if (!fs.existsSync(cfgPath)) continue;
    const raw = fs.readFileSync(cfgPath, "utf8");
    // Strip nested blocks that carry their own testMatch (per-project
    // overrides under `projects: [...]`) or noise that would mislead the
    // top-level scan (`use: { ... }`).
    const text = stripBlocks(raw, [
      [/\bprojects\s*:\s*\[/, "[", "]"],
      [/\buse\s*:\s*\{/, "{", "}"],
    ]);
    const dirVal = extractStringProp(text, "testDir");
    if (dirVal) testDirRel = dirVal;
    const matchVal = extractStringOrArrayProp(text, "testMatch");
    if (matchVal.length > 0) testMatch = matchVal;
    break;
  }

  return {
    testDir: path.resolve(playwrightDir, testDirRel),
    testMatch,
  };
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
  const re = new RegExp(`\\b${key}\\s*:\\s*['"\`]([^'"\`]+)['"\`]`);
  const m = re.exec(text);
  return m ? m[1]! : null;
}

function extractStringOrArrayProp(text: string, key: string): string[] {
  const arrayRe = new RegExp(`\\b${key}\\s*:\\s*\\[([^\\]]*)\\]`);
  const arr = arrayRe.exec(text);
  if (arr) {
    const inner = arr[1] ?? "";
    return [...inner.matchAll(/['"`]([^'"`]+)['"`]/g)].map((m) => m[1]!);
  }
  const stringRe = new RegExp(`\\b${key}\\s*:\\s*['"\`]([^'"\`]+)['"\`]`);
  const str = stringRe.exec(text);
  if (str) return [str[1]!];
  return [];
}

const MAX_LISTED_SPEC_ERRORS = 10;

/**
 * Literal Playwright tags declared in a spec file: every string literal inside a `tag:` property
 * value, e.g. `{tag: '@a'}`, `{tag: ['@a', "@b"]}` (multi-line, nested brackets, backtick strings
 * without `${}`), on a test or a `test.describe`. Comments and string contents are not scanned
 * for `tag:`.
 *
 * Static text scan, so tags passed through identifiers (`{tag: [MY_TAG]}`, imported constants,
 * spreads) are NOT resolved; only the literals next to them are seen. Regex literals containing
 * quotes can confuse the scan. Returns unique tags in first-seen order.
 */
export function readPlaywrightSpecTags(source: string): string[] {
  const tags = new Set<string>();
  const n = source.length;
  let i = 0;
  while (i < n) {
    const skipped = skipCommentOrString(source, i);
    if (skipped) {
      // A quoted key ('tag': ...) is still a tag property.
      if (skipped.text === "tag") {
        const colon = colonAfter(source, skipped.end);
        if (colon >= 0) {
          i = collectTagValue(source, colon + 1, tags);
          continue;
        }
      }
      i = skipped.end;
      continue;
    }
    if (
      source.startsWith("tag", i) &&
      !/[\w$.]/.test(source[i - 1] ?? "") &&
      !/[\w$]/.test(source[i + 3] ?? "")
    ) {
      const colon = colonAfter(source, i + 3);
      if (colon >= 0) {
        i = collectTagValue(source, colon + 1, tags);
        continue;
      }
    }
    i++;
  }
  return [...tags];
}

/** Index of the `:` following optional whitespace and comments at `from`, or -1. */
function colonAfter(source: string, from: number): number {
  let j = from;
  while (j < source.length) {
    if (/\s/.test(source[j]!)) j++;
    else {
      const c = skipCommentOrString(source, j);
      if (c && c.text === null && !/['"`]/.test(source[j]!)) j = c.end;
      else break;
    }
  }
  return source[j] === ":" ? j : -1;
}

/**
 * If a comment or string literal starts at `i`, returns where it ends and, for a string, its
 * text (null for a comment). Template literals (with nested interpolations) are skipped whole;
 * one with `${}` has null text.
 */
function skipCommentOrString(
  source: string,
  i: number,
): { end: number; text: string | null } | null {
  const ch = source[i];
  if (ch === "/" && source[i + 1] === "/") {
    const nl = source.indexOf("\n", i);
    return { end: nl < 0 ? source.length : nl + 1, text: null };
  }
  if (ch === "/" && source[i + 1] === "*") {
    const close = source.indexOf("*/", i + 2);
    return { end: close < 0 ? source.length : close + 2, text: null };
  }
  if (ch === "`") return skipTemplate(source, i);
  if (ch === "'" || ch === '"') {
    let j = i + 1;
    while (j < source.length && source[j] !== ch) {
      if (source[j] === "\\") j++;
      j++;
    }
    return { end: Math.min(j + 1, source.length), text: decodeEscapes(source.slice(i + 1, j)) };
  }
  return null;
}

/**
 * Skips a template literal as one unit, including `${ ... }` interpolations (which may hold
 * nested templates, strings, comments and braces). Text is null when it has an interpolation.
 */
function skipTemplate(source: string, i: number): { end: number; text: string | null } {
  let j = i + 1;
  let interpolated = false;
  while (j < source.length && source[j] !== "`") {
    if (source[j] === "\\") j += 2;
    else if (source[j] === "$" && source[j + 1] === "{") {
      interpolated = true;
      j += 2;
      let depth = 1;
      while (j < source.length && depth > 0) {
        const inner = skipCommentOrString(source, j);
        if (inner) {
          j = inner.end;
          continue;
        }
        if (source[j] === "{") depth++;
        else if (source[j] === "}") depth--;
        j++;
      }
    } else j++;
  }
  const end = Math.min(j + 1, source.length);
  return { end, text: interpolated ? null : decodeEscapes(source.slice(i + 1, j)) };
}

/** Decodes JS string escapes (\n, \xXX, \uXXXX, \u{...}, line continuations) without evaluating code. */
function decodeEscapes(raw: string): string {
  if (!raw.includes("\\")) return raw;
  const simple: Record<string, string> = {
    n: "\n",
    t: "\t",
    r: "\r",
    b: "\b",
    f: "\f",
    v: "\v",
    "0": "\0",
  };
  return raw.replace(
    /\\(?:u\{([0-9a-fA-F]+)\}|u([0-9a-fA-F]{4})|x([0-9a-fA-F]{2})|\r\n|([\s\S]))/g,
    (_m, brace?: string, u4?: string, x2?: string, ch?: string) => {
      const hex = brace ?? u4 ?? x2;
      if (hex !== undefined) {
        const cp = parseInt(hex, 16);
        return cp <= 0x10ffff ? String.fromCodePoint(cp) : "";
      }
      if (ch === undefined || ch === "\n" || ch === "\r" || ch === "\u2028" || ch === "\u2029")
        return "";
      return simple[ch] ?? ch;
    },
  );
}

/**
 * Collects the string literals of one property value starting at `from` (just after the `:`),
 * stopping at the `,` / closer that ends it at nesting depth 0. Returns the index to resume at.
 */
function collectTagValue(source: string, from: number, out: Set<string>): number {
  let depth = 0;
  let j = from;
  while (j < source.length) {
    const skipped = skipCommentOrString(source, j);
    if (skipped) {
      if (skipped.text !== null && skipped.text !== "") out.add(skipped.text);
      j = skipped.end;
      continue;
    }
    const ch = source[j]!;
    if (ch === "[" || ch === "(" || ch === "{") depth++;
    else if (ch === "]" || ch === ")" || ch === "}") {
      if (depth === 0) return j;
      depth--;
    } else if (ch === "," && depth === 0) return j + 1;
    j++;
  }
  return j;
}

function readSpecTagsFromFile(playwrightDir: string, spec: string): string[] {
  try {
    return readPlaywrightSpecTags(fs.readFileSync(path.join(playwrightDir, spec), "utf8"));
  } catch {
    return [];
  }
}

export interface PlaywrightSortOptions {
  /**
   * Spec files declaring any of these tags dispatch before every other spec. The list is ordered: specs
   * carrying an earlier tag dispatch before specs carrying a later one, and a spec carrying several of them
   * goes with its earliest.
   */
  sortFirst: string[];
  /**
   * Spec files declaring any of these tags dispatch after every other spec. The list is ordered: specs
   * carrying a later tag dispatch after specs carrying an earlier one, and a spec carrying several of them
   * goes with its latest.
   */
  sortLast: string[];
}

/** Index of the first (`first`) or last item of `list` that `tags` contains, or -1 when none is. */
function listPosition(tags: string[], list: string[], pick: "first" | "last"): number {
  const set = new Set(tags);
  const found = list.map((tag, i) => (set.has(tag) ? i : -1)).filter((i) => i >= 0);
  if (found.length === 0) return -1;
  return pick === "first" ? found[0]! : found[found.length - 1]!;
}

/**
 * Orders specs (paths relative to playwrightDir) into [sortFirst groups] | [neither] | [sortLast groups],
 * with one group per listed tag in list order (see PlaywrightSortOptions). `orderBucket` re-orders within
 * each group (e.g. longest-first); by default each group keeps its given order. Throws when a spec matches
 * both lists, naming the first MAX_LISTED_SPEC_ERRORS of them. With both lists empty the specs are returned
 * as given and the caller's own ordering applies to the whole list.
 */
export function sortPlaywrightSpecsByTags(
  playwrightDir: string,
  specs: string[],
  opts: PlaywrightSortOptions,
  orderBucket: (bucket: string[]) => string[] = (b) => b,
): string[] {
  if (opts.sortFirst.length === 0 && opts.sortLast.length === 0) return orderBucket(specs);
  const head: string[][] = opts.sortFirst.map(() => []);
  const middle: string[] = [];
  const tail: string[][] = opts.sortLast.map(() => []);
  const conflicts: string[] = [];
  for (const s of specs) {
    const tags = readSpecTagsFromFile(playwrightDir, s);
    const first = listPosition(tags, opts.sortFirst, "first");
    const last = listPosition(tags, opts.sortLast, "last");
    if (first >= 0 && last >= 0) conflicts.push(`${s} (tags: ${tags.join(" ")})`);
    else if (first >= 0) head[first]!.push(s);
    else if (last >= 0) tail[last]!.push(s);
    else middle.push(s);
  }
  if (conflicts.length > 0) {
    const shown = conflicts.slice(0, MAX_LISTED_SPEC_ERRORS).map((c) => `  ${c}`);
    if (conflicts.length > shown.length) {
      shown.push(`  ...and ${conflicts.length - shown.length} more`);
    }
    throw new Error(
      `${conflicts.length} playwright spec(s) match both playwright-sort-first ` +
        `(${opts.sortFirst.join(",")}) and playwright-sort-last (${opts.sortLast.join(",")}):\n` +
        shown.join("\n"),
    );
  }
  return [...head.flatMap(orderBucket), ...orderBucket(middle), ...tail.flatMap(orderBucket)];
}

/** Splits `playwright-include-specs`: newline- or comma-separated, trimmed, empties dropped. */
export function parseSpecPatterns(raw: string): string[] {
  return raw
    .split(/[\n,]/)
    .map((s) => s.trim().replace(/^\.\//, ""))
    .filter((s) => s.length > 0);
}

/** Glob to regex: `**` crosses `/`, `*` and `?` do not. No other glob syntax. */
function globToRegExp(glob: string): RegExp {
  let re = "";
  for (let i = 0; i < glob.length; i++) {
    const ch = glob[i]!;
    if (ch === "*") {
      if (glob[i + 1] === "*") {
        i++;
        if (glob[i + 1] === "/") {
          i++;
          re += "(?:.*/)?";
        } else re += ".*";
      } else re += "[^/]*";
    } else if (ch === "?") re += "[^/]";
    else re += ch.replace(/[.+^${}()|[\]\\]/g, "\\$&");
  }
  return new RegExp(`^${re}$`);
}

/**
 * Drops every spec matching one of the globs (same syntax and path base as
 * `playwright-include-specs`), so specs that a lane can never run are not registered at all.
 * Runs before the cap, so excluded specs never count against `playwright-max-specs`.
 */
export function excludePlaywrightSpecs(specs: string[], exclude: string[]): string[] {
  if (exclude.length === 0) return specs;
  const matchers = exclude.map(globToRegExp);
  return specs.filter((s) => !matchers.some((m) => m.test(s)));
}

export interface PlaywrightSelectOptions {
  /** Max spec files to keep, as given in the action input ("" = no cap, whatever the mode). */
  maxSpecs: string;
  /** Seed string (PR number or commit SHA). Required in hash mode when maxSpecs is set. */
  seed: string;
  /** Paths or globs (relative to the playwright dir) that are always kept, counted against the cap. */
  include: string[];
  /** "rotate" (default) or "hash". */
  mode?: string;
  /** Rotate mode: non-negative integer counter (PR number, commit count) choosing the window. */
  index?: string;
  /** Receives the "rotate window j of K" line. */
  log?: (message: string) => void;
}

/**
 * Deterministically caps the spec list. Mirrors the mobile repo's select-pr-specs: each spec is
 * ranked by sha256(`${seed}:${specPath}`); included specs come first, then ascending rank; the
 * first `maxSpecs` are kept and returned sorted. The same seed gives the same result whatever the
 * input order, and adding or removing a spec changes at most one pick. Included specs beyond the
 * cap are themselves ranked and truncated. Throws on a non-positive-integer cap or an empty seed.
 *
 * Rotate mode (round-robin): included specs are always kept; the rest are ordered by the constant
 * salt sha256("rotation:<path>") and split into K = ceil(n / W) windows of W = max - included
 * specs; window `index % K` is kept, the last one wrapping to the start of the order so every window
 * has W specs. Every spec is covered over K consecutive indices. If included specs alone reach the
 * cap, they are ranked by the same salt and truncated.
 */
export function selectPlaywrightSpecs(specs: string[], opts: PlaywrightSelectOptions): string[] {
  const mode = (opts.mode ?? "").trim() || "rotate";
  if (mode !== "hash" && mode !== "rotate") {
    throw new Error(`playwright-select-mode must be "hash" or "rotate", got "${opts.mode}"`);
  }
  const rawMax = opts.maxSpecs.trim();
  if (rawMax === "") return specs;
  if (!/^[1-9][0-9]*$/.test(rawMax)) {
    throw new Error(`playwright-max-specs must be a positive integer, got "${opts.maxSpecs}"`);
  }
  const max = Number(rawMax);
  const matchers = opts.include.map(globToRegExp);
  const sha = (salt: string, spec: string): string =>
    crypto.createHash("sha256").update(`${salt}:${spec}`).digest("hex");
  const byRank = (salt: string) => (a: string, b: string) => {
    const ra = sha(salt, a);
    const rb = sha(salt, b);
    return ra < rb ? -1 : ra > rb ? 1 : 0;
  };
  const unique = [...new Set(specs)];

  if (mode === "rotate") {
    const rawIndex = (opts.index ?? "").trim();
    if (!/^[0-9]+$/.test(rawIndex) || !Number.isSafeInteger(Number(rawIndex))) {
      throw new Error(
        `playwright-select-index must be a non-negative integer in rotate mode, got "${opts.index ?? ""}"`,
      );
    }
    const index = Number(rawIndex);
    const included = unique.filter((sp) => matchers.some((m) => m.test(sp)));
    const candidates = unique.filter((sp) => !included.includes(sp)).sort(byRank("rotation"));
    if (included.length >= max) {
      return included.sort(byRank("rotation")).slice(0, max).sort();
    }
    const w = max - included.length;
    if (candidates.length <= w) return [...included, ...candidates].sort();
    const k = Math.ceil(candidates.length / w);
    const j = index % k;
    const window: string[] = [];
    for (let t = 0; t < w; t++) window.push(candidates[(j * w + t) % candidates.length]!);
    const result = [...included, ...window].sort();
    opts.log?.(`rotate window ${j} of ${k} (kept ${result.length} of ${unique.length})`);
    return result;
  }

  if (opts.seed.trim() === "") {
    throw new Error("playwright-select-seed is required when playwright-max-specs is set");
  }
  const seed = opts.seed.trim();
  const rank = (spec: string): string => sha(seed, spec);
  const ranked = unique
    .map((spec) => ({ spec, rank: rank(spec), included: matchers.some((m) => m.test(spec)) }))
    .sort((a, b) => {
      if (a.included !== b.included) return a.included ? -1 : 1;
      return a.rank < b.rank ? -1 : a.rank > b.rank ? 1 : 0;
    });
  return ranked
    .slice(0, max)
    .map((r) => r.spec)
    .sort();
}
