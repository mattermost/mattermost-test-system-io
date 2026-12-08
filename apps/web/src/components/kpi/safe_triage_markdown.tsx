import * as React from 'react';
import { Link } from '@tanstack/react-router';
import { splitPathAndSearch } from '@/lib/report_urls';
import {
  parseSafeTriageMarkdown,
  type MarkdownBlockNode,
  type MarkdownInlineNode,
} from '@/lib/safe_markdown';
import { cn } from '@/lib/utils';

function renderInlineNodes(
  nodes: ReadonlyArray<MarkdownInlineNode>,
  keyPrefix: string,
): React.ReactNode {
  return nodes.map((node, idx) => {
    const key = `${keyPrefix}-${idx}`;
    switch (node.type) {
      case 'text':
        return <React.Fragment key={key}>{node.text}</React.Fragment>;
      case 'code':
        return (
          <code
            key={key}
            className="rounded bg-[var(--kpi-bg-subtle)] px-1.5 py-0.5 font-mono text-[0.85em] text-[var(--kpi-text-primary)]"
          >
            {node.text}
          </code>
        );
      case 'strong':
        return (
          <strong key={key} className="font-semibold text-[var(--kpi-text-primary)]">
            {renderInlineNodes(node.children, `${key}-s`)}
          </strong>
        );
      case 'link': {
        if (node.external) {
          return (
            <a
              key={key}
              href={node.href}
              target="_blank"
              rel="noopener noreferrer"
              className="font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
            >
              {node.label}
            </a>
          );
        }
        const target = splitPathAndSearch(node.href);
        const hashIdx = node.href.indexOf('#');
        const hash = hashIdx !== -1 ? node.href.slice(hashIdx + 1) : '';
        return (
          <Link
            key={key}
            to={target.pathname}
            search={target.search}
            hash={hash || undefined}
            className="font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
          >
            {node.label}
          </Link>
        );
      }
    }
  });
}

function renderBlockNodes(
  blocks: ReadonlyArray<MarkdownBlockNode>,
  keyPrefix: string,
): React.ReactNode {
  return blocks.map((block, idx) => {
    const key = `${keyPrefix}-${idx}`;
    switch (block.type) {
      case 'heading': {
        const HeadingTag = block.level === 4 ? 'h4' : 'h5';
        return (
          <HeadingTag
            key={key}
            className={cn(
              'font-semibold text-[var(--kpi-text-primary)]',
              block.level === 4 ? 'pt-2 text-base' : 'pt-1 text-sm',
            )}
          >
            {renderInlineNodes(block.children, `${key}-h`)}
          </HeadingTag>
        );
      }
      case 'paragraph':
        return (
          <p key={key} className="text-sm leading-relaxed text-[var(--kpi-text-secondary)]">
            {renderInlineNodes(block.children, `${key}-p`)}
          </p>
        );
      case 'blockquote':
        return (
          <blockquote
            key={key}
            className="border-l-2 border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] px-3 py-2 text-sm text-[var(--kpi-text-secondary)]"
          >
            {block.lines.map((lineNodes, lineIdx) => (
              <React.Fragment key={`${key}-q-${lineIdx}`}>
                {lineIdx > 0 && <br />}
                {renderInlineNodes(lineNodes, `${key}-q-${lineIdx}`)}
              </React.Fragment>
            ))}
          </blockquote>
        );
      case 'list':
        return (
          <ul
            key={key}
            className="list-disc space-y-1 pl-5 text-sm text-[var(--kpi-text-secondary)]"
          >
            {block.items.map((itemNodes, itemIdx) => (
              <li key={`${key}-li-${itemIdx}`}>
                {renderInlineNodes(itemNodes, `${key}-li-${itemIdx}`)}
              </li>
            ))}
          </ul>
        );
      case 'table':
        return (
          <div key={key} className="space-y-1.5">
            <div
              tabIndex={0}
              role="region"
              aria-label="Workflow triage summary table"
              className="overflow-x-auto rounded-lg border border-[var(--kpi-divider)]"
            >
              <table className="kpi-tabular w-full border-collapse text-left text-xs">
                <thead>
                  <tr className="border-b border-[var(--kpi-divider)] bg-[var(--kpi-bg-subtle)] text-[var(--kpi-text-muted)]">
                    {block.headers.map((headerNodes, colIdx) => (
                      <th
                        key={`${key}-th-${colIdx}`}
                        scope="col"
                        className="px-3 py-2 font-semibold"
                      >
                        {renderInlineNodes(headerNodes, `${key}-th-${colIdx}`)}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {block.rows.map((rowCells, rowIdx) => (
                    <tr
                      key={`${key}-tr-${rowIdx}`}
                      className="border-b border-[var(--kpi-divider)] last:border-0"
                    >
                      {rowCells.map((cellNodes, colIdx) => (
                        <td
                          key={`${key}-td-${rowIdx}-${colIdx}`}
                          className="px-3 py-2 text-[var(--kpi-text-secondary)]"
                        >
                          {renderInlineNodes(cellNodes, `${key}-td-${rowIdx}-${colIdx}`)}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {block.truncated && (
              <p className="text-xs text-[var(--kpi-text-muted)]">
                Table truncated to display limit.
              </p>
            )}
          </div>
        );
      case 'details':
        return (
          <details
            key={key}
            className="rounded-lg border border-[var(--kpi-divider)] bg-[var(--kpi-bg-inset)] px-3 py-2 text-sm"
          >
            <summary className="cursor-pointer font-medium text-[var(--kpi-text-primary)] select-none">
              {renderInlineNodes(block.summary, `${key}-sum`)}
            </summary>
            <div className="mt-2 space-y-2">{renderBlockNodes(block.children, `${key}-d`)}</div>
          </details>
        );
    }
  });
}

export interface SafeTriageMarkdownProps {
  content: string;
  className?: string;
}

export function SafeTriageMarkdown({ content, className }: SafeTriageMarkdownProps) {
  const blocks = React.useMemo(() => parseSafeTriageMarkdown(content), [content]);
  if (blocks.length === 0) return null;
  return <div className={cn('space-y-3', className)}>{renderBlockNodes(blocks, 'md')}</div>;
}
