import * as assert from "node:assert/strict";
import { Buffer } from "node:buffer";
import { test } from "node:test";
import { postCompletion, warnSuperseded } from "./completion.ts";
import type { SpecResult } from "./types.ts";

const identity = { repository: "example/project", gh_job_id: "42", gh_job_name: "worker" };
const failedSpec: SpecResult = {
  spec_path: "failed.spec.ts",
  status: "failed",
  actual_duration_ms: 25,
  test_cases: [],
};

test("resends an oversized completion with every spec and test attempt", async () => {
  const limit = 10 * 1024 * 1024;
  const stack = "雪".repeat(2 * 1024 * 1024);
  const attempt = {
    title: "saves a draft",
    full_title: "editor > saves a draft",
    status: "failed" as const,
    retry_count: 1,
    duration_ms: 12,
    ordinal: 0,
    attachments: { screenshots: [{ key: "local/screenshot.png" }] },
  };
  const passedSpec: SpecResult = { ...failedSpec, spec_path: "passed.spec.ts", status: "passed" };
  const body = {
    ...identity,
    results: [
      {
        ...failedSpec,
        error_message: "failed spec",
        error_stack: stack,
        test_cases: [{ ...attempt, error_message: "expected a draft", error_stack: stack }],
      },
      passedSpec,
    ],
  };
  const calls: string[] = [];
  const warnings: string[] = [];
  const result = await postCompletion(
    async (payload) => {
      calls.push(payload);
      return { status: Buffer.byteLength(payload) > limit ? 413 : 200 };
    },
    body,
    (message) => warnings.push(message),
  );

  assert.equal(result.status, 200);
  assert.equal(calls.length, 2);
  assert.ok(calls[0]!.length < limit);
  assert.ok(Buffer.byteLength(calls[0]!) > limit);
  assert.deepEqual(JSON.parse(calls[1]!), {
    ...identity,
    results: [{ ...failedSpec, test_cases: [attempt] }, passedSpec],
  });
  assert.equal(body.results[0]!.error_stack, stack);
  assert.match(warnings[0]!, /HTTP 413/);
});

test("keeps diagnostics when the first completion is accepted", async () => {
  const body = { ...identity, results: [{ ...failedSpec, error_message: "example failure" }] };
  const calls: string[] = [];
  const result = await postCompletion(
    async (payload) => {
      calls.push(payload);
      return { status: 200 };
    },
    body,
    () => assert.fail("unexpected reduction warning"),
  );
  assert.equal(result.status, 200);
  assert.deepEqual(
    calls.map((payload) => JSON.parse(payload)),
    [body],
  );
});

test("stops if the smallest completion still receives HTTP 413", async () => {
  const body = { ...identity, results: [failedSpec] };
  const withDiagnostics = { ...body, results: [{ ...failedSpec, error_stack: "example stack" }] };
  for (const [payload, attempts] of [
    [body, 1],
    [withDiagnostics, 2],
  ] as const) {
    let posted = 0;
    await assert.rejects(
      postCompletion(
        async () => {
          posted++;
          return { status: 413 };
        },
        payload,
        () => {},
      ),
      /HTTP 413 for a \d+-byte payload without error messages or stacks/,
    );
    assert.equal(posted, attempts);
  }
});

test("still posts the compact completion when it exceeds the default body cap", async () => {
  const cap = 64;
  const body = { ...identity, results: [failedSpec] };
  const calls: string[] = [];
  const warnings: string[] = [];
  const result = await postCompletion(
    async (payload) => {
      calls.push(payload);
      return { status: 200 };
    },
    body,
    (message) => warnings.push(message),
    cap,
  );
  assert.equal(result.status, 200);
  assert.deepEqual(
    calls.map((payload) => JSON.parse(payload)),
    [body],
  );
  assert.match(warnings[0]!, /still \d+ bytes.*over the default 64-byte cap/);
});

test("skips the full completion when it exceeds the body cap", async () => {
  const cap = 1024;
  const stack = "x".repeat(4 * cap);
  const body = { ...identity, results: [{ ...failedSpec, error_stack: stack }] };
  const calls: string[] = [];
  const warnings: string[] = [];
  const result = await postCompletion(
    async (payload) => {
      calls.push(payload);
      if (Buffer.byteLength(payload) > cap) {
        throw Object.assign(new TypeError("fetch failed"), { cause: { code: "UND_ERR_SOCKET" } });
      }
      return { status: 200 };
    },
    body,
    (message) => warnings.push(message),
    cap,
  );
  assert.equal(result.status, 200);
  assert.deepEqual(
    calls.map((payload) => JSON.parse(payload)),
    [{ ...identity, results: [failedSpec] }],
  );
  assert.match(warnings[0]!, /over the 1024-byte cap/);
});

test("warns naming each superseded unit and stays quiet otherwise", () => {
  const warnings: string[] = [];
  warnSuperseded(undefined, (m) => warnings.push(m));
  warnSuperseded([], (m) => warnings.push(m));
  assert.deepEqual(warnings, []);
  warnSuperseded(["u1", "u2"], (m) => warnings.push(m));
  assert.equal(warnings.length, 1);
  assert.match(warnings[0], /u1, u2/);
  assert.match(warnings[0], /not applied/);
  assert.match(warnings[0], /unit no longer owned by the reporting lease/);
});

test("falls back to compact completion when full post throws (e.g. socket drop under lowered cap)", async () => {
  const cap = 4096;
  const body = { ...identity, results: [{ ...failedSpec, error_stack: "x".repeat(512) }] };
  const calls: string[] = [];
  const warnings: string[] = [];
  const result = await postCompletion(
    async (payload) => {
      calls.push(payload);
      if (calls.length === 1) {
        throw Object.assign(new TypeError("fetch failed"), { cause: { code: "UND_ERR_SOCKET" } });
      }
      return { status: 200 };
    },
    body,
    (message) => warnings.push(message),
    cap,
  );
  assert.equal(result.status, 200);
  assert.equal(calls.length, 2);
  assert.deepEqual(JSON.parse(calls[1]!), { ...identity, results: [failedSpec] });
  assert.match(warnings[0]!, /fetch failed.*resending without error messages and stacks/);
});

test("rethrows full post error when compact payload is not smaller", async () => {
  const body = { ...identity, results: [failedSpec] };
  let attempts = 0;
  await assert.rejects(
    postCompletion(
      async () => {
        attempts++;
        throw new Error("network down");
      },
      body,
      () => assert.fail("unexpected warning"),
    ),
    /network down/,
  );
  assert.equal(attempts, 1);
});
