/**
 * Which of a worker's archived JSON reports and screenshots its shard uploads, and under what names.
 * Sibling imports carry the `.ts` extension so `node --test` loads it directly; upload.ts registers and
 * uploads what this returns.
 */

import * as fs from "node:fs";
import * as path from "node:path";
import { imageContentType } from "./mime.ts";
import { redactText } from "./redact.ts";
import type { InvocationRecord, UploadPart } from "./types";

/**
 * The JSON reports that exist on disk, across every invocation, named for the upload: one file is
 * `playwright-results.json`, several are `playwright-results-<n>.json`. A report listed but missing on disk is
 * left out, so the names reflect what actually uploads.
 */
export function shardJsonParts(invocations: InvocationRecord[]): UploadPart[] {
  const existing: string[] = [];
  for (const inv of invocations) {
    for (const jsonPath of [inv.playwrightJsonPath, ...(inv.additionalJsonPaths ?? [])]) {
      if (fs.existsSync(jsonPath)) existing.push(jsonPath);
    }
  }
  const multi = existing.length > 1;
  return existing.map((absPath, j) => ({
    absPath,
    relPath: multi ? `playwright-results-${j}.json` : "playwright-results.json",
    size: fs.statSync(absPath).size,
  }));
}

/**
 * The images under each invocation's `<iterDir>/output`, named by their path below it (prefixed
 * `iter-<i>/` when there are several invocations, so names can't collide), with needles redacted out of
 * the name: Playwright names a test's output folder after its title. Names stay unique after redaction
 * (uniqueName). The image itself is unchanged.
 */
export function shardScreenshotParts(
  invocations: InvocationRecord[],
  needles: string[],
): UploadPart[] {
  const parts: UploadPart[] = [];
  const used = new Set<string>();
  for (let i = 0; i < invocations.length; i++) {
    const outputRoot = path.join(invocations[i]!.iterDir, "output");
    if (!fs.existsSync(outputRoot)) continue;
    for (const img of listImages(outputRoot)) {
      const relPath = invocations.length > 1 ? `iter-${i}/${img.relPath}` : img.relPath;
      parts.push({ ...img, relPath: uniqueName(redactText(relPath, needles), used) });
    }
  }
  return parts;
}

function listImages(root: string): UploadPart[] {
  const out: UploadPart[] = [];
  let entries: fs.Dirent[];
  try {
    entries = fs.readdirSync(root, { recursive: true, withFileTypes: true }) as fs.Dirent[];
  } catch {
    return out;
  }
  for (const ent of entries) {
    if (!ent.isFile()) continue;
    const dir = ent.parentPath || (ent as unknown as { path?: string }).path || root;
    const abs = path.join(dir, ent.name);
    const ct = imageContentType(abs);
    if (!ct) continue;
    let stat: fs.Stats;
    try {
      stat = fs.statSync(abs);
    } catch {
      continue;
    }
    out.push({
      absPath: abs,
      relPath: path.relative(root, abs).split(path.sep).join("/"),
      size: stat.size,
      contentType: ct,
    });
  }
  return out;
}

/**
 * name, or when used already holds it the first free `<stem>-<n><ext>` (n from 2), added to used.
 * Redaction can map two names to one, and Test System IO stores an upload under its name, so the
 * second would overwrite the first.
 */
export function uniqueName(name: string, used: Set<string>): string {
  let out = name;
  if (used.has(out)) {
    const ext = path.posix.extname(path.posix.basename(name));
    const stem = name.slice(0, name.length - ext.length);
    for (let n = 2; used.has(out); n++) out = `${stem}-${n}${ext}`;
  }
  used.add(out);
  return out;
}
