import { AlertTriangle, CheckCircle2, MinusCircle, Sparkles, XCircle } from 'lucide-react';
import type { KpiGradeResult } from '@/schemas/kpi';
import { cn } from '@/lib/utils';

export type GradePillTone = KpiGradeResult['status'] | 'new';

const TONE_CLASSES: Record<GradePillTone, string> = {
  on_track: 'bg-[var(--kpi-ok-bg)] text-[var(--kpi-ok-fg)]',
  at_risk: 'bg-[var(--kpi-rk-bg)] text-[var(--kpi-rk-fg)]',
  off_track: 'bg-[var(--kpi-of-bg)] text-[var(--kpi-of-fg)]',
  not_applicable: 'bg-[var(--kpi-na-bg)] text-[var(--kpi-na-fg)]',
  new: 'bg-[var(--kpi-nw-bg)] text-[var(--kpi-nw-fg)]',
};

function GradeIcon({ status }: { status: GradePillTone }) {
  switch (status) {
    case 'on_track':
      return <CheckCircle2 className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />;
    case 'at_risk':
      return <AlertTriangle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />;
    case 'off_track':
      return <XCircle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />;
    case 'new':
      return <Sparkles className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />;
    case 'not_applicable':
      return <MinusCircle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />;
  }
}

export type GradePillProps =
  | {
      grade: Pick<KpiGradeResult, 'status' | 'label'>;
      status?: never;
      label?: never;
      className?: string;
    }
  | {
      grade?: never;
      status: GradePillTone;
      label: string;
      className?: string;
    };

export function GradePill(props: GradePillProps) {
  const status: GradePillTone = props.grade ? props.grade.status : props.status;
  const label = props.grade ? props.grade.label : props.label;

  return (
    <span
      data-grade-pill={status}
      className={cn(
        'kpi-pill inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-semibold leading-snug whitespace-nowrap',
        TONE_CLASSES[status],
        props.className,
      )}
    >
      <GradeIcon status={status} />
      <span>{label}</span>
    </span>
  );
}
