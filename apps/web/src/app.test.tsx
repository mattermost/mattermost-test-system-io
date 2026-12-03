import { screen } from '@testing-library/react';
import { describe, it, expect } from 'vitest';
import { PrimaryNav } from './app';
import { HomePage } from './pages/home_page';
import { HtmlViewEnabledContext } from './contexts/html_view_context';
import { renderWithTestRouter } from './test_utils/router';

describe('HomePage & PrimaryNav', () => {
  it('hides the Grouped/Individual toggle by default', async () => {
    await renderWithTestRouter(<HomePage />, { initialEntry: '/', routePath: '/' });
    expect(screen.queryByText('Grouped')).not.toBeInTheDocument();
    expect(screen.queryByText('Individual')).not.toBeInTheDocument();
  });

  it('shows the Grouped/Individual toggle when ?individual=1 is set', async () => {
    await renderWithTestRouter(<HomePage />, { initialEntry: '/?individual=1', routePath: '/' });
    expect(screen.getByText('Grouped')).toBeInTheDocument();
    expect(screen.getByText('Individual')).toBeInTheDocument();
  });

  it('renders Reports and KPIs links unconditionally regardless of htmlViewEnabled (no PR E2E tab)', async () => {
    const first = await renderWithTestRouter(
      <HtmlViewEnabledContext.Provider value={true}>
        <PrimaryNav />
      </HtmlViewEnabledContext.Provider>,
      { initialEntry: '/reports', routePath: '/reports' },
    );
    const nav = screen.getByRole('navigation', { name: 'Primary' });
    expect(nav.querySelector('a[href="/reports"]')).toHaveTextContent('Reports');
    expect(nav.querySelector('a[href="/kpi"]')).toHaveTextContent('KPIs');
    expect(screen.queryByText('PR E2E')).toBeNull();
    first.unmount();

    await renderWithTestRouter(
      <HtmlViewEnabledContext.Provider value={false}>
        <PrimaryNav />
      </HtmlViewEnabledContext.Provider>,
      { initialEntry: '/reports', routePath: '/reports' },
    );
    const navDisabled = screen.getByRole('navigation', { name: 'Primary' });
    expect(navDisabled.querySelector('a[href="/reports"]')).toHaveTextContent('Reports');
    expect(navDisabled.querySelector('a[href="/kpi"]')).toHaveTextContent('KPIs');
  });
});
