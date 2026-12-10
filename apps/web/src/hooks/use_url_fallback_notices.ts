import { useMemo } from 'react';
import { useRouterState } from '@tanstack/react-router';
import {
  parseSearchWithNotices,
  searchStrToRecord,
  type SearchSchema,
} from '@/schemas/search_params';

const DEFAULT_EMPTY_RECORD = {};

export function useUrlFallbackNotices<T extends object>(
  schema: SearchSchema<T>,
  defaults?: Partial<T>,
): string[] {
  const searchStr = useRouterState({
    select: (state) => state.location.searchStr,
  });

  return useMemo(() => {
    const raw = searchStrToRecord(searchStr);
    const resolvedDefaults = (defaults ?? DEFAULT_EMPTY_RECORD) as Partial<T>;
    return parseSearchWithNotices(raw, schema, resolvedDefaults).notices;
  }, [searchStr, schema, defaults]);
}
