import { QueryClientProvider } from '@tanstack/react-query';
import { act, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createTestQueryClient } from '@/test_utils/router';
import { useOrchestrationRun } from '../api';
import type { CompositeIdentity, RunSnapshot } from '@/types/orchestration';

const identity: CompositeIdentity = {
  repository: 'mattermost/mattermost',
  commit_sha: 'abcdef0123456789abcdef0123456789abcdef01',
  gh_run_id: '12345',
  name: 'playwright-e2e',
  gh_run_attempt: '1',
};

function makeSnapshot(status: RunSnapshot['status']): RunSnapshot {
  return {
    ...identity,
    status,
    total_units: 1,
    started_at: '2026-04-25T10:00:00Z',
    last_activity_at: '2026-04-25T10:00:00Z',
    idle_timeout_ms: 600000,
    counts: {
      pending: status === 'in_progress' ? 1 : 0,
      leased: 0,
      completed_pass: status === 'completed' ? 1 : 0,
      completed_fail: 0,
      completed_skipped: 0,
      abandoned: 0,
    },
  };
}

function Probe({ onData }: { onData: (data: RunSnapshot | null | undefined) => void }) {
  const { data } = useOrchestrationRun(identity);
  onData(data);
  return null;
}

describe('useOrchestrationRun', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('bounds polling on initial 404s to 12 attempts and stops once completed', async () => {
    vi.useFakeTimers();
    let callCount = 0;
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      callCount++;
      if (callCount <= 2) {
        return new Response(null, { status: 404 });
      }
      const status = callCount === 3 ? 'in_progress' : 'completed';
      return new Response(JSON.stringify(makeSnapshot(status)), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    const seen: Array<RunSnapshot | null | undefined> = [];
    const client = createTestQueryClient();
    render(
      <QueryClientProvider client={client}>
        <Probe onData={(d) => seen.push(d)} />
      </QueryClientProvider>,
    );

    // Initial 404, then retry 404, then in_progress, then completed (stops).
    for (let i = 0; i < 6; i++) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });
    }

    expect(callCount).toBe(4);
    expect(seen.at(-1)?.status).toBe('completed');
  });

  it('stops polling after 12 consecutive 404 responses', async () => {
    vi.useFakeTimers();
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockImplementation(async () => new Response(null, { status: 404 }));

    const client = createTestQueryClient();
    render(
      <QueryClientProvider client={client}>
        <Probe onData={() => {}} />
      </QueryClientProvider>,
    );

    for (let i = 0; i < 16; i++) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });
    }

    expect(fetchSpy).toHaveBeenCalledTimes(12);
  });
});
