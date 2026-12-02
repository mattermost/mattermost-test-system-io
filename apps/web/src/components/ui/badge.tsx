import * as React from 'react';
import { cn } from '@/lib/utils';

export type BadgeVariant = 'default' | 'secondary' | 'outline' | 'ok' | 'rk' | 'of' | 'nw' | 'na';

const BADGE_CLASSES: Record<BadgeVariant, string> = {
  default: 'bg-[var(--kpi-nav-active-bg)] text-[var(--kpi-nav-active-fg)] border-transparent',
  secondary:
    'bg-[var(--kpi-bg-subtle)] text-[var(--kpi-text-secondary)] border-[var(--kpi-border)]',
  outline: 'bg-transparent text-[var(--kpi-text-secondary)] border-[var(--kpi-control-border)]',
  ok: 'bg-[var(--kpi-ok-bg)] text-[var(--kpi-ok-fg)] border-transparent',
  rk: 'bg-[var(--kpi-rk-bg)] text-[var(--kpi-rk-fg)] border-transparent',
  of: 'bg-[var(--kpi-of-bg)] text-[var(--kpi-of-fg)] border-transparent',
  nw: 'bg-[var(--kpi-nw-bg)] text-[var(--kpi-nw-fg)] border-transparent',
  na: 'bg-[var(--kpi-na-bg)] text-[var(--kpi-na-fg)] border-transparent',
};

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement> {
  variant?: BadgeVariant;
}

export function Badge({ className, variant = 'secondary', ...props }: BadgeProps) {
  return (
    <span
      className={cn(
        'kpi-pill inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-semibold leading-tight',
        BADGE_CLASSES[variant],
        className,
      )}
      {...props}
    />
  );
}
