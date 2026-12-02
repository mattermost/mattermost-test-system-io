import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { allowSafeMarkdownHref, parseSafeTriageMarkdown } from '@/lib/safe_markdown';
import { SafeTriageMarkdown } from '@/components/kpi/safe_triage_markdown';
import { renderWithTestRouter } from '@/test_utils/router';

describe('safe_markdown parser & SafeTriageMarkdown renderer', () => {
  it('allows only https, http, /reports*, and /kpi* hrefs and rejects dangerous schemes', () => {
    expect(
      allowSafeMarkdownHref('https://github.com/mattermost/mattermost/actions/runs/1'),
    ).toEqual({
      href: 'https://github.com/mattermost/mattermost/actions/runs/1',
      external: true,
    });
    expect(allowSafeMarkdownHref('http://localhost:8080/reports')).toEqual({
      href: 'http://localhost:8080/reports',
      external: true,
    });
    expect(allowSafeMarkdownHref('/reports/mattermost/pr-1/abcdef1/e2e')).toEqual({
      href: '/reports/mattermost/pr-1/abcdef1/e2e',
      external: false,
    });
    expect(allowSafeMarkdownHref('/kpi/failures/sig-1')).toEqual({
      href: '/kpi/failures/sig-1',
      external: false,
    });

    expect(allowSafeMarkdownHref('javascript:alert(1)')).toBeNull();
    expect(allowSafeMarkdownHref('data:text/html,<script>alert(1)</script>')).toBeNull();
    expect(allowSafeMarkdownHref('vbscript:msgbox(1)')).toBeNull();
    expect(allowSafeMarkdownHref('//evil.example.com/phish')).toBeNull();
    expect(allowSafeMarkdownHref('../relative/path')).toBeNull();
    expect(allowSafeMarkdownHref('java\nscript:alert(1)')).toBeNull();
    expect(allowSafeMarkdownHref('/kpi/../evil')).toBeNull();
    expect(allowSafeMarkdownHref('/reports//evil.com')).toBeNull();
    expect(allowSafeMarkdownHref('/kpi/%2e%2e/evil')).toBeNull();
    expect(allowSafeMarkdownHref('/kpi/failures\\evil')).toBeNull();
    expect(allowSafeMarkdownHref('/kpi?window=30d')).toEqual({
      href: '/kpi?window=30d',
      external: false,
    });
  });

  it('parses constrained GitHub summary markdown blocks cleanly', () => {
    const ast = parseSafeTriageMarkdown(
      [
        '## Triage Overview',
        '',
        '> Automated analysis for PR #40217',
        '',
        '- **Rule R-04** matched `TimeoutError`',
        '- See [GitHub run](https://github.com/mattermost/mattermost/actions/runs/1) and [Report](/reports/mattermost/pr-40217/abc/e2e)',
        '',
        '| Lane | Verdict |',
        '| --- | --- |',
        '| `desktop-pr` | **Unblocked** |',
        '',
        '<details>',
        '<summary>Raw diagnostics</summary>',
        '',
        '- Attempt 1 failed on network idle',
        '</details>',
      ].join('\n'),
    );

    expect(ast.map((b) => b.type)).toEqual(['heading', 'blockquote', 'list', 'table', 'details']);
  });

  it('neutralizes XSS payloads and renders tables inside overflow-x-auto regions', async () => {
    const md = [
      '## Results',
      '',
      '<script>window.__xss = true;</script>',
      '',
      '<img src=x onerror=alert(1)>',
      '',
      '[Bad link](javascript:alert(1)) and [Good link](/kpi/triage)',
      '',
      '| Col A | Col B |',
      '| --- | --- |',
      '| `val` | **ok** |',
    ].join('\n');

    const { container } = await renderWithTestRouter(<SafeTriageMarkdown content={md} />);
    expect(container.querySelector('script')).toBeNull();
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByText('<script>window.__xss = true;</script>')).toBeInTheDocument();
    expect(screen.getByText('<img src=x onerror=alert(1)>')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Bad link' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Good link' })).toHaveAttribute('href', '/kpi/triage');

    const tableRegion = screen.getByRole('region', { name: 'Workflow triage summary table' });
    expect(tableRegion.className).toContain('overflow-x-auto');
  });

  it('returns null when content is empty', () => {
    const { container } = render(<SafeTriageMarkdown content="   " />);
    expect(container.firstChild).toBeNull();
  });
});
