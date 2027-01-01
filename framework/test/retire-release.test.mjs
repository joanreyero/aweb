import "../scripts/test-file-tmpdir.mjs";
/** The release of a retire (lib/retire-release.mjs, docs/capabilities.md "The release hook"): what others reach
 *  the agent by ends right after its session stopped, before the retire copies or cleans up anything; a retire
 *  that is cut short after it is finished by the next one; and `retire --only-if-nothing-owed`, which retires
 *  nothing while something is owed, and starts again what it had stopped.
 *
 *  The agents run a stand-in for the stream bridge (helpers/stream-agents.mjs), in the fixture's own tmux
 *  server. Their messaging is a stand-in too: each of its hooks writes a line to `<agents root>/hooks.log`, and
 *  answers what the test wrote for it. */
import test from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { removalRecordPath } from "../lib/retire-removal.mjs";
import { waitUntil } from "./helpers/host-fixture.mjs";
import { SID, streamAgents } from "./helpers/stream-agents.mjs";
import { CLI } from "./helpers/v2-deployment.mjs";

/** A hook of the stand-in `id`. Its line: the event, the phase, the condition, whether the agent's program runs
 *  then, and whether the retire has a copy of its work. `says-<event>[-<phase>].json` is its answer. With
 *  `breaks` it leaves a pipe in the agent's work, which no retire can read. With `holds` it waits to be killed. */
const hook = (id) => `import { appendFileSync, existsSync, readFileSync, writeFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { basename, dirname, join } from "node:path";
const event = process.argv[2], { OATS_ROOT: root, OATS_INSTANCE: agent, OATS_INSTANCE_HOME: home, OATS_RELEASE_PHASE: phase, OATS_RELEASE_CONDITION: condition } = process.env;
const pid = Number(readFileSync(join(home, "starts.log"), "utf8").trim().split("\\n").at(-1).split(" ")[0]);
const runs = (() => { try { process.kill(pid, 0); return true; } catch { return false; } })();
appendFileSync(join(root, "hooks.log"), JSON.stringify({ hook: "${id} " + [event, phase].filter(Boolean).join(" "), agent, runs, copied: existsSync(join(dirname(home), ".oats-retirement", "recovery")), ...(condition ? { condition: JSON.parse(condition) } : {}) }) + "\\n");
if (phase !== "check" && existsSync(join(root, "breaks"))) execFileSync("mkfifo", [join(home, "work", "pipe")]);
if (phase !== "check" && existsSync(join(root, "holds"))) { writeFileSync(join(root, "held"), String(process.pid)); setInterval(() => {}, 1000); }
else {
  const says = join(root, "says-" + [event, phase].filter(Boolean).join("-") + ".json");
  console.log(existsSync(says) ? readFileSync(says, "utf8") : JSON.stringify(phase === "check" ? {} : { meta: { retired: true } }));
}
`;
const messaging = (id, events) => ({ [id]: { manifest: { hooks: Object.fromEntries(events.map((event) => [event, `hook.mjs ${event}`])) }, files: { "hook.mjs": hook(id) } } });
const OWED = { refused: { kind: "owed", message: 'something is owed in its threads with the person: "An invented thread" (c-1): a message of the person waits', details: { owed: { answer: "owed" } } } };
const LATE = { conversationId: "c-1", title: "An invented thread", messageId: "m-1", createdAt: "2026-01-01T10:00:00.000Z" };

function deployment(t, { events = ["release", "retire"] } = {}) {
  const agents = streamAgents(t, { capabilities: { ...messaging("test.mail", events), ...messaging("test.other", ["retire"]) } });
  const { fx, program } = agents, at = (name) => join(fx.root, name);
  return { ...agents, at,
    /** An agent with a conversation, and with work that a retire copies. */
    agent: async (name, ...more) => {
      const agent = await agents.agent(name, ...more);
      // (The stand-in, and never a harness of this computer: what runs is what its record names.)
      assert.equal(agent.record().launch.executable, program);
      agent.talked();
      mkdirSync(join(agent.home, "work"), { recursive: true });
      writeFileSync(join(agent.home, "work", "notes.txt"), "invented\n");
      return agent;
    },
    says: (what, answer) => writeFileSync(at(`says-${what}.json`), JSON.stringify(answer)),
    /** The hooks that ran since the last look, in order. */
    ran: () => { const log = at("hooks.log"), rows = existsSync(log) ? readFileSync(log, "utf8").trim().split("\n").map((line) => JSON.parse(line)) : []; rmSync(log, { force: true }); return rows; },
    /** `retire <name> <more>`, in words → { exit, said }. */
    words: async (...args) => {
      const child = spawn(process.execPath, [CLI, ...args], { cwd: fx.dep, env: fx.env }); let said = "";
      for (const stream of [child.stdout, child.stderr]) stream.on("data", (chunk) => { said += chunk; });
      return { exit: await new Promise((resolve) => child.once("close", resolve)), said };
    },
    row: (name) => agents.run(["status"]).agents.flatMap((a) => a.instances).find((i) => i.instance === name),
  };
}
const order = (rows) => rows.map(({ hook, runs, copied }) => [hook, runs ? "runs" : "stopped", copied ? "copied" : "no copy"]);

test("the address ends right after the stop, and the retire hook of that capability is not run", async (t) => {
  const { agent, ran, run } = deployment(t), seat = await agent("seat");
  const retired = run(["retire", "seat"]);
  assert.deepEqual([retired.exit, retired.removedDir, existsSync(seat.home)], [0, true, false], JSON.stringify(retired));
  const rows = ran();
  assert.deepEqual(order(rows), [["test.mail release end", "stopped", "no copy"], ["test.other retire", "stopped", "copied"]]);
  assert.ok(rows.every((row) => row.condition === undefined), "a plain retire reads nothing");
  assert.ok(retired.workRecovery.path, "its work was copied");
  assert.deepEqual([retired.lastLook, existsSync(removalRecordPath(seat.home))], [undefined, false]);
});

test("an agent whose messaging has no release keeps its order, and takes no condition", async (t) => {
  const { agent, ran, run } = deployment(t, { events: ["retire"] }), seat = await agent("seat");
  const refused = run(["retire", "seat", "--only-if-nothing-owed"]);
  assert.deepEqual([refused.exit, refused.error.code, seat.runs(), ran()], [1, "E_RETIRE_CONDITION", true, []]);
  assert.match(refused.error.message, /made by an earlier version, .*Nothing was stopped, run or removed\.$/);
  assert.equal(run(["retire", "seat"]).exit, 0);
  assert.deepEqual(order(ran()), [["test.other retire", "stopped", "copied"], ["test.mail retire", "stopped", "copied"]]);
});

test("a retire that fails after the release: status says it, no start takes the agent, and a second retire finishes it", async (t) => {
  const { agent, at, ran, row, run, words } = deployment(t), seat = await agent("seat");
  writeFileSync(at("breaks"), "");
  const failed = run(["retire", "seat"]);
  assert.deepEqual([failed.exit, failed.error.details.reached.phase, failed.error.details.reached.home], [1, "after-hooks", "kept"], JSON.stringify(failed));
  assert.match(failed.error.message, /Its address has ended, or may have, so it cannot be started: retire it again to finish \(`oats retire seat`\)/);
  assert.deepEqual(order(ran()), [["test.mail release end", "stopped", "no copy"]]);

  assert.deepEqual([row("seat").rollbackIncomplete.released, row("seat").rollbackIncomplete.reason], [true, "its removal did not finish, and its address has ended, or may have"]);
  assert.match((await words("status")).said, /seat .*retire seat/);
  for (const verb of ["start", "restart"]) {
    const start = run([verb, "seat"]);
    assert.deepEqual([start.exit, start.error.code, seat.runs()], [1, "E_INSTANCE_RETIRING", false], `${verb}: ${JSON.stringify(start)}`);
    assert.match(start.error.message, /retire seat/);
  }
  assert.equal(run(["session", "start", "--home", seat.home]).error.code, "E_INSTANCE_RETIRING");

  // The one that goes on and fails once more, in the hook of another capability, says the same.
  rmSync(join(seat.home, "work", "pipe"));
  const again = run(["retire", "seat"]);
  assert.deepEqual([again.exit, order(ran())], [1, [["test.other retire", "stopped", "copied"]]], "what ended is not ended again");
  assert.match(again.error.message, /Its address has ended, or may have, .*The retire hooks have run/);
  rmSync(join(seat.home, "work", "pipe"));
  rmSync(at("breaks"));
  const second = run(["retire", "seat"]);
  assert.deepEqual([second.exit, existsSync(seat.home), existsSync(removalRecordPath(seat.home))], [0, false, false], JSON.stringify(second));
  assert.deepEqual(order(ran()), [["test.other retire", "stopped", "copied"]]);
});

test("a retire killed in its release reads the same, and the second one runs the release again", async (t) => {
  const { fx, agent, at, ran, row, run } = deployment(t), seat = await agent("seat");
  writeFileSync(at("holds"), "");
  const first = spawn(process.execPath, [CLI, "retire", "seat", "--json"], { cwd: fx.dep, env: fx.env, stdio: "ignore" });
  const ended = new Promise((resolve) => first.once("close", resolve));
  await waitUntil(() => existsSync(at("held")) && readFileSync(at("held"), "utf8") !== "", "the release to run", 60_000);
  assert.equal(row("seat").rollbackIncomplete, undefined, "beside the retire that is at work, it is a retire at work");
  first.kill("SIGKILL");
  process.kill(Number(readFileSync(at("held"), "utf8")), "SIGKILL");
  await ended;
  rmSync(at("holds"));
  assert.equal(row("seat").rollbackIncomplete.released, true);
  assert.equal(run(["start", "seat"]).error.code, "E_INSTANCE_RETIRING");
  // With a condition too: what is owed by an agent that may be gone is for the release itself to say.
  const second = run(["retire", "seat", "--only-if-nothing-owed"]);
  assert.deepEqual([second.exit, existsSync(seat.home)], [0, false], JSON.stringify(second));
  assert.deepEqual(ran().map((r) => r.hook), ["test.mail release end", "test.mail release end", "test.other retire"]);
});

test("something is owed, or nobody can tell: nothing is stopped", async (t) => {
  const { agent, ran, run, says, words } = deployment(t), seat = await agent("seat"), child = await agent("child", "--parent", "seat");
  const pids = [seat.pid(), child.pid()];
  for (const [kind, exit, code] of [["owed", 10, "E_RETIRE_OWED"], ["not_known", 11, "E_RETIRE_NOT_KNOWN"], ["unsupported", 1, "E_RETIRE_CONDITION"]]) {
    says("release-check", { refused: { ...OWED.refused, kind } });
    const refused = run(["retire", "seat", "--only-if-nothing-owed", "--not", "task", "--not", "agent"]);
    assert.deepEqual([refused.exit, refused.error.code, refused.error.details.stopped], [exit, code, kind === "unsupported" ? undefined : false], JSON.stringify(refused));
    assert.deepEqual([refused.error.details.reached.phase, refused.error.details.owed], ["before-effects", { answer: "owed" }]);
    assert.deepEqual(ran().map(({ hook, runs, condition }) => [hook, runs, condition]), [["test.mail release check", true, { onlyIfNothingOwed: true, not: ["task", "agent"] }]]);
  }
  const said = await words("retire", "seat", "--only-if-nothing-owed");
  assert.deepEqual([said.exit, said.said], [1, `oats: seat is not retired: ${OWED.refused.message}. Nothing was stopped, run or removed.\n`]);
  assert.deepEqual([[seat.pid(), child.pid()], seat.runs(), child.runs()], [pids, true, true]);
});

test("something came while the agent stopped: nothing is ended, and the agent and its child run again, with their conversations", async (t) => {
  const { agent, ran, row, run, says } = deployment(t), seat = await agent("seat"), child = await agent("child", "--parent", "seat");
  const idle = await agent("idle", "--parent", "seat");
  assert.equal(run(["stop", "idle"]).exit, 0);
  child.turn(true);
  says("release-end", OWED);
  const refused = run(["retire", "seat", "--only-if-nothing-owed"]);
  assert.deepEqual([refused.exit, refused.error.code, refused.error.details.stopped, refused.error.details.startedAgain, refused.error.details.notStarted], [10, "E_RETIRE_OWED", false, ["seat", "child"], []], JSON.stringify(refused));
  assert.match(refused.error.message, /Its address was not ended and nothing was removed; its session has been stopped\. Started again, with their conversations: seat, child\.$/);
  assert.deepEqual(ran().map(({ hook, runs }) => [hook, runs]), [["test.mail release check", true], ["test.mail release end", false]]);
  assert.deepEqual([seat, child, idle].map((a) => [a.starts().length, a.runs()]), [[2, true], [2, true], [1, false]], "one that did not run is not started");
  assert.match(seat.starts().at(-1), new RegExp(`--resume ${SID} .*\\[\\]$`), "nothing of it was cut, so it gets no turn: what came starts one");
  assert.match(child.starts().at(-1), new RegExp(`--resume ${SID} .*\\[OATS continued this session`), "the cut turn goes on");
  assert.deepEqual([row("seat").rollbackIncomplete, existsSync(removalRecordPath(seat.home))], [undefined, false]);
});

test("an end that nobody confirmed stops the retire there, and when nothing ended, the next one starts again what the first one stopped", async (t) => {
  const { agent, ran, row, run, says, words } = deployment(t), seat = await agent("seat"), child = await agent("child", "--parent", "seat");
  const again = ["retire", "seat", "--only-if-nothing-owed", "--not", "task"];
  says("release-end", { meta: { retired: false, reason: "asked to" }, warning: "the service gave no \u001b[2Janswer" });
  const open = run(again);
  assert.deepEqual([open.exit, open.error.code, open.error.details.reached.home], [1, "E_LIFECYCLE_FAILED", "kept"], JSON.stringify(open));
  assert.match(open.error.message, /whether its address ended is not known \(the service gave no .*answer\)\. Its address has ended, or may have, .*`oats retire seat --only-if-nothing-owed --not 'task'`/);
  assert.deepEqual(ran().map((r) => r.hook), ["test.mail release check", "test.mail release end"], "no other hook ran");
  assert.deepEqual([seat.runs(), child.runs(), row("seat").rollbackIncomplete.released, existsSync(join(seat.home, ".oats-rollback-incomplete.json"))], [false, false, true, false]);
  assert.equal(run(["start", "seat"]).error.code, "E_INSTANCE_RETIRING");
  const said = await words(...again);
  assert.ok(said.exit === 1 && said.said.includes("gave no \\u{1b}[2Janswer") && !said.said.includes("\u001b"), said.said);

  // Now the capability can tell that nothing ended.
  says("release-end", OWED);
  const refused = run(again);
  assert.deepEqual([refused.exit, refused.error.details.stopped, refused.error.details.startedAgain], [10, false, ["seat", "child"]], JSON.stringify(refused));
  assert.deepEqual([seat.runs(), child.runs(), row("seat").rollbackIncomplete, existsSync(removalRecordPath(seat.home))], [true, true, undefined, false]);
  for (const a of [seat, child]) assert.match(a.starts().at(-1), new RegExp(`--resume ${SID} `));
});

test("a home that a plain retire left half removed is not said to start, and a title cannot write to the terminal", async (t) => {
  const { agent, run, says, words } = deployment(t), seat = await agent("seat");
  says("release-end", { meta: { retired: false, reason: "asked to" } });
  assert.equal(run(["retire", "seat"]).exit, 1);
  says("release-end", { refused: { ...OWED.refused, message: "\"a \u001b[2J\u0007title\" (c-1): a message of the person waits" } });
  const refused = await words("retire", "seat", "--only-if-nothing-owed");
  assert.deepEqual([refused.exit, seat.runs()], [10, false], refused.said);
  assert.match(refused.said, /"a \\u\{1b\}\[2J\\u\{7\}title" .*seat did not run before this command, and was not started\. It cannot start: an earlier retire of it did not finish, and `oats retire seat` finishes that\.\n$/);
});

test("what cannot be started again is named, with the command that starts it", async (t) => {
  const { agent, dies, run, says, words } = deployment(t), seat = await agent("seat"), child = await agent("child", "--parent", "seat");
  says("release-end", { refused: { ...OWED.refused, kind: "not_known" } });
  writeFileSync(dies, "");
  const refused = run(["retire", "seat", "--only-if-nothing-owed"]);
  assert.deepEqual([refused.exit, refused.error.code, refused.error.details.stopped, refused.error.details.startedAgain], [11, "E_RETIRE_NOT_KNOWN", true, []], JSON.stringify(refused));
  assert.deepEqual(refused.error.details.notStarted.map(({ instance, home, code }) => [instance, home, code]), [["seat", seat.home, "E_SESSION_START_FAILED"], ["child", child.home, "E_SESSION_START_FAILED"]]);
  assert.match(refused.error.message, /seat is stopped, and could not be started again \(.*\): `oats start seat` starts it\. child is stopped, and could not be started again \(.*\): `oats start child` starts it\.$/);
  // One that did not run before the command is not started by it, and the answer says so.
  rmSync(dies);
  const again = await words("retire", "seat", "--only-if-nothing-owed");
  assert.deepEqual([again.exit, seat.runs()], [11, false], again.said);
  assert.match(again.said, /seat did not run before this command, and was not started: `oats start seat` starts it\.\n$/);
  assert.equal(run(["start", "seat", "--continue"]).exit, 0);
});

test("a last look that found a message, or could not be made, is said, with an exit code of its own", async (t) => {
  const { agent, at, run, says, words } = deployment(t), looks = (lastLook) => says("release-end", { meta: { retired: true, lastLook } });
  const seats = await Promise.all(["nothing", "late", "unknown", "fails", "more"].map((name) => agent(name)));
  looks({ made: true, messages: [] });
  assert.deepEqual([run(["retire", "nothing", "--only-if-nothing-owed"]).exit, existsSync(seats[0].home)], [0, false]);
  looks({ made: true, messages: [LATE] });
  const late = await words("retire", "late", "--only-if-nothing-owed");
  assert.deepEqual([late.exit, existsSync(seats[1].home)], [12, false], late.said);
  assert.match(late.said, /^A message of the person came while the address ended, and no agent read it: thread "An invented thread" \(c-1\), message m-1, sent at 2026-01-01T10:00:00\.000Z\nRetired late/m);
  looks({ made: false, why: "the service gave no answer", messages: [] });
  const unknown = run(["retire", "unknown", "--only-if-nothing-owed"]);
  assert.deepEqual([unknown.exit, unknown.lastLook, existsSync(seats[2].home)], [12, { made: false, why: "the service gave no answer", messages: [] }, false]);
  // A retire that does not finish is an error whatever its look found, and the one that finishes it says it.
  looks({ made: true, messages: [LATE] });
  says("retire", { meta: { retired: false, reason: "asked to" } });
  const open = run(["retire", "fails", "--only-if-nothing-owed"]);
  assert.deepEqual([open.exit, open.lastLook.messages, existsSync(seats[3].home)], [1, [LATE], true]);
  rmSync(at("says-retire.json"));
  const plain = run(["retire", "fails"]);
  assert.deepEqual([plain.exit, plain.lastLook.messages, existsSync(seats[3].home)], [12, [LATE], false], JSON.stringify(plain));
  // So does one whose address ended, and whose release had more to do.
  says("release-end", { meta: { retired: false, reason: "asked to", lastLook: { made: true, messages: [LATE] } } });
  const more = run(["retire", "more", "--only-if-nothing-owed"]);
  assert.deepEqual([more.exit, more.lastLook.messages, more.rollbackIncomplete.length > 0], [1, [LATE], true], JSON.stringify(more));
  looks({ made: true, messages: [LATE] });
  assert.deepEqual([run(["retire", "more"]).exit, existsSync(seats[4].home)], [12, false]);
});
