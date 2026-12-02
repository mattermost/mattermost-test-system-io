import * as React from 'react';
import { cn } from '@/lib/utils';

export type ButtonVariant = 'default' | 'secondary' | 'outline' | 'ghost' | 'destructive';
export type ButtonSize = 'sm' | 'md' | 'lg' | 'icon';

const VARIANT_CLASSES: Record<ButtonVariant, string> = {
  default:
    'bg-[var(--kpi-repo-active-bg)] text-[var(--kpi-repo-active-fg)] hover:opacity-90 border border-transparent',
  secondary:
    'bg-[var(--kpi-bg-subtle)] text-[var(--kpi-text-primary)] hover:bg-[var(--kpi-bg-hover)] border border-[var(--kpi-border)]',
  outline:
    'bg-[var(--kpi-bg-card)] text-[var(--kpi-text-primary)] border border-[var(--kpi-control-border)] hover:bg-[var(--kpi-bg-subtle)]',
  ghost:
    'bg-transparent text-[var(--kpi-text-secondary)] hover:bg-[var(--kpi-bg-subtle)] hover:text-[var(--kpi-text-primary)] border border-transparent',
  destructive:
    'bg-[var(--kpi-of-bg)] text-[var(--kpi-of-fg)] border border-[var(--kpi-of-bar)] hover:opacity-90',
};

const SIZE_CLASSES: Record<ButtonSize, string> = {
  sm: 'min-h-8 px-2.5 py-1 text-xs',
  md: 'min-h-9 px-3.5 py-1.5 text-sm',
  lg: 'min-h-10 px-4 py-2 text-sm',
  icon: 'min-h-9 min-w-9 p-2',
};

export interface ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: ButtonSize;
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant = 'default', size = 'md', type = 'button', ...props }, ref) => (
    <button
      ref={ref}
      type={type}
      className={cn(
        'inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-md font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50',
        VARIANT_CLASSES[variant],
        SIZE_CLASSES[size],
        className,
      )}
      {...props}
    />
  ),
);
Button.displayName = 'Button';
