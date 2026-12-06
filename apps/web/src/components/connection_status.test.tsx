import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ConnectionStatus } from '@/components/connection_status';

vi.mock('@/contexts/websocket_context', () => ({
  useWebSocketStatus: () => ({ status: 'connecting', reconnect: vi.fn() }),
}));

describe('ConnectionStatus', () => {
  it('L15: reserves the indicator footprint before the status resolves so the header does not widen', () => {
    render(<ConnectionStatus />);
    const placeholder = screen.getByTestId('connection-status-placeholder');
    expect(placeholder).toHaveAttribute('aria-hidden', 'true');
    expect(placeholder.className).toContain('size-[26px]');
  });
});
