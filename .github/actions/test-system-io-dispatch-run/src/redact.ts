/**
 * Scrubs secret values (redact-values, redact-env-keys) out of what a worker uploads or archives:
 * each unit's reported error text and titles, and every text file under its iteration dir (the
 * runner's JSON or JUnit report, logs, the debug output). Runs after post-unit-command and before
 * the unit's /complete, so nothing reaches Test System IO unscrubbed.
 *
 * Images are left alone: a byte replace would corrupt them, and a secret is not stored in them as
 * text. A text file that can't be rewritten is deleted, so it can't be uploaded unscrubbed.
 */

import * as fs from "node:fs";
import * as path from "node:path";
import * as core from "@actions/core";
import type { InvocationRecord, SpecResult } from "./types";

export const REDACTED = "[REDACTED]";

// Shorter values would match ordinary text and wreck the report while protecting little.
export const MIN_REDACT_LENGTH = 8;

const IMAGE_RE = /\.(png|jpe?g|gif|webp|mp4|mov|webm)$/i;
// A file with a NUL byte in its first 8 KB is binary (as git decides it) and is skipped.
const BINARY_SNIFF_BYTES = 8000;

/**
 * The values to scrub: every non-empty redact-values line, and the value of every
 * redact-env-keys name, looked up in env (the Maestro --env values, then the process
 * environment). Throws on a name with no value, or on a value shorter than MIN_REDACT_LENGTH.
 */
export function resolveRedactValues(
  valuesInput: string,
  keysInput: string,
  env: Record<string, string>,
): string[] {
  const values: { label: string; value: string }[] = [];
  valuesInput.split("\n").forEach((line, i) => {
    const value = line.replace(/\r$/, "");
    if (value) values.push({ label: `redact-values line ${i + 1}`, value });
  });
  for (const key of keysInput.split(/\s+/).filter(Boolean)) {
    const value = env[key] ?? process.env[key];
    if (!value) throw new Error(`redact-env-keys: ${key} has no value to redact`);
    values.push({ label: `redact-env-keys ${key}`, value });
  }
  for (const { label, value } of values) {
    if (value.length < MIN_REDACT_LENGTH) {
      throw new Error(
        `${label} is shorter than ${MIN_REDACT_LENGTH} characters, too short to redact safely`,
      );
    }
  }
  return [...new Set(values.map((v) => v.value))];
}

/** Each value as it appears raw, JSON-escaped, XML-escaped and URL-encoded, longest first. */
export function redactionNeedles(values: string[]): string[] {
  const needles = new Set<string>();
  for (const v of values) {
    needles.add(v);
    needles.add(JSON.stringify(v).slice(1, -1));
    for (const x of xmlEscapings(v)) needles.add(x);
    needles.add(encodeURIComponent(v));
  }
  return [...needles].sort((a, b) => b.length - a.length);
}

// What an XML writer may leave raw or escape (named or numeric), depending on whether the value is
// text content or sits in a double- or single-quoted attribute.
const XML_OPTIONAL_ESCAPES: [string, string[]][] = [
  [">", ["&gt;"]],
  ['"', ["&quot;", "&#34;"]],
  ["'", ["&apos;", "&#39;"]],
];

/** v as an XML writer may write it: & and < always escaped, each of > " ' raw or escaped. */
function xmlEscapings(v: string): string[] {
  let forms = [v.replace(/&/g, "&amp;").replace(/</g, "&lt;")];
  for (const [ch, escapes] of XML_OPTIONAL_ESCAPES) {
    if (!v.includes(ch)) continue;
    forms = forms.flatMap((f) => [f, ...escapes.map((e) => f.split(ch).join(e))]);
  }
  return forms;
}

/** text with every needle replaced by REDACTED. */
export function redactText(text: string, needles: string[]): string {
  let out = text;
  for (const n of needles) if (out.includes(n)) out = out.split(n).join(REDACTED);
  return out;
}

/** Scrubs the reported error text, titles and screenshot names of a unit's results in place. */
export function redactResults(results: SpecResult[], needles: string[]): void {
  const scrub = (s: string | undefined) => (s === undefined ? s : redactText(s, needles));
  for (const r of results) {
    r.error_message = scrub(r.error_message);
    r.error_stack = scrub(r.error_stack);
    if (r.error_message === undefined) delete r.error_message;
    if (r.error_stack === undefined) delete r.error_stack;
    for (const tc of r.test_cases) {
      tc.title = redactText(tc.title, needles);
      tc.full_title = redactText(tc.full_title, needles);
      if (tc.error_message !== undefined) tc.error_message = redactText(tc.error_message, needles);
      if (tc.error_stack !== undefined) tc.error_stack = redactText(tc.error_stack, needles);
      for (const shot of tc.attachments?.screenshots ?? []) {
        if (shot.relative_path !== undefined) {
          shot.relative_path = redactText(shot.relative_path, needles);
        }
      }
    }
  }
}

/**
 * Scrubs the redact values out of a unit's results and its iteration dir before they are reported
 * or uploaded. If the dir can't be scrubbed, every invocation the unit archived
 * (invocations[unitInvocationsFrom..]) is dropped from the shard upload, wherever under the
 * iteration dir its report sits, and every spec is reported failed with its results withheld.
 */
export function redactUnit(opts: {
  outputDir: string;
  results: SpecResult[];
  needles: string[];
  invocations: InvocationRecord[];
  unitInvocationsFrom: number;
}): void {
  redactResults(opts.results, opts.needles);
  try {
    const changed = redactDir(opts.outputDir, opts.needles);
    if (changed > 0) core.info(`redacted ${changed} file(s) under ${opts.outputDir}`);
  } catch (err) {
    const message = redactText(
      `results withheld: ${opts.outputDir} could not be redacted (${(err as Error).message})`,
      opts.needles,
    );
    core.error(message);
    opts.invocations.splice(opts.unitInvocationsFrom);
    for (const r of opts.results) {
      r.status = "failed";
      r.test_cases = [];
      r.error_message = message;
      delete r.error_stack;
    }
  }
}

/**
 * Scrubs every text file under dir in place and returns how many changed. A file that can't be
 * read or rewritten is deleted (with a warning), so it isn't uploaded unscrubbed.
 */
export function redactDir(dir: string, needles: string[]): number {
  if (!fs.existsSync(dir)) return 0;
  let changed = 0;
  for (const ent of fs.readdirSync(dir, { recursive: true, withFileTypes: true }) as fs.Dirent[]) {
    if (!ent.isFile() || IMAGE_RE.test(ent.name)) continue;
    const file = path.join(ent.parentPath, ent.name);
    try {
      const buf = fs.readFileSync(file);
      if (buf.subarray(0, BINARY_SNIFF_BYTES).includes(0)) continue;
      const text = buf.toString("utf8");
      const scrubbed = /\.json$/i.test(ent.name)
        ? (redactJSONText(text, needles) ?? redactText(text, needles))
        : redactText(text, needles);
      if (scrubbed !== text) {
        fs.writeFileSync(file, scrubbed);
        changed++;
      }
    } catch (e) {
      core.warning(`could not redact ${file}; deleting it: ${(e as Error).message}`);
      fs.rmSync(file, { force: true });
    }
  }
  return changed;
}

/**
 * text, a JSON document, with needles scrubbed out of every decoded string and key and serialized
 * again in its own indentation; text itself when nothing changed, or null when it isn't JSON. Decoding
 * first catches a value escaped more than once (a hook's JSON output inside a JSON report), which no
 * needle over the file's text matches.
 */
function redactJSONText(text: string, needles: string[]): string | null {
  let doc: unknown;
  try {
    doc = JSON.parse(text);
  } catch {
    return null;
  }
  let changed = false;
  const scrub = (s: string) => {
    const out = redactText(s, needles);
    if (out !== s) changed = true;
    return out;
  };
  const walk = (v: unknown): unknown => {
    if (typeof v === "string") return scrub(v);
    if (Array.isArray(v)) return v.map(walk);
    if (v !== null && typeof v === "object") {
      return Object.fromEntries(Object.entries(v).map(([k, x]) => [scrub(k), walk(x)]));
    }
    return v;
  };
  const scrubbed = walk(doc);
  if (!changed) return text;
  const indent = /^[[{][ \t]*\r?\n([ \t]+)/.exec(text)?.[1] ?? "";
  return JSON.stringify(scrubbed, null, indent) + (text.endsWith("\n") ? "\n" : "");
}
