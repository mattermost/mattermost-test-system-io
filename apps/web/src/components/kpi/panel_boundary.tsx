import * as React from 'react';
import { AlertTriangle, Clock, RotateCcw } from 'lucide-react';
import type { KpiPanelError } from '@/schemas/kpi';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import { cn } from '@/lib/utils';

const MODULE_LOAD_ERROR_PATTERNS = [
  /failed to fetch dynamically imported module/i,
  /importing a module script failed/i,
  /error loading dynamically imported module/i,
  /loading (?:css )?chunk .+ failed/i,
  /unable to preload css/i,
];

function isModuleLoadError(error: KpiPanelError | Error): boolean {
  if (!(error instanceof Error)) return false;
  if (error.name === 'ChunkLoadError') return true;
  return MODULE_LOAD_ERROR_PATTERNS.some((pattern) => pattern.test(error.message));
}

interface PanelBoundaryState {
  caughtError: Error | null;
  resetKey: number;
}

class PanelErrorBoundary extends React.Component<
  {
    onReset?: () => void;
    onReload?: () => void;
    title?: string;
    children: React.ReactNode;
  },
  PanelBoundaryState
> {
  state: PanelBoundaryState = { caughtError: null, resetKey: 0 };

  static getDerivedStateFromError(error: Error): Partial<PanelBoundaryState> {
    return { caughtError: error };
  }

  private handleReset = () => {
    this.setState((prev) => ({ caughtError: null, resetKey: prev.resetKey + 1 }));
    this.props.onReset?.();
  };

  render() {
    if (this.state.caughtError) {
      return (
        <PanelErrorState
          title={this.props.title}
          error={this.state.caughtError}
          onRetry={this.handleReset}
          onReload={this.props.onReload}
        />
      );
    }
    return <React.Fragment key={this.state.resetKey}>{this.props.children}</React.Fragment>;
  }
}

export interface PanelErrorStateProps {
  title?: string;
  error: KpiPanelError | Error;
  onRetry?: () => void;
  onReload?: () => void;
  className?: string;
}

export function PanelErrorState({
  title,
  error,
  onRetry,
  onReload,
  className,
}: PanelErrorStateProps) {
  const isPanelErr = !(error instanceof Error);
  const timedOut = isPanelErr && error.timed_out;
  const moduleLoadFailed = isModuleLoadError(error);
  const message = error.message || 'Unable to load this section.';
  const handleReload = onReload ?? (() => window.location.reload());

  return (
    <Card
      role="alert"
      className={cn(
        'border-[var(--kpi-callout-warn-border)] bg-[var(--kpi-callout-warn-bg)] text-[var(--kpi-callout-warn-fg)]',
        className,
      )}
    >
      <CardContent className="flex flex-col gap-3 p-5 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex items-start gap-2.5">
          {timedOut ? (
            <Clock className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
          ) : (
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
          )}
          <div className="space-y-0.5">
            <p className="text-sm font-semibold">
              {title ? `${title}: ` : ''}
              {timedOut ? 'Section query timed out' : 'Section unavailable'}
            </p>
            <p className="text-xs opacity-90">{message}</p>
          </div>
        </div>
        {moduleLoadFailed ? (
          <Button type="button" variant="outline" size="sm" onClick={handleReload}>
            <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
            Reload page
          </Button>
        ) : (
          onRetry && (
            <Button type="button" variant="outline" size="sm" onClick={onRetry}>
              <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
              Retry
            </Button>
          )
        )}
      </CardContent>
    </Card>
  );
}

export interface PanelBoundaryProps {
  title?: string;
  isLoading?: boolean;
  error?: KpiPanelError | Error | null;
  skeleton?: React.ReactNode;
  onRetry?: () => void;
  onReload?: () => void;
  className?: string;
  children: React.ReactNode;
}

export function PanelBoundary({
  title,
  isLoading = false,
  error = null,
  skeleton,
  onRetry,
  onReload,
  className,
  children,
}: PanelBoundaryProps) {
  if (isLoading) {
    return (
      <div
        className={className}
        aria-busy="true"
        aria-label={title ? `Loading ${title}` : 'Loading'}
      >
        {skeleton ?? (
          <Card className="min-h-44">
            <CardContent className="space-y-3 p-5">
              <Skeleton className="h-4 w-40" />
              <Skeleton className="h-28 w-full" />
            </CardContent>
          </Card>
        )}
      </div>
    );
  }

  if (error) {
    return (
      <PanelErrorState
        title={title}
        error={error}
        onRetry={onRetry}
        onReload={onReload}
        className={className}
      />
    );
  }

  return (
    <PanelErrorBoundary title={title} onReset={onRetry} onReload={onReload}>
      {children}
    </PanelErrorBoundary>
  );
}
