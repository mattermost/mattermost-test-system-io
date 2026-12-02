export type MarkdownInlineNode =
  | { type: 'text'; text: string }
  | { type: 'code'; text: string }
  | { type: 'strong'; children: MarkdownInlineNode[] }
  | { type: 'link'; label: string; href: string; external: boolean };

export type MarkdownBlockNode =
  | { type: 'heading'; level: 4 | 5; children: MarkdownInlineNode[] }
  | { type: 'blockquote'; lines: MarkdownInlineNode[][] }
  | { type: 'list'; items: MarkdownInlineNode[][] }
  | {
      type: 'table';
      headers: MarkdownInlineNode[][];
      rows: MarkdownInlineNode[][][];
      truncated: boolean;
    }
  | { type: 'details'; summary: MarkdownInlineNode[]; children: MarkdownBlockNode[] }
  | { type: 'paragraph'; children: MarkdownInlineNode[] };

export interface SafeMarkdownHref {
  href: string;
  external: boolean;
}

const MAX_TABLE_COLS = 64;
const MAX_TABLE_CELLS = 4000;

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) {
      return true;
    }
  }
  return false;
}

function isSafeInternalPath(trimmed: string): boolean {
  if (trimmed.includes('\\')) {
    return false;
  }
  const queryIdx = trimmed.indexOf('?');
  const hashIdx = trimmed.indexOf('#');
  const cutIdx =
    queryIdx !== -1 && hashIdx !== -1 ? Math.min(queryIdx, hashIdx) : Math.max(queryIdx, hashIdx);
  const rawPath = cutIdx === -1 ? trimmed : trimmed.slice(0, cutIdx);
  if (rawPath.includes('//')) {
    return false;
  }
  for (const seg of rawPath.split('/')) {
    if (seg === '.' || seg === '..') {
      return false;
    }
    try {
      const decoded = decodeURIComponent(seg);
      if (decoded === '.' || decoded === '..' || decoded.includes('/') || decoded.includes('\\')) {
        return false;
      }
    } catch {
      return false;
    }
  }
  try {
    const resolved = new URL(trimmed, 'https://tsio.invalid');
    if (resolved.origin !== 'https://tsio.invalid') {
      return false;
    }
    return (
      resolved.pathname === '/kpi' ||
      resolved.pathname.startsWith('/kpi/') ||
      resolved.pathname === '/reports' ||
      resolved.pathname.startsWith('/reports/')
    );
  } catch {
    return false;
  }
}

export function allowSafeMarkdownHref(raw: string): SafeMarkdownHref | null {
  const trimmed = raw.trim();
  if (!trimmed || hasControlChar(trimmed)) {
    return null;
  }
  if (trimmed.startsWith('//')) {
    return null;
  }
  if (
    (trimmed === '/kpi' ||
      trimmed.startsWith('/kpi/') ||
      trimmed.startsWith('/kpi?') ||
      trimmed === '/reports' ||
      trimmed.startsWith('/reports/') ||
      trimmed.startsWith('/reports?')) &&
    isSafeInternalPath(trimmed)
  ) {
    return { href: trimmed, external: false };
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return { href: parsed.toString(), external: true };
    }
  } catch {
    return null;
  }
  return null;
}

export function parseSafeInlineMarkdown(input: string): MarkdownInlineNode[] {
  const nodes: MarkdownInlineNode[] = [];
  let textBuf = '';
  let i = 0;

  const flushText = () => {
    if (textBuf.length > 0) {
      nodes.push({ type: 'text', text: textBuf });
      textBuf = '';
    }
  };

  while (i < input.length) {
    const ch = input[i];
    if (ch === '`') {
      const end = input.indexOf('`', i + 1);
      if (end !== -1) {
        flushText();
        nodes.push({ type: 'code', text: input.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    } else if (ch === '*' && input[i + 1] === '*') {
      const end = input.indexOf('**', i + 2);
      if (end !== -1) {
        flushText();
        nodes.push({
          type: 'strong',
          children: parseSafeInlineMarkdown(input.slice(i + 2, end)),
        });
        i = end + 2;
        continue;
      }
    } else if (ch === '[') {
      const closeBracket = input.indexOf(']', i + 1);
      if (closeBracket !== -1 && input[closeBracket + 1] === '(') {
        const closeParen = input.indexOf(')', closeBracket + 2);
        if (closeParen !== -1) {
          const label = input.slice(i + 1, closeBracket);
          const rawHref = input.slice(closeBracket + 2, closeParen);
          const allowed = allowSafeMarkdownHref(rawHref);
          if (allowed) {
            flushText();
            nodes.push({
              type: 'link',
              label,
              href: allowed.href,
              external: allowed.external,
            });
            i = closeParen + 1;
            continue;
          }
        }
      }
    }

    textBuf += ch ?? '';
    i += 1;
  }

  flushText();
  return nodes;
}

function splitPipeCells(line: string): string[] {
  let t = line.trim();
  if (t.startsWith('|')) t = t.slice(1);
  if (t.endsWith('|')) t = t.slice(0, -1);
  return t.split('|').map((cell) => cell.trim());
}

function isPipeTableHeader(lines: ReadonlyArray<string>, idx: number): boolean {
  if (idx + 1 >= lines.length) return false;
  const row = lines[idx]?.trim() ?? '';
  const sep = lines[idx + 1]?.trim() ?? '';
  if (!row.startsWith('|') || !sep.startsWith('|')) return false;
  const cells = splitPipeCells(sep);
  if (cells.length === 0) return false;
  return cells.every((cell) => {
    const trimmed = cell.trim();
    if (!trimmed) return false;
    for (let j = 0; j < trimmed.length; j += 1) {
      const c = trimmed[j];
      if (c !== '-' && c !== ':') return false;
    }
    return true;
  });
}

function parseHeading(trimmed: string): { level: 4 | 5; text: string } | null {
  if (trimmed.startsWith('#### ')) return { level: 5, text: trimmed.slice(5).trim() };
  if (trimmed.startsWith('### ')) return { level: 5, text: trimmed.slice(4).trim() };
  if (trimmed.startsWith('## ')) return { level: 4, text: trimmed.slice(3).trim() };
  if (trimmed.startsWith('# ')) return { level: 4, text: trimmed.slice(2).trim() };
  return null;
}

function isDetailsLine(trimmed: string): boolean {
  const lower = trimmed.toLowerCase();
  return (
    lower.startsWith('<details>') || lower.startsWith('<summary>') || lower.startsWith('</details>')
  );
}

function parseBlocks(
  lines: ReadonlyArray<string>,
  startIndex: number,
  stopOnClosingDetails: boolean,
): { blocks: MarkdownBlockNode[]; nextIndex: number } {
  const blocks: MarkdownBlockNode[] = [];
  let i = startIndex;

  while (i < lines.length) {
    const trimmed = lines[i]?.trim() ?? '';
    if (!trimmed) {
      i += 1;
      continue;
    }

    const lower = trimmed.toLowerCase();
    if (lower.startsWith('</details>')) {
      if (stopOnClosingDetails) {
        return { blocks, nextIndex: i + 1 };
      }
      i += 1;
      continue;
    }

    if (lower.startsWith('<details>')) {
      const rest = trimmed.slice('<details>'.length).trim();
      let summaryNodes: MarkdownInlineNode[] = [{ type: 'text', text: 'Details' }];
      let childStart = i + 1;

      if (rest) {
        const restLower = rest.toLowerCase();
        if (restLower.startsWith('<summary>') && restLower.endsWith('</summary>')) {
          const inner = rest.slice('<summary>'.length, rest.length - '</summary>'.length).trim();
          summaryNodes = parseSafeInlineMarkdown(inner || 'Details');
        }
      } else {
        while (childStart < lines.length && !(lines[childStart]?.trim() ?? '')) {
          childStart += 1;
        }
        const maybeSummary = lines[childStart]?.trim() ?? '';
        const maybeSummaryLower = maybeSummary.toLowerCase();
        if (maybeSummaryLower.startsWith('<summary>') && maybeSummaryLower.endsWith('</summary>')) {
          const inner = maybeSummary
            .slice('<summary>'.length, maybeSummary.length - '</summary>'.length)
            .trim();
          summaryNodes = parseSafeInlineMarkdown(inner || 'Details');
          childStart += 1;
        }
      }

      const nested = parseBlocks(lines, childStart, true);
      blocks.push({
        type: 'details',
        summary: summaryNodes,
        children: nested.blocks,
      });
      i = nested.nextIndex;
      continue;
    }

    if (lower.startsWith('<summary>') && lower.endsWith('</summary>')) {
      const inner = trimmed.slice('<summary>'.length, trimmed.length - '</summary>'.length).trim();
      blocks.push({
        type: 'paragraph',
        children: parseSafeInlineMarkdown(inner),
      });
      i += 1;
      continue;
    }

    const heading = parseHeading(trimmed);
    if (heading) {
      blocks.push({
        type: 'heading',
        level: heading.level,
        children: parseSafeInlineMarkdown(heading.text),
      });
      i += 1;
      continue;
    }

    if (trimmed.startsWith('>')) {
      const quoteLines: MarkdownInlineNode[][] = [];
      while (i < lines.length) {
        const t = lines[i]?.trim() ?? '';
        if (!t.startsWith('>')) break;
        quoteLines.push(parseSafeInlineMarkdown(t.slice(1).trim()));
        i += 1;
      }
      blocks.push({ type: 'blockquote', lines: quoteLines });
      continue;
    }

    if (isPipeTableHeader(lines, i)) {
      const rawHeaders = splitPipeCells(lines[i] ?? '');
      let truncated = false;
      const cappedHeaders =
        rawHeaders.length > MAX_TABLE_COLS ? rawHeaders.slice(0, MAX_TABLE_COLS) : rawHeaders;
      if (rawHeaders.length > MAX_TABLE_COLS) {
        truncated = true;
      }
      const headers = cappedHeaders.map(parseSafeInlineMarkdown);
      const rows: MarkdownInlineNode[][][] = [];
      let emittedCells = headers.length;
      i += 2;
      while (i < lines.length) {
        const t = lines[i]?.trim() ?? '';
        if (!t.startsWith('|')) break;
        if (emittedCells + headers.length > MAX_TABLE_CELLS) {
          truncated = true;
          while (i < lines.length && (lines[i]?.trim() ?? '').startsWith('|')) {
            i += 1;
          }
          break;
        }
        const rawCells = splitPipeCells(t);
        const rowCells: MarkdownInlineNode[][] = [];
        for (let colIdx = 0; colIdx < headers.length; colIdx += 1) {
          rowCells.push(parseSafeInlineMarkdown(rawCells[colIdx] ?? ''));
        }
        rows.push(rowCells);
        emittedCells += headers.length;
        i += 1;
      }
      blocks.push({ type: 'table', headers, rows, truncated });
      continue;
    }

    if (trimmed.startsWith('- ') || trimmed.startsWith('* ')) {
      const items: MarkdownInlineNode[][] = [];
      while (i < lines.length) {
        const t = lines[i]?.trim() ?? '';
        if (!t.startsWith('- ') && !t.startsWith('* ')) break;
        items.push(parseSafeInlineMarkdown(t.slice(2).trim()));
        i += 1;
      }
      blocks.push({ type: 'list', items });
      continue;
    }

    const paragraphParts: string[] = [];
    const paraStart = i;
    while (i < lines.length) {
      const t = lines[i]?.trim() ?? '';
      if (!t) break;
      if (
        i > paraStart &&
        (t.startsWith('#') ||
          t.startsWith('>') ||
          t.startsWith('- ') ||
          t.startsWith('* ') ||
          isDetailsLine(t) ||
          isPipeTableHeader(lines, i))
      ) {
        break;
      }
      paragraphParts.push(t);
      i += 1;
    }
    if (paragraphParts.length > 0) {
      blocks.push({
        type: 'paragraph',
        children: parseSafeInlineMarkdown(paragraphParts.join(' ')),
      });
    }
  }

  return { blocks, nextIndex: i };
}

export function parseSafeTriageMarkdown(raw: string): MarkdownBlockNode[] {
  const normalized = raw.replace(/\r\n/g, '\n').trim();
  if (!normalized) return [];
  return parseBlocks(normalized.split('\n'), 0, false).blocks;
}
