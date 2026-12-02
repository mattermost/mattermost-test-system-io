/** Strip refs/heads/ or refs/tags/. Mirrors server stripRefPrefix. */
export function stripRefPrefix(branch: string): string {
  return branch.replace(/^refs\/heads\//, '').replace(/^refs\/tags\//, '');
}

/** Parse pr-N from a branch or GitHub ref. Mirrors server parsePRBranch. */
export function parsePRBranch(branch: string): number | undefined {
  const short = stripRefPrefix(branch);
  const prMatch = short.match(/^pr-(\d+)/i) || branch.match(/^refs\/pull\/(\d+)\//);
  const rawPr = prMatch?.[1];
  if (!rawPr) return undefined;
  const n = parseInt(rawPr, 10);
  return n > 0 ? n : undefined;
}

const COMMIT_SHA_RE = /^[0-9a-f]{7,40}$/i;

/** Encode a git ref for a single URL path segment (slashes → ~). */
export function encodeBranchPathSegment(branch: string): string {
  return stripRefPrefix(branch).replace(/\//g, '~');
}

/** Decode a branch path segment from the URL back to a git ref. */
export function decodeBranchPathSegment(segment: string): string {
  try {
    return decodeURIComponent(segment).replace(/~/g, '/');
  } catch {
    return segment.replace(/~/g, '/');
  }
}

/** decodeURIComponent that returns the raw segment on malformed percent-encoding. */
function decodeURIComponentSafe(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

export function repositoryDisplayName(repository: string): string {
  return repository.split('/').pop() || repository;
}

/**
 * Human-readable KPI repository label (e.g. 'mattermost/desktop' -> 'Desktop'),
 * keeping `repositoryDisplayName` intact for `/reports/{repo}/...` URL segments.
 */
export function formatRepoDisplayName(repository: string): string {
  const norm = repository.trim().toLowerCase();
  switch (norm) {
    case 'mattermost/desktop':
    case 'desktop':
    case 'mattermost-desktop':
    case 'mattermost/mattermost-desktop':
      return 'Desktop';
    case 'mattermost/mattermost':
    case 'mattermost':
      return 'Web & Server';
    case 'mattermost/mattermost-mobile':
    case 'mattermost-mobile':
    case 'mobile':
      return 'Mobile';
    default:
      return repositoryDisplayName(repository);
  }
}

export function shortSHA(commit: string): string {
  return commit.slice(0, 7);
}

export type ConsolidatedReportLinkInput = {
  repository: string;
  branch: string;
  commit: string;
  name: string;
};

/** Consolidated report path: /reports/{repo}/{branch}/{sha}/{name}. */
export function buildConsolidatedReportPath(input: ConsolidatedReportLinkInput): string {
  const repoName = repositoryDisplayName(input.repository);
  const branchSegment = encodeBranchPathSegment(input.branch);
  const path = `/reports/${encodeURIComponent(repoName)}/${encodeURIComponent(branchSegment)}/${shortSHA(input.commit)}/${encodeURIComponent(input.name)}`;
  return path;
}

export type ParsedReportPath =
  | { mode: 'consolidated'; branch: string; commit: string; name: string }
  | { mode: 'commit'; branch: string; commit: string }
  | { mode: 'branch'; branch: string };

/** Parse /reports/:repo/<splat> where the branch may contain slashes. */
export function parseReportPathSplat(splat: string): ParsedReportPath | null {
  const trimmed = splat.replace(/^\/+|\/+$/g, '');
  if (!trimmed) return null;
  const parts = trimmed.split('/');

  if (parts.length >= 3) {
    const rawName = parts[parts.length - 1];
    const commit = parts[parts.length - 2];
    if (rawName !== undefined && commit !== undefined && COMMIT_SHA_RE.test(commit)) {
      const name = decodeURIComponentSafe(rawName);
      const branch = parts.slice(0, -2).map(decodeBranchPathSegment).join('/');
      return { mode: 'consolidated', branch, commit, name };
    }
  }
  if (parts.length >= 2) {
    const commit = parts[parts.length - 1];
    if (commit !== undefined && COMMIT_SHA_RE.test(commit)) {
      const branch = parts.slice(0, -1).map(decodeBranchPathSegment).join('/');
      return { mode: 'commit', branch, commit };
    }
  }
  return { mode: 'branch', branch: parts.map(decodeBranchPathSegment).join('/') };
}

/** Append gh_run_id when the server path omits it (legacy rows). */
export function ensureRunQueryParams(
  urlPath: string,
  ghRunId?: string | null,
  ghRunAttempt?: string | null,
): string {
  if (!ghRunId || urlPath.includes('gh_run_id=')) return urlPath;
  const params = new URLSearchParams();
  params.set('gh_run_id', ghRunId);
  params.set('gh_run_attempt', ghRunAttempt || '1');
  const sep = urlPath.includes('?') ? '&' : '?';
  return `${urlPath}${sep}${params}`;
}

/** Split an internal URL path+query string (stripping any #hash fragment) for TanStack Router <Link> / navigate. */
export function splitPathAndSearch(urlPath: string): {
  pathname: string;
  search: Record<string, string>;
} {
  const hashIndex = urlPath.indexOf('#');
  const withoutHash = hashIndex === -1 ? urlPath : urlPath.slice(0, hashIndex);
  const qIndex = withoutHash.indexOf('?');
  if (qIndex === -1) {
    return { pathname: withoutHash || '/', search: {} };
  }
  const pathname = withoutHash.slice(0, qIndex) || '/';
  const rawQuery = withoutHash.slice(qIndex + 1);
  const search: Record<string, string> = {};
  const params = new URLSearchParams(rawQuery);
  params.forEach((value, key) => {
    search[key] = value;
  });
  return { pathname, search };
}
