import type { ReactNode } from 'react';
import { Tabs as BaseTabs } from '@base-ui/react/tabs';
import { cn } from '@/lib/utils';

interface TabsProps {
  value: string;
  onValueChange: (value: string) => void;
  className?: string;
  children: ReactNode;
}

export function Tabs({ value, onValueChange, className, children }: TabsProps) {
  return (
    <BaseTabs.Root
      value={value}
      onValueChange={(nextValue) => {
        if (typeof nextValue === 'string') {
          onValueChange(nextValue);
        }
      }}
      className={cn('w-full', className)}
    >
      {children}
    </BaseTabs.Root>
  );
}

interface TabsListProps {
  className?: string;
  children: ReactNode;
  ariaLabel?: string;
}

export function TabsList({ className, children, ariaLabel }: TabsListProps) {
  return (
    <BaseTabs.List
      aria-label={ariaLabel}
      className={cn(
        'kpi-scroll-fade-x flex max-w-full items-center gap-1 overflow-x-auto border-b border-[var(--kpi-border)]',
        className,
      )}
    >
      {children}
    </BaseTabs.List>
  );
}

interface TabsTriggerProps {
  value: string;
  className?: string;
  children: ReactNode;
}

export function TabsTrigger({ value, className, children }: TabsTriggerProps) {
  return (
    <BaseTabs.Tab
      value={value}
      className={cn(
        'inline-flex min-h-9 shrink-0 cursor-pointer items-center gap-2 px-4 py-2 text-sm font-medium transition-colors text-[var(--kpi-text-muted)] hover:text-[var(--kpi-text-primary)] aria-selected:text-[var(--kpi-link)]',
        className,
      )}
    >
      {children}
    </BaseTabs.Tab>
  );
}

interface TabsContentProps {
  value: string;
  className?: string;
  children: ReactNode;
}

export function TabsContent({ value, className, children }: TabsContentProps) {
  return (
    <BaseTabs.Panel value={value} className={cn('pt-4', className)}>
      {children}
    </BaseTabs.Panel>
  );
}
