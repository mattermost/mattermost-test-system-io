import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Footer } from '@/components/footer';

vi.mock('@/services/api', () => ({
  useServerInfo: () => ({
    isPending: false,
    data: {
      server_version: 'dev',
      environment: 'development',
      repo_url: 'https://github.com/mattermost/mattermost-test-system-io',
      commit_sha: 'unknown',
      build_time: 'unknown',
    },
  }),
}));

describe('Footer', () => {
  it('L10: omits build fields reported as "unknown" instead of printing placeholders', () => {
    const { container } = render(<Footer />);
    expect(screen.getByText('vdev')).toBeInTheDocument();
    expect(screen.getByText('development')).toBeInTheDocument();
    expect(container.textContent).not.toMatch(/unknown/i);
  });
});
