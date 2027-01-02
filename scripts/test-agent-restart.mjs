#!/usr/bin/env node
// `aweb restart <agent>` with a built release
// (framework/docs/execution-targets.md, "Restart with the conversation"):
//
//   scripts/build-aweb-dev-pair.sh --version 0.0.0-dev.restart --out <new folder>
//   node scripts/test-agent-restart.mjs <new folder>/stage/aweb [--long]
//
// One organization's directory, and agents that the release's own framework
// starts in tmux, with a program that only waits in the place of Claude and
// writes down how it was started. The run shows what a stop and a start do
// today, a restart that keeps the conversation, one that waits for the end of
// a turn, those that refuse and stop nothing, and one that is asked for an
// empty conversation. `--long` adds a turn that does not end, which takes the
// whole two minutes.
//
// It asks no registry and no hosted service, and it ends all that it started.
import assert from "node:assert/strict";
import { setTimeout as sleep } from "node:timers/promises";
import { releaseAgents } from "./lib/release-agents.mjs";

const [given, long] = process.argv.slice(2);
assert.ok(given && (long === undefined || long === "--long"), "give the release's aweb: node scripts/test-agent-restart.mjs <folder>/stage/aweb [--long]");
const { say, begin, aweb, done, alive, agent, ends } = releaseAgents(given);

/** Asserts that a restart was refused with `code`, and that the same program runs on. */
function refused(run, it, pid, code) {
  assert.deepEqual([run.exit, run.answer?.ok, run.answer?.error?.code, run.answer?.error?.details?.running], [1, false, code, true], run.out + run.said);
  assert.deepEqual([it.pid(), alive(pid)], [pid, true], "nothing was stopped");
  say(`  exit 1, ${code}: "${run.answer.error.message}"`);
  say(`  the same program runs on (pid ${pid}), and nothing was started`);
}
const CONVERSATION = "aaaaaaaa-bbbb-cccc-dddd-000000000001";

let failed;
try {
  say(`release: ${(await done("version")).out.trim().split("\n")[0]}`);
  const lead = await agent("lead"), child = await agent("child", "--parent", "lead"), childPid = child.pid();
  lead.talks(CONVERSATION);
  lead.turn("turn-end");
  say(`lead runs, with a conversation; it started child (pid ${childPid})`);

  say("before: aweb stop lead --no-recursive, then aweb start lead");
  await done("stop", "lead", "--no-recursive");
  await done("start", "lead");
  assert.doesNotMatch(lead.starts().at(-1), /--resume/);
  say(`  the program starts with "${lead.starts().at(-1).replace(/^\d+ /, "")}": an empty conversation`);

  say("aweb restart lead");
  lead.turn("turn-end");
  let old = lead.pid(), at = Date.now();
  const kept = await done("restart", "lead", "--json");
  assert.equal(kept.answer.result.resume.sessionId, CONVERSATION);
  assert.ok(lead.starts().at(-1).includes(`--resume ${CONVERSATION}`), lead.starts().at(-1));
  assert.deepEqual([alive(old), alive(lead.pid()), child.pid(), alive(childPid)], [false, true, childPid, true]);
  say(`  exit 0 after ${((Date.now() - at) / 1000).toFixed(1)} s: ${JSON.stringify({ resume: kept.answer.result.resume, restart: kept.answer.result.restart })}`);
  say(`  the program starts with "--resume ${CONVERSATION}"; child runs on (pid ${childPid})`);

  say("aweb restart lead, while a turn of it runs that ends after 4 s");
  lead.turn("turn-start");
  old = lead.pid();
  const waiting = begin("restart", "lead", "--json");
  await sleep(4_000);
  assert.equal(alive(old), true, "the turn is not cut");
  lead.turn("turn-end");
  const waited = await waiting.ended;
  assert.equal(waited.exit, 0, waited.out + waited.said);
  assert.ok(waited.answer.result.restart.waitedMs > 0 && waited.answer.result.restart.cut === false);
  say(`  "${waited.said.trim().split("\n")[0]}"`);
  say(`  exit 0: ${JSON.stringify(waited.answer.result.restart)}`);

  say("aweb restart fresh, an agent with no conversation yet");
  const fresh = await agent("fresh"), freshPid = fresh.pid();
  fresh.turn("turn-end");
  refused(await aweb("restart", "fresh", "--json"), fresh, freshPid, "E_CONTINUE_UNAVAILABLE");
  assert.equal(fresh.starts().length, 1);

  say("aweb restart fresh --empty");
  const emptied = await done("restart", "fresh", "--empty", "--json");
  assert.deepEqual([emptied.answer.result.resume, emptied.answer.result.restart.wasRunning, alive(freshPid), alive(fresh.pid())], [undefined, true, false, true]);
  assert.doesNotMatch(fresh.starts().at(-1), /--resume/);
  say(`  exit 0: ${JSON.stringify(emptied.answer.result.restart)}; the program starts with "${fresh.starts().at(-1).replace(/^\d+ /, "")}"`);

  for (const [args, code] of [[["restart", "nobody", "--json"], "E_SESSION_UNKNOWN"], [["restart", "lead", "--model", "claude-test-2", "--json"], "E_BAD_ARGS"]]) {
    const wrong = await aweb(...args);
    say(`aweb ${args.join(" ")}: exit ${wrong.exit}, ${wrong.answer?.error?.code}`);
    assert.deepEqual([wrong.exit !== 0, wrong.answer?.error?.code], [true, code], wrong.out + wrong.said);
  }

  if (long) {
    say("aweb restart lead, while a turn of it runs that does not end");
    lead.turn("turn-start");
    old = lead.pid();
    at = Date.now();
    refused(await aweb("restart", "lead", "--json"), lead, old, "E_TURN_RUNNING");
    say(`  after ${((Date.now() - at) / 1000).toFixed(1)} s`);
    const now = await done("restart", "lead", "--now", "--json");
    assert.equal(now.answer.result.restart.cut, true);
    say(`aweb restart lead --now: exit 0: ${JSON.stringify(now.answer.result.restart)}`);
  }
} catch (error) {
  failed = error;
} finally {
  await ends();
}
if (failed) throw failed;
say("passed");
