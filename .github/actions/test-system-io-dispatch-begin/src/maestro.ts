/** Maestro flow discovery for dispatch-begin: walks *.yml/*.yaml flow files under a directory. */

import * as fs from "node:fs";
import * as path from "node:path";

const MAESTRO_FLOW_RE = /\.ya?ml$/;
// Helper flows (e.g. `_connect_check.yml`) and chooser flows consumed via
// `runFlow:` rather than dispatched directly — not real test cases.
const MAESTRO_HELPER_RE = /^_/;
const MAESTRO_PICKER_RE = /_picker\.ya?ml$/;

export interface MaestroDiscoveryOptions {
  /**
   * Relative to maestroDir. Each may point at a directory (walked recursively) or a single flow
   * file; the flows of every path are queued once each.
   */
  searchPath: string | string[];
  /** Flow dropped if its `tags:` list shares any tag with this list. Empty array = no filter. */
  excludeTags: string[];
  /** Flow dropped if its path relative to maestroDir matches any of these globs (see globToRegExp). */
  excludePaths?: string[];
}

/**
 * Returns sorted, de-duplicated flow paths relative to maestroDir from every searchPath. A file
 * searchPath contributes just that file.
 */
export function discoverMaestroSpecs(maestroDir: string, opts: MaestroDiscoveryOptions): string[] {
  const searchPaths = Array.isArray(opts.searchPath) ? opts.searchPath : [opts.searchPath];
  if (searchPaths.length === 0) {
    throw new Error("maestro flow discovery needs at least one maestro-flow-path");
  }
  const excluded = (opts.excludePaths ?? []).map(globToRegExp);
  const out = new Set<string>();
  for (const searchPath of searchPaths) {
    for (const spec of discoverFromPath(maestroDir, searchPath, opts.excludeTags)) {
      if (!excluded.some((re) => re.test(spec))) out.add(spec);
    }
  }
  return [...out].sort();
}

/**
 * Converts a path glob to an anchored RegExp over forward-slash paths: `**` matches any number of
 * path segments (`**\/` also matches none), `*` anything but `/`, `?` one character but `/`.
 */
export function globToRegExp(glob: string): RegExp {
  let re = "";
  for (let i = 0; i < glob.length; i++) {
    const ch = glob[i]!;
    if (ch === "*" && glob[i + 1] === "*") {
      if (glob[i + 2] === "/") {
        re += "(?:.*/)?";
        i += 2;
      } else {
        re += ".*";
        i += 1;
      }
    } else if (ch === "*") {
      re += "[^/]*";
    } else if (ch === "?") {
      re += "[^/]";
    } else {
      re += ch.replace(/[.+^${}()|[\]\\]/g, "\\$&");
    }
  }
  return new RegExp(`^${re}$`);
}

function discoverFromPath(maestroDir: string, searchPath: string, excludeTags: string[]): string[] {
  const target = path.join(maestroDir, searchPath);
  let stat: fs.Stats;
  try {
    stat = fs.statSync(target);
  } catch (e) {
    throw new Error(
      `maestro flow discovery could not find "${target}" — check maestro-dir/maestro-flow-path ` +
        `(maestro-dir="${maestroDir}", maestro-flow-path="${searchPath}"): ${(e as Error).message}`,
    );
  }

  if (stat.isFile()) {
    if (!MAESTRO_FLOW_RE.test(target)) {
      throw new Error(`maestro-flow-path "${searchPath}" is a file but doesn't match *.yml/*.yaml`);
    }
    if (!isEligibleFlowFile(target, path.basename(target), excludeTags)) {
      return [];
    }
    return [toRelative(maestroDir, target)];
  }

  const out: string[] = [];
  walk(target, maestroDir, excludeTags, out);
  return out;
}

/** Splits a whitespace-separated path or glob list input. */
export function parseMaestroPathList(raw: string): string[] {
  return raw.split(/\s+/).filter(Boolean);
}

function isEligibleFlowFile(absPath: string, baseName: string, excludeTags: string[]): boolean {
  if (MAESTRO_HELPER_RE.test(baseName) || MAESTRO_PICKER_RE.test(baseName)) {
    return false;
  }
  if (excludeTags.length > 0 && shareAny(readMaestroFlowTags(absPath), excludeTags)) {
    return false;
  }
  return true;
}

function walk(dir: string, maestroDir: string, excludeTags: string[], out: string[]): void {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      walk(full, maestroDir, excludeTags, out);
    } else if (ent.isFile() && MAESTRO_FLOW_RE.test(ent.name)) {
      if (!isEligibleFlowFile(full, ent.name, excludeTags)) continue;
      out.push(toRelative(maestroDir, full));
    }
  }
}

/**
 * Reads a flow file's `tags:` YAML block (list form, e.g.
 * `tags:\n  - MM-T1325\n  - @known_issue`) or inline flow form
 * (`tags: [MM-T1325, "@known_issue"]`). Tolerant, narrow string
 * extraction rather than a full YAML parser — flow headers are a small,
 * well-known shape (see mattermost-mobile's detox/maestro/flows/*.yml).
 * Returns [] when absent or unparseable.
 */
export function readMaestroFlowTags(absPath: string): string[] {
  let text: string;
  try {
    text = fs.readFileSync(absPath, "utf8");
  } catch {
    return [];
  }
  return parseMaestroFlowTags(text);
}

export function parseMaestroFlowTags(text: string): string[] {
  const inline = /^tags:\s*\[([^\]]*)\]\s*$/m.exec(text);
  if (inline) {
    return [...inline[1]!.matchAll(/['"]?([^,'"\s]+)['"]?/g)]
      .map((m) => m[1]!)
      .filter((s) => s.length > 0);
  }
  const block = /^tags:[ \t]*\n((?:[ \t]+-[ \t]*.+\n?)+)/m.exec(text);
  if (!block) return [];
  return [...block[1]!.matchAll(/^[ \t]+-[ \t]*['"]?([^'"\n]+?)['"]?[ \t]*$/gm)].map((m) =>
    m[1]!.trim(),
  );
}

/** True when a and b share at least one element. */
function shareAny(a: string[], b: string[]): boolean {
  if (a.length === 0 || b.length === 0) return false;
  const setB = new Set(b);
  for (const x of a) if (setB.has(x)) return true;
  return false;
}

function toRelative(maestroDir: string, full: string): string {
  return path.relative(maestroDir, full).split(path.sep).join("/");
}
