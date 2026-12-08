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
interface CursorTrailState {
  cursors: Array<string | undefined>;
  activeIndex: number;
  rootIndex: number | null;
}

export function useCursorPagination(
  resetKey: string,
  currentCursor: string | undefined,
  onCursorChange: (nextCursor: string | undefined) => void,
  prevCursor?: string | null,
): CursorPaginationState {
  const [trail, setTrail] = React.useState<CursorTrailState>(() => ({
    cursors: [currentCursor],
    activeIndex: 0,
    rootIndex: null,
  }));
  const prevResetKeyRef = React.useRef(resetKey);
  const prevCursorRef = React.useRef(currentCursor);
  const pendingForwardRef = React.useRef<{
    from: string | undefined;
    to: string;
    fromPageIndex: number | null;
  } | null>(null);
  const pendingBackwardRef = React.useRef<{ expectedCursor: string | undefined } | null>(null);

  React.useEffect(() => {
    const resetChanged = prevResetKeyRef.current !== resetKey;
    prevResetKeyRef.current = resetKey;
    const prev = prevCursorRef.current;
    prevCursorRef.current = currentCursor;

    if (resetChanged) {
      pendingForwardRef.current = null;
      pendingBackwardRef.current = null;
      setTrail({
        cursors: [currentCursor],
        activeIndex: 0,
        rootIndex: null,
      });
      return;
    }

    if (prev === currentCursor) {
      return;
    }

    const pendingForward = pendingForwardRef.current;
    const pendingBackward = pendingBackwardRef.current;
    pendingForwardRef.current = null;
    pendingBackwardRef.current = null;

    if (pendingForward && pendingForward.to === currentCursor) {
      setTrail((state) => {
        const base = state.cursors.slice(0, state.activeIndex + 1);
        return {
          cursors: [...base, currentCursor],
          activeIndex: base.length,
          rootIndex: state.activeIndex === 0 ? pendingForward.fromPageIndex : state.rootIndex,
        };
      });
      return;
    }

    if (pendingBackward && pendingBackward.expectedCursor === currentCursor) {
      setTrail((state) => {
        if (state.activeIndex > 0 && state.cursors[state.activeIndex - 1] === currentCursor) {
          return {
            ...state,
            activeIndex: state.activeIndex - 1,
          };
        }
        return {
          cursors: [currentCursor, ...state.cursors],
          activeIndex: 0,
          rootIndex: !currentCursor ? 0 : null,
        };
      });
      return;
    }

    // Synchronize cursor trail on external URL changes (browser Back/Forward) without
    // truncating forward entries so browser Forward can restore the page position.
    setTrail((state) => {
      for (let i = state.activeIndex - 1; i >= 0; i -= 1) {
        if (state.cursors[i] === currentCursor) {
          return { ...state, activeIndex: i };
        }
      }
      for (let i = state.activeIndex + 1; i < state.cursors.length; i += 1) {
        if (state.cursors[i] === currentCursor) {
          return { ...state, activeIndex: i };
        }
      }
      return {
        cursors: [currentCursor],
        activeIndex: 0,
        rootIndex: null,
      };
    });
  }, [resetKey, currentCursor]);

  React.useEffect(() => {
    if (
      trail.activeIndex === 0 &&
      trail.rootIndex === null &&
      (!currentCursor || prevCursor === null)
    ) {
      setTrail((state) =>
        state.activeIndex === 0 && state.rootIndex === null ? { ...state, rootIndex: 0 } : state,
      );
    }
  }, [currentCursor, prevCursor, trail.activeIndex, trail.rootIndex]);

  // A page's index is known on page 1: no cursor, or the server says there is no previous
  // page (prev_cursor === null). A reloaded or shared mid-list `?cursor=` URL starts with an
  // empty stack and an unknown index; pages reached from it stay unknown.
  const firstPageKnown = !currentCursor || prevCursor === null;
  const pageIndex: number | null =
    trail.activeIndex === 0
      ? firstPageKnown
        ? 0
        : null
      : trail.rootIndex === null
        ? null
        : trail.rootIndex + trail.activeIndex;

  const goNext = React.useCallback(
    (nextCursor: string | null) => {
      const trimmed = nextCursor?.trim();
      if (!trimmed || trimmed.length > MAX_CURSOR_LEN || trimmed === currentCursor) {
        return;
      }
      pendingBackwardRef.current = null;
      pendingForwardRef.current = {
        from: currentCursor,
        to: trimmed,
        fromPageIndex: pageIndex,
      };
      onCursorChange(trimmed);
    },
    [currentCursor, onCursorChange, pageIndex],
  );

  const trimmedPrevCursor = prevCursor?.trim() ?? '';
  const canUsePrevCursorFallback =
    trail.activeIndex === 0 &&
    Boolean(currentCursor) &&
    trimmedPrevCursor.length > 0 &&
    trimmedPrevCursor.length <= MAX_CURSOR_LEN;

  const goPrevious = React.useCallback(() => {
    if (trail.activeIndex > 0) {
      const target = trail.cursors[trail.activeIndex - 1];
      pendingForwardRef.current = null;
      pendingBackwardRef.current = { expectedCursor: target };
      onCursorChange(target);
      return;
    }
    if (canUsePrevCursorFallback) {
      pendingForwardRef.current = null;
      pendingBackwardRef.current = { expectedCursor: trimmedPrevCursor };
      onCursorChange(trimmedPrevCursor);
    }
  }, [
    canUsePrevCursorFallback,
    onCursorChange,
    trail.activeIndex,
    trail.cursors,
    trimmedPrevCursor,
  ]);

  const reset = React.useCallback(() => {
    pendingForwardRef.current = null;
    pendingBackwardRef.current = null;
    setTrail({
      cursors: [currentCursor],
      activeIndex: 0,
      rootIndex: null,
    });
  }, [currentCursor]);

  return {
    pageIndex,
    hasPrevious: trail.activeIndex > 0 || canUsePrevCursorFallback,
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
