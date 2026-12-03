import { useEffect, useMemo } from 'react';
import { useRouterState } from '@tanstack/react-router';
import { toast } from 'sonner';
import type { z } from 'zod';
import { parseSearchWithNotices, searchStrToRecord } from '@/schemas/search_params';

const DEFAULT_EMPTY_RECORD = {};

export function useUrlFallbackNotices<Shape extends z.ZodRawShape>(
  schema: z.ZodObject<Shape>,
  defaults?: Partial<z.infer<z.ZodObject<Shape>>>,
): string[] {
  const searchStr = useRouterState({
    select: (state) => state.location.searchStr,
  });

  const notices = useMemo(() => {
    const raw = searchStrToRecord(searchStr);
    const resolvedDefaults =
      defaults ?? (DEFAULT_EMPTY_RECORD as Partial<z.infer<z.ZodObject<Shape>>>);
    return parseSearchWithNotices(raw, schema, resolvedDefaults).notices;
  }, [searchStr, schema, defaults]);

  useEffect(() => {
    for (const notice of notices) {
      toast.info(notice, { id: `url-fallback:${notice}` });
    }
  }, [notices]);

  return notices;
}
