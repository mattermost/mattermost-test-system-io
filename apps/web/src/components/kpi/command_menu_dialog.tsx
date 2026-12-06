import { useEffect, useState } from 'react';
import { useNavigate, useRouterState } from '@tanstack/react-router';
import {
  Activity,
  AlertOctagon,
  Bot,
  FileBarChart,
  FolderGit2,
  GitBranch,
  Loader2,
  TestTube2,
} from 'lucide-react';
import {
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
} from '@/components/ui/command';
import { useKpiSearch } from '@/services/kpi';
import { splitPathAndSearch } from '@/lib/report_urls';
import {
  type KpiBaseSearch,
  kpiBaseSearchSchema,
  parseSearchWithNotices,
  pickPersistentKpiFilters,
  searchStrToRecord,
} from '@/schemas/search_params';

export interface CommandMenuDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

const QUICK_PAGES = [
  { title: 'Reports', description: 'Browse recent test runs and shards', href: '/reports' },
  { title: 'KPI Overview', description: '5 graded CI & quality metrics', href: '/kpi' },
  { title: 'Flaky tests', description: 'Flaky test rate and impact ranking', href: '/kpi/flaky' },
  { title: 'Failure patterns', description: 'Recurring failure signatures', href: '/kpi/failures' },
  { title: 'AI triage', description: 'Automated PR triage verdicts', href: '/kpi/triage' },
  {
    title: 'PR false-red',
    description: 'PR false-red attribution & causes',
    href: '/kpi/false-red',
  },
];

export default function CommandMenuDialog({ open, onOpenChange }: CommandMenuDialogProps) {
  const navigate = useNavigate();
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(query.trim());
    }, 150);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    if (!open) {
      setQuery('');
      setDebouncedQuery('');
    }
  }, [open]);

  const { data, isFetching, isError } = useKpiSearch(debouncedQuery, 5, {
    enabled: open && debouncedQuery.length >= 1,
  });

  const location = useRouterState({
    select: (s) => ({ pathname: s.location.pathname, searchStr: s.location.searchStr }),
  });

  const navigateToHref = (href: string, keepScope = false) => {
    const { pathname, search } = splitPathAndSearch(href);
    onOpenChange(false);
    // Opening a KPI result from a KPI page keeps the window the user is looking at; the
    // result's own params win. Search is global, so a repo, lane, test or pattern may sit
    // outside the current repo/lane scope: only section pages keep the whole scope.
    let carried: KpiBaseSearch = {};
    if (location.pathname.startsWith('/kpi') && pathname.startsWith('/kpi')) {
      const current = pickPersistentKpiFilters(
        parseSearchWithNotices(searchStrToRecord(location.searchStr), kpiBaseSearchSchema).search,
      );
      carried = keepScope ? current : { window: current.window };
    }
    void navigate({ to: pathname, search: { ...carried, ...search } });
  };

  const hasResults =
    !!data &&
    (data.pages.length > 0 ||
      data.repos.length > 0 ||
      data.lanes.length > 0 ||
      data.tests.length > 0 ||
      data.failure_signatures.length > 0);

  return (
    <CommandDialog open={open} onOpenChange={onOpenChange} title="Search KPIs and pages">
      <CommandInput
        value={query}
        onValueChange={setQuery}
        placeholder="Search KPIs, repos, lanes, tests, failure patterns..."
        aria-label="Search KPIs, repositories, lanes, tests, and failure patterns"
      />
      <CommandList>
        {debouncedQuery.length === 0 && (
          <CommandGroup heading="Quick navigation">
            {QUICK_PAGES.map((item) => (
              <CommandItem
                key={item.href}
                value={`${item.title} ${item.description}`}
                onSelect={() => navigateToHref(item.href, true)}
              >
                <FileBarChart className="h-4 w-4 text-[var(--kpi-text-muted)]" aria-hidden="true" />
                <div className="flex flex-col">
                  <span className="font-medium">{item.title}</span>
                  <span className="text-xs text-[var(--kpi-text-muted)]">{item.description}</span>
                </div>
              </CommandItem>
            ))}
          </CommandGroup>
        )}

        {debouncedQuery.length > 0 && isFetching && (
          <div className="flex items-center justify-center gap-2 py-6 text-sm text-[var(--kpi-text-muted)]">
            <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
            <span>Searching…</span>
          </div>
        )}

        {debouncedQuery.length > 0 && isError && (
          <div className="py-6 text-center text-sm text-[var(--kpi-of-fg)]">
            Search is temporarily unavailable. Try again shortly.
          </div>
        )}

        {debouncedQuery.length > 0 && !isFetching && !isError && !hasResults && (
          <CommandEmpty>No matching pages, repos, lanes, tests, or patterns.</CommandEmpty>
        )}

        {data && data.pages.length > 0 && (
          <CommandGroup heading="Pages">
            {data.pages.map((p) => (
              <CommandItem
                key={`page-${p.href}`}
                value={`page-${p.title}-${p.href}`}
                onSelect={() => navigateToHref(p.href, true)}
              >
                <Activity className="h-4 w-4 text-[var(--kpi-text-muted)]" aria-hidden="true" />
                <div className="flex flex-col">
                  <span className="font-medium">{p.title}</span>
                  <span className="text-xs text-[var(--kpi-text-muted)]">{p.description}</span>
                </div>
              </CommandItem>
            ))}
          </CommandGroup>
        )}

        {data && data.repos.length > 0 && (
          <>
            <CommandSeparator />
            <CommandGroup heading="Repositories">
              {data.repos.map((r) => (
                <CommandItem
                  key={`repo-${r.repository}`}
                  value={`repo-${r.repository}`}
                  onSelect={() => navigateToHref(r.href)}
                >
                  <FolderGit2 className="h-4 w-4 text-[var(--kpi-text-muted)]" aria-hidden="true" />
                  <span>{r.display_name}</span>
                  <span className="ml-auto text-xs text-[var(--kpi-text-muted)]">
                    {r.repository}
                  </span>
                </CommandItem>
              ))}
            </CommandGroup>
          </>
        )}

        {data && data.lanes.length > 0 && (
          <>
            <CommandSeparator />
            <CommandGroup heading="Lanes">
              {data.lanes.map((l) => (
                <CommandItem
                  key={`lane-${l.repository}-${l.lane}`}
                  value={`lane-${l.repository}-${l.lane}`}
                  onSelect={() => navigateToHref(l.href)}
                >
                  <GitBranch className="h-4 w-4 text-[var(--kpi-text-muted)]" aria-hidden="true" />
                  <span>{l.lane}</span>
                  <span className="ml-auto text-xs text-[var(--kpi-text-muted)]">
                    {l.display_name}
                  </span>
                </CommandItem>
              ))}
            </CommandGroup>
          </>
        )}

        {data && data.tests.length > 0 && (
          <>
            <CommandSeparator />
            <CommandGroup heading="Tests">
              {data.tests.map((t) => (
                <CommandItem
                  key={`test-${t.test_id}`}
                  value={`test-${t.test_id}-${t.full_title}`}
                  onSelect={() => navigateToHref(t.href)}
                >
                  <TestTube2 className="h-4 w-4 text-[var(--kpi-text-muted)]" aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium">{t.full_title}</div>
                    <div className="truncate text-xs text-[var(--kpi-text-muted)]">
                      {t.repository} · {t.file}
                    </div>
                  </div>
                </CommandItem>
              ))}
            </CommandGroup>
          </>
        )}

        {data && data.failure_signatures.length > 0 && (
          <>
            <CommandSeparator />
            <CommandGroup heading="Failure patterns">
              {data.failure_signatures.map((sig) => (
                <CommandItem
                  key={`sig-${sig.signature_id}`}
                  value={`sig-${sig.signature_id}-${sig.short_summary}`}
                  onSelect={() => navigateToHref(sig.href)}
                >
                  <AlertOctagon
                    className="h-4 w-4 text-[var(--kpi-text-muted)]"
                    aria-hidden="true"
                  />
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium">{sig.short_summary}</div>
                    <div className="text-xs text-[var(--kpi-text-muted)]">{sig.category}</div>
                  </div>
                </CommandItem>
              ))}
            </CommandGroup>
          </>
        )}

        {data && data.notices.length > 0 && (
          <div className="flex items-center gap-1.5 px-3 py-2 text-xs text-[var(--kpi-text-muted)]">
            <Bot className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            <span>{data.notices.join(' · ')}</span>
          </div>
        )}
      </CommandList>
    </CommandDialog>
  );
}
