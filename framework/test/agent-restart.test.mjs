import "../scripts/test-file-tmpdir.mjs";
/** `oats restart <instance>` (feature agent-restart, lib/agent-restart.mjs): the program again with its
 *  conversation, at the end of its turn, or nothing stopped. */
import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { spawn } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";
import { CLI } from "./helpers/v2-deployment.mjs";
import { providerDeployment } from "./helpers/session-provider-fixture.mjs";
import { SID, streamAgents } from "./helpers/stream-agents.mjs";
import { restartAgent } from "../lib/agent-restart.mjs";
import { claimHomeFor, releaseHomeClaim, restartInstanceSession } from "../lib/core.mjs";

test("a restart keeps the conversation, and stops only the agent that it names", async (t) => {
  const { run, ok, agent, dies } = streamAgents(t);
  const seat = await agent("seat");
  seat.talked();
  const child = await agent("child", "--parent", "seat"), childPid = child.pid(), first = seat.pid();

  const done = run(["restart", "seat"]);
  assert.equal(done.exit, 0, JSON.stringify(done));
  assert.deepEqual([done.result.instance, done.result.resume.resumed, done.result.resume.sessionId], ["seat", true, SID]);
  assert.deepEqual([done.result.restart.wasRunning, done.result.restart.cut], [true, false]);
  assert.equal(seat.starts().length, 2);
  assert.notEqual(seat.pid(), first);
  assert.match(seat.starts().at(-1), new RegExp(`--resume ${SID} .*\\[\\]$`), "nothing of it was cut, so it gets no turn");
  assert.equal(seat.runs(), true);
  assert.equal(seat.held(), false, "its next turn is not held any more");
  assert.deepEqual([child.pid(), child.starts().length, child.runs()], [childPid, 1, true], "the agent that it started runs on");

  // A command of its own ended with the program: a turn tells it, so that it can start it again. A timer for one
  // time comes back, so the kernel leaves it for the new program's record.
  assert.doesNotMatch(seat.notice(), /This ended/);
  assert.equal(existsSync(join(seat.home, "left.json")), false);
  const timers = [{ id: "a1", at: "2099-01-01T10:00:00.000Z", words: "Later" }];
  seat.turn(false, { background: 1, timers: 1 }, { background: [{ kind: "local_bash", words: "the invented build" }], timers });
  ok("restart", "seat");
  assert.match(seat.notice(), /^Your program was started again at [^]*\n- a command or a monitor in the background: "the invented build"\n/);
  assert.deepEqual(JSON.parse(readFileSync(join(seat.home, "left.json"), "utf8")), { api: 1, own: { timers } });
  assert.match(seat.starts().at(-1), new RegExp(`--resume ${SID} .*\\[OATS continued this session`));

  // One that was stopped is started, with its conversation. It gets a turn: the stop can have cut one.
  seat.turn(true);
  ok("stop", "seat", "--no-recursive");
  assert.equal(ok("restart", "seat").restart.wasRunning, false);
  assert.equal(seat.starts().length, 4);
  assert.match(seat.starts().at(-1), new RegExp(`--resume ${SID} .*\\[OATS continued this session`));

  // A new program that dies is no restart, and the next one brings the agent back. It gets the turn that the
  // first one owed it, although the program that died said that no turn runs.
  writeFileSync(dies, "");
  seat.turn(true);
  const died = run(["restart", "seat", "--now"]);
  assert.deepEqual([died.exit, died.error.code, died.error.details.running], [1, "E_SESSION_START_FAILED", false]);
  assert.equal(seat.held(), false);
  rmSync(dies);
  assert.equal(ok("restart", "seat").resume.sessionId, SID);
  assert.match(seat.starts().at(-1), new RegExp(`--resume ${SID} .*\\[OATS continued this session`));
  assert.equal(seat.runs(), true);
});

test("a restart that cannot keep the conversation stops nothing", async (t) => {
  const { run, agent } = streamAgents(t);
  const seat = await agent("seat"), pid = seat.pid();
  const refused = (answer, code, details) => {
    assert.deepEqual([answer.exit, answer.ok, answer.error.code], [1, false, code], JSON.stringify(answer));
    for (const [key, value] of Object.entries(details)) assert.equal(answer.error.details[key], value, `${key}: ${JSON.stringify(answer.error)}`);
    assert.match(answer.error.message, /nothing was stopped/);
    assert.deepEqual([seat.pid(), seat.starts().length, seat.runs(), seat.held()], [pid, 1, true, false], code);
  };
  // No conversation, also with --now, which only takes the wait away.
  refused(run(["restart", "seat"]), "E_CONTINUE_UNAVAILABLE", { reason: "no-conversation", harness: "claude", running: true });
  refused(run(["restart", "seat", "--now"]), "E_CONTINUE_UNAVAILABLE", { running: true });

  seat.talked();
  // An agent's own turn would end the command before its start.
  const own = run(["restart", "seat"], { OATS_INSTANCE_HOME: seat.home });
  assert.deepEqual([own.exit, own.error.code, seat.pid()], [1, "E_RESTART_SELF", pid]);

  // Another command that works on the agent, each with the code that it has beside a start.
  for (const [verb, code] of [["retire", "E_INSTANCE_RETIRING"], ["start", "E_SESSION_START_BUSY"], ["stop", "E_LIFECYCLE_BUSY"], ["upgrade", "E_LIFECYCLE_BUSY"]]) {
    const claim = claimHomeFor(verb, "seat", seat.home);
    let beside; try { beside = run(["restart", "seat"]); } finally { releaseHomeClaim(claim); }
    assert.deepEqual([beside.exit, beside.error?.code, beside.error?.details.running, seat.pid(), seat.starts().length, seat.held()], [1, code, true, pid, 1, false], verb);
  }

  // A record that cannot be read has the code that a start gives it. A restart gives it to a missing one too.
  const record = join(seat.home, "instance.json"), kept = readFileSync(record, "utf8");
  writeFileSync(record, "{");
  const unread = [run(["start", "seat"]).error.code, run(["restart", "seat"]).error.code, run(["restart", "seat", "--empty"]).error.code];
  rmSync(record);
  unread.push(run(["restart", "seat"]).error.code);
  writeFileSync(record, kept);
  assert.deepEqual(unread, Array(4).fill("E_UNIDENTIFIED_INSTANCE_HOME"));

  // A turn that does not end in the time, and a program that does not say whether one runs.
  const inProcess = async (waitMs) => { try { await restartAgent(seat.home, { waitMs }); return { exit: 0 }; } catch (error) { return { exit: 1, ok: false, error }; } };
  seat.turn(true);
  const long = await inProcess(1_200);
  refused(long, "E_TURN_RUNNING", { turn: "running", running: true });
  assert.ok(long.error.details.waitedMs >= 1_200);
  seat.says("{");
  refused(await inProcess(60_000), "E_TURN_RUNNING", { turn: "unknown", running: true });
});

test("a restart waits for the end of the turn, keeps other restarts away meanwhile, and --now cuts the turn", async (t) => {
  const { fx, run, agent } = streamAgents(t);
  const seat = await agent("seat"), pid = seat.pid();
  seat.talked();
  seat.turn(true);
  const waiting = spawn(process.execPath, [CLI, "restart", "seat", "--json"], { cwd: fx.dep, env: fx.env });
  let said = "", answer = "";
  waiting.stderr.on("data", (chunk) => { said += chunk; });
  waiting.stdout.on("data", (chunk) => { answer += chunk; });
  const closed = new Promise((resolve) => waiting.once("close", resolve));
  for (const end = Date.now() + 60_000; !/waits for its end/.test(said);) { assert.ok(Date.now() < end && waiting.exitCode === null, said + answer); await sleep(50); }
  assert.equal(seat.held(), true, "no further turn starts meanwhile");

  const second = run(["restart", "seat", "--now"]);
  assert.deepEqual([second.exit, second.error.code, second.error.details.running], [1, "E_LIFECYCLE_BUSY", true]);
  assert.deepEqual([seat.pid(), seat.starts().length], [pid, 1]);

  seat.turn(false);
  assert.equal(await closed, 0, answer);
  const { restart } = JSON.parse(answer).result;
  assert.deepEqual([restart.wasRunning, restart.cut, restart.waitedMs > 0], [true, false, true]);
  assert.equal(seat.starts().length, 2);

  seat.turn(true);
  const cut = run(["restart", "seat", "--now"]);
  assert.deepEqual([cut.exit, cut.result.restart.cut, cut.result.restart.waitedMs], [0, true, 0], JSON.stringify(cut));
  assert.match(seat.starts().at(-1), new RegExp(`--resume ${SID} .*\\[OATS continued this session`), "the cut turn goes on");
});

test("a stop wins over a restart that is at work: the agent is not started again", async (t) => {
  const { ok, agent } = streamAgents(t);
  const seat = await agent("seat");
  seat.talked();
  for (const ends of [false, true]) {
    seat.turn(true);
    const before = seat.starts().length;
    let heard; const waits = new Promise((resolve) => { heard = resolve; });
    const restart = restartAgent(seat.home, { waitMs: 60_000, say: () => heard() }).then(() => null, (error) => error);
    await waits;
    ok("stop", "seat", "--no-recursive");
    // (The stream bridge says as it ends that no turn runs; a program that is killed says nothing more.)
    if (ends) seat.turn(false);
    const error = await restart;
    assert.deepEqual([error?.code, error?.details.running], ["E_SESSION_NOT_RUNNING", false], error?.message);
    assert.deepEqual([seat.runs(), seat.starts().length, seat.held()], [false, before, false], "the stop stays");
    // The look under the claim, for a stop that comes after the wait.
    assert.throws(() => restartInstanceSession(seat.home, { continue: true, holdsHome: true, mustRun: true }), { code: "E_SESSION_NOT_RUNNING" });
    ok("start", "seat", "--continue");
    for (const end = Date.now() + 60_000; seat.starts().length === before;) { assert.ok(Date.now() < end, "seat does not run"); await sleep(50); }
  }
});

test("a restart with --empty begins an empty conversation, with the same wait and the same lock", async (t) => {
  const { fx, run, ok, agent } = streamAgents(t);
  const seat = await agent("seat"), pid = seat.pid();
  const refusal = async (options) => { try { await restartAgent(seat.home, options); return null; } catch (error) { return error; } };
  const EMPTY = /^\d+ (?!.*--resume).*\[@TASK\.md\]$/;

  // The turn is waited for here too, and the refusal names the same command.
  seat.turn(true);
  const long = await refusal({ empty: true, waitMs: 1_200 });
  assert.deepEqual([long?.code, long?.details.turn, long?.details.running], ["E_TURN_RUNNING", "running", true]);
  assert.match(long.message, /restart seat --empty --now` cuts it/);
  assert.deepEqual([seat.pid(), seat.runs(), seat.held()], [pid, true, false]);

  // No other restart comes in until this one has its answer, also when its new program runs already.
  seat.turn(false);
  const first = spawn(process.execPath, [CLI, "restart", "seat", "--empty", "--json"], { cwd: fx.dep, env: fx.env });
  let answer = "";
  first.stdout.on("data", (chunk) => { answer += chunk; });
  const closed = new Promise((resolve) => first.once("close", resolve));
  for (const end = Date.now() + 60_000; seat.starts().length < 2;) { assert.ok(Date.now() < end && first.exitCode === null, answer); await sleep(50); }
  assert.equal((await refusal({ empty: true, now: true }))?.code, "E_LIFECYCLE_BUSY");
  assert.equal(await closed, 0, answer);
  const { result } = JSON.parse(answer);
  assert.deepEqual([result.instance, result.resume, result.restart.wasRunning, result.restart.cut], ["seat", undefined, true, false]);
  assert.equal(seat.starts().length, 2);
  assert.match(seat.starts().at(-1), EMPTY);
  assert.deepEqual([seat.runs(), seat.held()], [true, false]);

  // It leaves a conversation that is there, and --now cuts a turn.
  seat.talked();
  seat.turn(true);
  assert.equal(ok("restart", "seat", "--empty", "--now").restart.cut, true);
  assert.match(seat.starts().at(-1), EMPTY);
  ok("stop", "seat", "--no-recursive");
  assert.equal(ok("restart", "seat", "--empty").restart.wasRunning, false);
  assert.match(seat.starts().at(-1), EMPTY);
  assert.equal(seat.starts().length, 4);
});

test("a restart of an agent on a session provider is refused, and its session runs on; an empty one is not", async (t) => {
  const fx = providerDeployment(t);
  await fx.launch("seat-prov");
  const { error } = fx.cli(["restart", "seat-prov", "--json"]).json();
  assert.deepEqual([error?.code, error?.details?.reason], ["E_CONTINUE_UNAVAILABLE", "provider-unsupported"], JSON.stringify(error));
  assert.notEqual(error.details.running, false);
  const { result, error: refused } = fx.cli(["restart", "seat-prov", "--empty", "--now", "--json"]).json();
  assert.deepEqual([result?.instance, result?.resume, result?.restart.wasRunning], ["seat-prov", undefined, true], JSON.stringify(refused));
  assert.deepEqual(Object.keys(fx.verbs("launch").at(-1).request.input.sandbox).sort(), ["domains", "missing", "write"], "it is handed what a session restart hands over");
});
