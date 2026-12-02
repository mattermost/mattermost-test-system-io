import { Toaster as SonnerToaster, type ToasterProps } from 'sonner';
import { useTheme } from '@/contexts/theme_context';

export function Toaster(props: ToasterProps) {
  const { resolvedTheme } = useTheme();
  return (
    <SonnerToaster
      theme={resolvedTheme}
      position="bottom-right"
      closeButton
      toastOptions={{
        classNames: {
          toast:
            'border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] text-[var(--kpi-text-primary)] shadow-lg',
          description: 'text-[var(--kpi-text-muted)]',
          actionButton:
            'bg-[var(--kpi-repo-active-bg)] text-[var(--kpi-repo-active-fg)] font-medium',
          cancelButton: 'bg-[var(--kpi-bg-subtle)] text-[var(--kpi-text-secondary)]',
        },
      }}
      {...props}
    />
  );
}
