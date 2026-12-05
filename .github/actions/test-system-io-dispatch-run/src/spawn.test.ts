import { test } from "node:test";
import * as assert from "node:assert/strict";
import * as os from "node:os";
import { Writable } from "node:stream";
import {
  deadlineInterruptedResults,
  LEASE_DEADLINE_MESSAGE,
  OutputTail,
  spawnWithDeadline,
} from "./spawn.ts";

const cwd = os.tmpdir();

test("spawnWithDeadline: a child that exits on its own reports its status and timedOut=false", async () => {
  const out = await spawnWithDeadline(process.execPath, ["-e", "process.exit(3)"], {
    cwd,
    timeoutMs: 30_000,
  });
  assert.equal(out.status, 3);
  assert.equal(out.timedOut, false);
  assert.equal(out.error, undefined);
});

test("spawnWithDeadline: no timeout means no kill timer", async () => {
  const out = await spawnWithDeadline(process.execPath, ["-e", "process.exit(0)"], { cwd });
  assert.equal(out.status, 0);
  assert.equal(out.timedOut, false);
});

test("spawnWithDeadline: a child still running at the deadline is killed and marked timedOut", async () => {
  const started = Date.now();
  const out = await spawnWithDeadline(process.execPath, ["-e", "setTimeout(() => {}, 60000)"], {
    cwd,
    timeoutMs: 200,
  });
  assert.equal(out.timedOut, true);
  assert.equal(out.signal, "SIGKILL");
  assert.ok(Date.now() - started < 10_000, "resolved well before the child would have exited");
});

test("spawnWithDeadline: a missing binary resolves with error, not a throw", async () => {
  const out = await spawnWithDeadline("definitely-not-a-binary-tsio", [], { cwd, timeoutMs: 5000 });
  assert.ok(out.error instanceof Error);
  assert.equal(out.timedOut, false);
});

// stdout and stderr are separate pipes with no order between them, so each is asserted on its own.
test("spawnWithDeadline: captureTailBytes keeps the end of stdout", async () => {
  const out = await spawnWithDeadline(
    process.execPath,
    ["-e", "process.stdout.write('a'.repeat(100) + 'OUT'); process.exit(2)"],
    { cwd, timeoutMs: 30_000, captureTailBytes: 10 },
  );
  assert.equal(out.status, 2);
  assert.equal(out.outputTail, "aaaaaaaOUT");
});

test("spawnWithDeadline: captureTailBytes keeps the end of stderr", async () => {
  const out = await spawnWithDeadline(
    process.execPath,
    ["-e", "process.stderr.write('b'.repeat(100) + 'ERR'); process.exit(2)"],
    { cwd, timeoutMs: 30_000, captureTailBytes: 10 },
  );
  assert.equal(out.status, 2);
  assert.equal(out.outputTail, "bbbbbbbERR");
});

test("spawnWithDeadline: without captureTailBytes there is no outputTail", async () => {
  const out = await spawnWithDeadline(process.execPath, ["-e", "console.log('x')"], { cwd });
  assert.equal(out.outputTail, undefined);
});

test("spawnWithDeadline: settles soon after the child exits when a daemon it started keeps the pipes open", async () => {
  const started = Date.now();
  const out = await spawnWithDeadline(
    process.execPath,
    [
      "-e",
      "const d = require('node:child_process').spawn(process.execPath, ['-e', 'setTimeout(() => {}, 60000)'], { detached: true, stdio: 'inherit' }); d.unref(); console.log('daemon ' + d.pid);",
    ],
    { cwd, timeoutMs: 30_000, captureTailBytes: 1024 },
  );
  const pid = Number(/daemon (\d+)/.exec(out.outputTail ?? "")?.[1]);
  if (pid) process.kill(pid, "SIGKILL");
  assert.equal(out.status, 0);
  assert.ok(pid > 0, "daemon pid captured");
  assert.ok(Date.now() - started < 10_000, "did not wait for the daemon");
});

test("spawnWithDeadline: a child that exited before its deadline is not timedOut when a daemon holds the pipes past it", async () => {
  const out = await spawnWithDeadline(
    process.execPath,
    [
      "-e",
      "const d = require('node:child_process').spawn(process.execPath, ['-e', 'setTimeout(() => {}, 60000)'], { detached: true, stdio: 'inherit' }); d.unref(); console.log('daemon ' + d.pid);",
    ],
    { cwd, timeoutMs: 500, captureTailBytes: 1024 },
  );
  const pid = Number(/daemon (\d+)/.exec(out.outputTail ?? "")?.[1]);
  if (pid) process.kill(pid, "SIGKILL");
  assert.equal(out.status, 0);
  assert.equal(out.signal, null);
  assert.equal(out.timedOut, false);
});

/** A sink that takes 2ms per write and records the most it ever held unwritten. */
function slowSink(): { sink: Writable; received: () => number; maxBuffered: () => number } {
  let received = 0;
  let maxBuffered = 0;
  const sink = new Writable({
    highWaterMark: 1024,
    write(chunk: Buffer, _enc, cb) {
      received += chunk.length;
      setTimeout(cb, 2);
    },
  });
  const write = sink.write.bind(sink);
  sink.write = ((chunk: Buffer) => {
    const ok = write(chunk);
    maxBuffered = Math.max(maxBuffered, sink.writableLength);
    return ok;
  }) as typeof sink.write;
  return { sink, received: () => received, maxBuffered: () => maxBuffered };
}

test("spawnWithDeadline: captured output waits for a slow sink instead of queueing in memory", async () => {
  const out = slowSink();
  const err = slowSink();
  const total = 4 * 1024 * 1024;
  const result = await spawnWithDeadline(
    process.execPath,
    [
      "-e",
      `const b = Buffer.alloc(65536, 97); for (let i = 0; i < ${total / 65536}; i++) { process.stdout.write(b); process.stderr.write(b); }`,
    ],
    {
      cwd,
      timeoutMs: 60_000,
      captureTailBytes: 16,
      outputSinks: { stdout: out.sink, stderr: err.sink },
    },
  );
  assert.equal(result.status, 0);
  assert.equal(result.timedOut, false);
  await Promise.all([out, err].map(({ sink }) => new Promise((r) => sink.end(r))));
  assert.equal(out.received(), total);
  assert.equal(err.received(), total);
  // A few pipe chunks already read when the stream paused can queue, not the whole 4 MB.
  assert.ok(out.maxBuffered() <= 512 * 1024, `stdout sink held ${out.maxBuffered()} bytes`);
  assert.ok(err.maxBuffered() <= 512 * 1024, `stderr sink held ${err.maxBuffered()} bytes`);
});

test("OutputTail: keeps the last maxBytes and does not start mid-character", () => {
  const tail = new OutputTail(4);
  tail.push(Buffer.from("abc"));
  tail.push(Buffer.from("dé"));
  assert.equal(tail.toString(), "cdé");
  const cut = new OutputTail(1);
  cut.push(Buffer.from("é"));
  assert.equal(cut.toString(), "");
});

test("deadlineInterruptedResults: every spec in the lease is interrupted, so /complete covers the lease", () => {
  const results = deadlineInterruptedResults(["a.spec.ts", "b.spec.ts"], 1234);
  assert.deepEqual(
    results.map((r) => [r.spec_path, r.status, r.actual_duration_ms, r.test_cases.length]),
    [
      ["a.spec.ts", "interrupted", 1234, 0],
      ["b.spec.ts", "interrupted", 1234, 0],
    ],
  );
  assert.match(results[0]!.error_message ?? "", /killed at worker deadline/);
  const cut = deadlineInterruptedResults(["a.spec.ts"], 1234, LEASE_DEADLINE_MESSAGE);
  assert.match(
    cut[0]!.error_message ?? "",
    /killed at the unit's lease deadline \(lease-timeout-ms\)/,
  );
});
