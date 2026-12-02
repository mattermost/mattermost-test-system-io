import { QueryClient } from '@tanstack/react-query';
import { ApiError } from '@/services/api';
import { SchemaValidationError } from '@/schemas/parse';

export function shouldRetryQuery(failureCount: number, error: unknown): boolean {
  if (error instanceof SchemaValidationError) {
    return false;
  }
  if (error instanceof ApiError && error.status >= 400 && error.status < 500) {
    return false;
  }
  return failureCount < 2;
}

export function createAppQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 60_000,
        retry: shouldRetryQuery,
      },
    },
  });
}
