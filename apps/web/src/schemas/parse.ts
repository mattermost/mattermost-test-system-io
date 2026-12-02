import type { z } from 'zod';

export class SchemaValidationError extends Error {
  constructor(
    public endpoint: string,
    public issues: z.ZodIssue[],
  ) {
    super(`Invalid API response from ${endpoint}: ${issues.map((i) => i.message).join('; ')}`);
    this.name = 'SchemaValidationError';
  }
}

export function parseApiResponse<T>(schema: z.ZodType<T>, raw: unknown, endpoint: string): T {
  const result = schema.safeParse(raw);
  if (!result.success) {
    throw new SchemaValidationError(endpoint, result.error.issues);
  }
  return result.data;
}
