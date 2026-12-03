import { useParams } from '@tanstack/react-router';
import { parseReportPathSplat } from '@/lib/report_urls';
import { FilteredReportPage } from '@/pages/filtered_report_page';
import { FilteredReportsPage } from '@/pages/filtered_reports_page';

function decodeParamSafe(value: string | undefined): string | undefined {
  if (!value) return value;
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

export function ReportPathRouter() {
  const params = useParams({ strict: false }) as { repo?: string; _splat?: string };
  const repo = decodeParamSafe(params.repo);
  const splat = params._splat ?? '';
  const parsed = parseReportPathSplat(splat);

  if (!repo || !parsed) {
    return <FilteredReportsPage repo={repo} />;
  }

  switch (parsed.mode) {
    case 'consolidated':
      return (
        <FilteredReportPage
          repo={repo}
          branch={parsed.branch}
          commit={parsed.commit}
          name={parsed.name}
        />
      );
    case 'commit':
      return <FilteredReportsPage repo={repo} branch={parsed.branch} commit={parsed.commit} />;
    case 'branch':
      return <FilteredReportsPage repo={repo} branch={parsed.branch} />;
  }
}
