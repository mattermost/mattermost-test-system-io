import * as React from 'react';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { Button } from '@/components/ui/button';
import { computePaginationRange } from '@/lib/kpi_bar';
import { cn } from '@/lib/utils';
import { KPI_PAGE_SIZES, MAX_CURSOR_LEN } from '@/schemas/search_params';

export interface CursorPaginationState {
  /** Zero-based page index, or null when it can't be known (deep link or reload mid-list). */
  pageIndex: number | null;
  hasPrevious: boolean;
  goNext: (nextCursor: string | null) => void;
  goPrevious: () => void;
  reset: () => void;
}

/**
 * Maintain a client-side cursor history stack as the primary backward navigation
 * mechanism (preserving exact page boundaries and `pageIndex`), falling back to
 * the backend's `prevCursor` when a page is opened directly via `?cursor=...`
 * with an empty history stack. Resets automatically when `resetKey` changes or
 * when `currentCursor` returns to `undefined`.
 */
export function useCursorPagination(
  resetKey: string,
  currentCursor: string | undefined,
  onCursorChange: (nextCursor: string | undefined) => void,
  prevCursor?: string | null,
): CursorPaginationState {
  const [history, setHistory] = React.useState<Array<string | undefined>>([]);
  const prevResetKeyRef = React.useRef(resetKey);
  const prevCursorRef = React.useRef(currentCursor);
  const pendingForwardRef = React.useRef<{ from: string | undefined; to: string } | null>(null);
  const pendingBackwardRef = React.useRef<{ expectedCursor: string | undefined } | null>(null);

  React.useEffect(() => {
    if (prevResetKeyRef.current !== resetKey) {
      prevResetKeyRef.current = resetKey;
      pendingForwardRef.current = null;
      pendingBackwardRef.current = null;
      setHistory([]);
    }
  }, [resetKey]);

  React.useEffect(() => {
    const prev = prevCursorRef.current;
    prevCursorRef.current = currentCursor;
    if (prev === currentCursor) {
      return;
    }
    if (!currentCursor) {
      pendingForwardRef.current = null;
      pendingBackwardRef.current = null;
      setHistory([]);
      return;
    }
    const pendingForward = pendingForwardRef.current;
    const pendingBackward = pendingBackwardRef.current;
    pendingForwardRef.current = null;
    pendingBackwardRef.current = null;
    if (pendingForward && pendingForward.to === currentCursor) {
      setHistory((stack) => [...stack, pendingForward.from]);
      return;
    }
    if (pendingBackward && pendingBackward.expectedCursor === currentCursor) {
      return;
    }
    // Synchronize cursor stack on external URL changes (browser Back/Forward).
    setHistory((stack) => {
      const idx = stack.lastIndexOf(currentCursor);
      return idx >= 0 ? stack.slice(0, idx) : [];
    });
  }, [currentCursor]);

  // A page's index is known on page 1: no cursor, or the server says there is no previous
  // page (prev_cursor === null). A reloaded or shared mid-list `?cursor=` URL starts with an
  // empty stack and an unknown index; pages reached from it stay unknown.
  const [rootIndex, setRootIndex] = React.useState<number | null>(null);
  const firstPageKnown = !currentCursor || prevCursor === null;
  const pageIndex: number | null =
    history.length === 0
      ? firstPageKnown
        ? 0
        : null
      : rootIndex === null
        ? null
        : rootIndex + history.length;

  const goNext = React.useCallback(
    (nextCursor: string | null) => {
      const trimmed = nextCursor?.trim();
      if (!trimmed || trimmed.length > MAX_CURSOR_LEN || trimmed === currentCursor) {
        return;
      }
      if (history.length === 0) {
        setRootIndex(pageIndex);
      }
      pendingBackwardRef.current = null;
      pendingForwardRef.current = { from: currentCursor, to: trimmed };
      onCursorChange(trimmed);
    },
    [currentCursor, history.length, onCursorChange, pageIndex],
  );

  const trimmedPrevCursor = prevCursor?.trim() ?? '';
  const canUsePrevCursorFallback =
    history.length === 0 &&
    Boolean(currentCursor) &&
    trimmedPrevCursor.length > 0 &&
    trimmedPrevCursor.length <= MAX_CURSOR_LEN;

  const goPrevious = React.useCallback(() => {
    if (history.length > 0) {
      const target = history[history.length - 1];
      pendingForwardRef.current = null;
      pendingBackwardRef.current = { expectedCursor: target };
      setHistory((prev) => prev.slice(0, -1));
      onCursorChange(target);
      return;
    }
    if (canUsePrevCursorFallback) {
      pendingForwardRef.current = null;
      pendingBackwardRef.current = { expectedCursor: trimmedPrevCursor };
      onCursorChange(trimmedPrevCursor);
    }
  }, [canUsePrevCursorFallback, history, onCursorChange, trimmedPrevCursor]);

  const reset = React.useCallback(() => {
    pendingForwardRef.current = null;
    pendingBackwardRef.current = null;
    setHistory([]);
  }, []);

  return {
    pageIndex,
    hasPrevious: history.length > 0 || canUsePrevCursorFallback,
    goNext,
    goPrevious,
    reset,
  };
}

export interface CursorPaginationBarProps {
  itemCount: number;
  totalCount: number;
  pageIndex: number | null;
  pageSize: number;
  hasPrevious: boolean;
  hasNext: boolean;
  onPrevious: () => void;
  onNext: () => void;
  onPageSizeChange?: (nextSize: number) => void;
  pageSizeOptions?: ReadonlyArray<number>;
  helperText?: string;
  className?: string;
}

export function CursorPaginationBar({
  itemCount,
  totalCount,
  pageIndex,
  pageSize,
  hasPrevious,
  hasNext,
  onPrevious,
  onNext,
  onPageSizeChange,
  pageSizeOptions = KPI_PAGE_SIZES,
  helperText,
  className,
}: CursorPaginationBarProps) {
  const selectId = React.useId();
  const selectRef = React.useRef<HTMLSelectElement | null>(null);
  const pendingAnchorRef = React.useRef<{
    viewportTop: number;
    prevItemCount: number;
    ts: number;
  } | null>(null);

  // Keep the bottom "Per page" select anchored in the viewport when expanding page size
  // inserts new rows above it (after keepPreviousData resolves).
  React.useLayoutEffect(() => {
    const pending = pendingAnchorRef.current;
    if (!pending) return;
    if (Date.now() - pending.ts > 5000) {
      pendingAnchorRef.current = null;
      return;
    }
    if (itemCount === pending.prevItemCount) return;
    pendingAnchorRef.current = null;
    if (!selectRef.current) return;
    const delta = selectRef.current.getBoundingClientRect().top - pending.viewportTop;
    if (Math.abs(delta) > 1) {
      window.scrollBy(0, delta);
    }
  }, [itemCount, pageSize]);

  const range = computePaginationRange(pageIndex, pageSize, itemCount, totalCount, !hasNext);
  const canPrevious = hasPrevious;
  const canNext =
    hasNext && itemCount > 0 && totalCount > 0 && (range.end === null || range.end < totalCount);

  return (
    <div
      className={cn(
        'flex flex-wrap items-center justify-between gap-3 border-t border-[var(--kpi-divider)] pt-3 text-xs text-[var(--kpi-text-muted)]',
        className,
      )}
    >
      <div className="kpi-tabular">
        <span>{range.label}</span>
        {helperText ? <span> · {helperText}</span> : null}
      </div>

      <nav aria-label="Pagination" className="flex flex-wrap items-center gap-2">
        {onPageSizeChange && (
          <div className="flex items-center gap-1.5">
            <label htmlFor={selectId} className="text-xs text-[var(--kpi-text-muted)]">
              Per page
            </label>
            <select
              ref={selectRef}
              id={selectId}
              aria-label="Per page"
              value={String(pageSize)}
              onChange={(e) => {
                const parsed = Number.parseInt(e.target.value, 10);
                if (Number.isFinite(parsed) && parsed > 0) {
                  if (parsed !== pageSize && window.scrollY >= 100 && selectRef.current) {
                    pendingAnchorRef.current = {
                      viewportTop: selectRef.current.getBoundingClientRect().top,
                      prevItemCount: itemCount,
                      ts: Date.now(),
                    };
                  }
                  onPageSizeChange(parsed);
                }
              }}
              className="min-h-8 cursor-pointer rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-2 py-1 text-xs text-[var(--kpi-text-primary)]"
            >
              {pageSizeOptions.map((opt) => (
                <option key={opt} value={String(opt)}>
                  {opt}
                </option>
              ))}
            </select>
          </div>
        )}

        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            if (canPrevious) {
              onPrevious();
            }
          }}
          disabled={!canPrevious}
          aria-label="Previous page"
        >
          <ChevronLeft className="h-3.5 w-3.5" aria-hidden="true" />
          <span>Previous</span>
        </Button>

        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            if (canNext) {
              onNext();
            }
          }}
          disabled={!canNext}
          aria-label="Next page"
        >
          <span>Next</span>
          <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
      </nav>
    </div>
  );
}
