import * as React from 'react';
import { Search } from 'lucide-react';
import { Button } from '@/components/ui/button';

const CommandMenuDialog = React.lazy(() => import('./command_menu_dialog'));

export function CommandMenu() {
  const [open, setOpen] = React.useState(false);
  const [hasOpened, setHasOpened] = React.useState(false);

  const openMenu = React.useCallback(() => {
    setHasOpened(true);
    setOpen(true);
  }, []);

  const preloadDialog = React.useCallback(() => {
    void import('./command_menu_dialog');
  }, []);

  React.useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        setHasOpened(true);
        setOpen((prev) => !prev);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  return (
    <>
      <Button
        type="button"
        variant="outline"
        size="sm"
        onClick={openMenu}
        onMouseEnter={preloadDialog}
        onFocus={preloadDialog}
        aria-label="Search KPIs and pages"
        className="gap-2 border-[var(--kpi-border)] text-[var(--kpi-text-secondary)]"
      >
        <Search className="h-3.5 w-3.5" aria-hidden="true" />
        <span className="hidden sm:inline">Search</span>
        <kbd className="hidden rounded border border-[var(--kpi-border)] bg-[var(--kpi-bg-subtle)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--kpi-text-muted)] md:inline">
          ⌘K
        </kbd>
      </Button>
      {hasOpened && (
        <React.Suspense
          fallback={
            <span aria-busy="true" className="visually-hidden">
              Loading search…
            </span>
          }
        >
          <CommandMenuDialog open={open} onOpenChange={setOpen} />
        </React.Suspense>
      )}
    </>
  );
}
