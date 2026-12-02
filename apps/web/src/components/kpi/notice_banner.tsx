import { Info, X } from 'lucide-react';
import { cn } from '@/lib/utils';

export interface NoticeBannerProps {
  notices: ReadonlyArray<string>;
  variant?: 'info' | 'warning';
  onDismiss?: () => void;
  className?: string;
}

export function NoticeBanner({
  notices,
  variant = 'info',
  onDismiss,
  className,
}: NoticeBannerProps) {
  const uniqueNotices = Array.from(new Set(notices.map((n) => n.trim()).filter(Boolean)));
  if (uniqueNotices.length === 0) return null;

  const isWarning = variant === 'warning';

  return (
    <div
      role="status"
      aria-live="polite"
      className={cn(
        'kpi-banner flex items-start justify-between gap-3 rounded-lg border px-4 py-2.5 text-sm',
        isWarning
          ? 'border-[var(--kpi-callout-warn-border)] bg-[var(--kpi-callout-warn-bg)] text-[var(--kpi-callout-warn-fg)]'
          : 'border-[var(--kpi-banner-info-border)] bg-[var(--kpi-banner-info-bg)] text-[var(--kpi-banner-info-fg)]',
        className,
      )}
    >
      <div className="flex items-start gap-2.5">
        <Info className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
        <ul className="space-y-0.5">
          {uniqueNotices.map((notice) => (
            <li key={notice}>{notice}</li>
          ))}
        </ul>
      </div>
      {onDismiss && (
        <button
          type="button"
          onClick={onDismiss}
          aria-label="Dismiss notice"
          className="inline-flex min-h-7 min-w-7 shrink-0 cursor-pointer items-center justify-center rounded p-1 transition-opacity hover:opacity-80"
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      )}
    </div>
  );
}
