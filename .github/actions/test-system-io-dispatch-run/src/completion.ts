import type { SpecResult } from "./types";

type CompletionPayload = Record<string, unknown> & { results: SpecResult[] };

// shortcut: mirrors the server default for TSIO_MAX_ORCHESTRATION_COMPLETE_BODY_BYTES and drifts if it is overridden; upgrade path is exposing the cap via GET /api/v1/config.
const DEFAULT_MAX_BODY_BYTES = 64 * 1024 * 1024;

/** Retry an oversized completion once, preserving every leased spec and test attempt. */
export async function postCompletion<T extends { status: number }>(
  post: (payload: string) => Promise<T>,
  body: CompletionPayload,
  warn: (message: string) => void,
  maxBodyBytes = DEFAULT_MAX_BODY_BYTES,
): Promise<T> {
  const full = JSON.stringify(body);
  const fullBytes = Buffer.byteLength(full);
  const overCap = fullBytes > maxBodyBytes;
  let fullError: unknown;
  if (!overCap) {
    try {
      const response = await post(full);
      if (response.status !== 413) return response;
    } catch (err) {
      fullError = err;
    }
  }

  // The shard upload keeps the original report. Remove only diagnostic text
  // from this request so the orchestrator can still record the entire lease.
  const compact = JSON.stringify({
    ...body,
    results: body.results.map((result) => ({
      ...withoutDiagnosticText(result),
      test_cases: result.test_cases.map(withoutDiagnosticText),
    })),
  });
  const compactBytes = Buffer.byteLength(compact);
  if (fullError !== undefined && compactBytes >= fullBytes) {
    throw fullError;
  }
  if (overCap && compactBytes > maxBodyBytes) {
    warn(
      `complete payload is still ${compactBytes} bytes without error messages and stacks, over the default ${maxBodyBytes}-byte cap; sending it anyway because the server's cap is configurable`,
    );
  }
  if (overCap || compactBytes < fullBytes) {
    warn(
      overCap
        ? `complete payload is ${fullBytes} bytes, over the ${maxBodyBytes}-byte cap; sending without error messages and stacks (${fullBytes} → ${compactBytes} bytes)`
        : fullError !== undefined
          ? `complete request failed (${fullError instanceof Error ? fullError.message : String(fullError)}); resending without error messages and stacks (${fullBytes} → ${compactBytes} bytes)`
          : `complete received HTTP 413; resending without error messages and stacks (${fullBytes} → ${compactBytes} bytes)`,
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

/** Warn when the server skipped units no longer owned by the reporting lease. */
export function warnSuperseded(ids: string[] | undefined, warn: (message: string) => void): void {
  if (!ids || ids.length === 0) return;
  warn(
    `result for unit(s) ${ids.join(", ")} not applied (unit no longer owned by the reporting lease)`,
  );
}
