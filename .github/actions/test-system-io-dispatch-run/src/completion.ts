import type { SpecResult } from "./types";

type CompletionPayload = Record<string, unknown> & { results: SpecResult[] };

/** Retry an oversized completion once, preserving every leased spec and test attempt. */
export async function postCompletion<T extends { status: number }>(
  post: (payload: string) => Promise<T>,
  body: CompletionPayload,
  warn: (message: string) => void,
): Promise<T> {
  const full = JSON.stringify(body);
  const response = await post(full);
  if (response.status !== 413) return response;

  // The shard upload keeps the original report. Remove only diagnostic text
  // from this request so the orchestrator can still record the entire lease.
  const compact = JSON.stringify({
    ...body,
    results: body.results.map((result) => ({
      ...withoutDiagnosticText(result),
      test_cases: result.test_cases.map(withoutDiagnosticText),
    })),
  });
  const fullBytes = Buffer.byteLength(full);
  const compactBytes = Buffer.byteLength(compact);
  if (compactBytes < fullBytes) {
    warn(
      `complete received HTTP 413; resending without error messages and stacks (${fullBytes} → ${compactBytes} bytes)`,
    );
    const retry = await post(compact);
    if (retry.status !== 413) return retry;
  }

  throw new Error(
    `complete failed: HTTP 413 for a ${compactBytes}-byte payload without error messages or stacks`,
  );
}

function withoutDiagnosticText<T extends { error_message?: string; error_stack?: string }>(
  result: T,
) {
  const { error_message: _message, error_stack: _stack, ...remaining } = result;
  return remaining;
}
