import "../scripts/test-file-tmpdir.mjs";
// aweb.messaging's lines of the coordinators' channel (lib/coordinator-lines.mjs): when the bridge asks the
// seat's client for them, and what it keeps of the answer. The bridge itself, with the lines at the top of its
// turns, is in aweb-messaging-stream-bridge.test.mjs.
import test from "node:test";
import assert from "node:assert/strict";
import { appendFileSync, mkdtempSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { CoordinatorLines, LINES_REST_MS } from "../oats-package/capabilities/aweb-messaging/lib/coordinator-lines.mjs";

const RETRY = [5_000, 60_000];
const QUESTION = { at: "2026-12-27T21:40:00Z", agent: "planner-2", kind: "question", text: "Is it up?" };
const UPDATE = { ...QUESTION, kind: "update", text: "It is up" };

/** The lines of one bridge with a client that the test answers for: `runs` are its runs, each with its `answer`. */
function channel(t, more = {}) {
  const dir = realpathSync(mkdtempSync(join(tmpdir(), "coordinator-lines-")));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const watch = join(dir, "lines.jsonl"), runs = [], said = [], clock = { now: 0 };
  const ends = (end) => async (result) => { end(result); await new Promise(setImmediate); };
  const run = (args) => new Promise((resolve, reject) => runs.push({ args, answer: ends(resolve), rejects: ends(reject) }));
  const lines = new CoordinatorLines({ on: true, run, say: (text) => said.push(text), now: () => clock.now, retryMs: RETRY, ...more });
  const has = (list, mark) => ({ ok: true, diagnostic: "", stdout: JSON.stringify({ lines: list, text: list.map((line) => line.text).join("\n"), older: 0, rest: "", questions: list.filter((line) => line.kind === "question").length, unreadable: 0, mark, watch }) });
  /** The next run, which must have started, gets this answer. */
  const answered = (list, mark = list.length ? "m1" : "") => runs.at(-1).answer(has(list, mark));
  return { lines, runs, said, clock, has, answered, post: () => appendFileSync(watch, "{}\n") };
}
/** One whose first two runs found no line: from here only something new makes a run. */
async function rested(t) {
  const c = channel(t);
  for (let i = 0; i < 2; i++) { assert.ok(c.lines.read()); await c.answered([]); }
  assert.equal(c.lines.read(), null, "nothing changed: no run");
  c.runs.length = 0;
  return c;
}

test("the client runs only when it can say something new: the file changed, a turn had the lines, or a turn ended while they wait", async (t) => {
  const { lines, runs, answered, post } = await rested(t);
  lines.ended();
  assert.equal(lines.read(), null, "a turn that ended with no line there changes nothing");
  post();
  const run = lines.read();
  assert.equal(lines.read(), run, "one run at a time");
  await answered([UPDATE]);
  assert.equal(lines.take().text, "It is up");
  assert.equal(lines.read(), null, "the lines wait for the next turn");
  lines.ended();
  assert.ok(lines.read(), "the agent can have read them by a command in that turn");
  await answered([UPDATE]);
  lines.given(lines.take());
  assert.deepEqual(runs.map(({ args }) => args.slice(3)), [[], [], ["--given", "m1"]]);
  assert.equal(lines.take(), null, "no other turn has them");
  await answered([]);
  assert.equal(lines.read(), null);
});

test("an agent that may not post makes no run", (t) => {
  const { lines, runs } = channel(t, { on: false });
  assert.equal(lines.read(), null);
  lines.ended();
  assert.deepEqual([lines.take(), lines.asks(), runs.length], [null, false, 0]);
});

test("a run that began before a turn had its lines does not bring them back: the next run hands the mark over", async (t) => {
  const { lines, runs, answered, post } = await rested(t);
  post();
  lines.read();
  await answered([UPDATE]);
  const had = lines.take();
  post();
  lines.read();
  lines.given(had);
  await answered([UPDATE, QUESTION], "m2");
  assert.deepEqual([lines.take(), lines.asks()], [null, false]);
  lines.read();
  assert.deepEqual(runs.at(-1).args.slice(3), ["--given", "m1"]);
  await answered([QUESTION], "m2");
  assert.deepEqual([lines.take().text, lines.asks()], ["Is it up?", true]);
});

test("a question starts one turn at most, and a new one starts another", async (t) => {
  const { lines, answered, post } = await rested(t);
  post();
  lines.read();
  await answered([QUESTION]);
  assert.equal(lines.asks(), true);
  lines.woke();
  lines.ended();
  lines.read();
  await answered([QUESTION]);
  assert.equal(lines.asks(), false, "its turn ended in an error: it waits for the next turn");
  assert.ok(lines.take());
  post();
  lines.read();
  await answered([QUESTION, { ...QUESTION, agent: "planner-3" }]);
  assert.equal(lines.asks(), true);
});

test("lines wait for the next turn until 55 minutes passed since the last one ended, or since the start, and then have one of their own", async (t) => {
  const { lines, clock, answered, post } = await rested(t);
  assert.equal(LINES_REST_MS, 55 * 60_000);
  clock.now = LINES_REST_MS;
  assert.equal(lines.rested(), false, "no line");
  post();
  lines.read();
  await answered([UPDATE]);
  clock.now += LINES_REST_MS - 1;
  assert.equal(lines.rested(), false, "it looked at 55 minutes, and looks again 55 minutes later");
  clock.now += 1;
  assert.deepEqual([lines.rested(), lines.rested()], [true, false], "one turn, also when it never comes");
  clock.now += 600_000;
  lines.ended();
  clock.now += LINES_REST_MS - 1;
  lines.ended(true);
  assert.equal(lines.rested(), false, "a turn that the bridge gave ended, with a result or not: the time begins again, and not at one of Claude's own");
  clock.now += 1;
  assert.equal(lines.rested(), true);
});

test("a channel that cannot be read when the 55 minutes are over puts its lines off only until it can be read", async (t) => {
  const { lines, runs, clock, answered, post } = await rested(t);
  post();
  clock.now = LINES_REST_MS;
  lines.read();
  await runs.at(-1).answer({ ok: false, stdout: "", diagnostic: "no answer in 60 s" });
  assert.equal(lines.rested(), false);
  clock.now += RETRY[0];
  lines.read();
  await answered([UPDATE]);
  assert.equal(lines.rested(), true);
});

test("many lines over a day start one turn in 55 minutes at most, and each line has its turn within 55 minutes; a restart starts none before its first 55", async (t) => {
  const MINUTE = 60_000, DAY = 24 * 60 * MINUTE, RESTART = 710 * MINUTE;
  let c = await rested(t), unread = [], start = 0;
  const turns = [];
  for (let time = 0; time < DAY; time += 5_000) {
    if (time === RESTART) { assert.ok(unread.length, "lines wait"); c = channel(t); start = time; }
    if (time % (7 * MINUTE) === 0) { unread.push(time); c.post(); }
    c.clock.now = time - start;
    if (c.lines.read()) await c.answered(unread.map((when) => ({ ...UPDATE, text: String(when) })));
    if (!c.lines.rested()) continue;
    turns.push({ time, waited: time - unread[0] });
    c.lines.given(c.lines.take());
    unread = [];
    await c.answered(unread);
    c.lines.ended();
  }
  for (const [i, { time, waited }] of turns.entries()) {
    const before = turns[i - 1]?.time ?? 0, restarted = before < RESTART && time >= RESTART;
    assert.ok(time - (restarted ? RESTART : before) >= LINES_REST_MS, `${before}, ${time}`);
    assert.ok(waited <= (restarted ? 2 : 1) * LINES_REST_MS, `${time}: ${waited}`);
  }
  // 12 before the restart, and 13 after it.
  assert.equal(turns.length, 25);
});

test("a run that fails is tried again after a time that grows, its fault is said one time, and the mark is not lost", async (t) => {
  const { lines, runs, said, clock, has, answered, post } = await rested(t);
  post();
  lines.read();
  await answered([UPDATE]);
  lines.given(lines.take());
  const refused = { ok: false, code: 2, diagnostic: "", stdout: JSON.stringify({ error: { code: "definition_invalid", message: "aweb-org.yaml is not valid\n(1 problem)" } }) };
  await runs.at(-1).answer(refused);
  for (const wait of [5_000, 60_000, 60_000]) {
    clock.now += wait - 1;
    assert.equal(lines.read(), null, `not before ${wait} ms`);
    clock.now += 1;
    assert.ok(lines.read());
    assert.deepEqual(runs.at(-1).args.slice(3), ["--given", "m1"]);
    await runs.at(-1).answer(refused);
  }
  const words = (why) => `the coordinators' channel could not be read: ${why}; turns go on without its new lines`;
  assert.deepEqual(said, [words("aweb-org.yaml is not valid (1 problem)")]);
  // Any answer that is not the client's is a fault too.
  for (const [result, why] of [[{ ok: true, stdout: "", diagnostic: "" }, "the client's answer is not one"], [{ ...has([], ""), stdout: "null" }, null], [has([UPDATE], "m\0"), null], [{ ok: true, stdout: '{"lines":[]}', diagnostic: "" }, null], [{ ok: false, stdout: "", diagnostic: "no answer in 60 s" }, "no answer in 60 s"]]) {
    clock.now += 60_000;
    lines.read();
    await runs.at(-1).answer(result);
    if (why) assert.equal(said.at(-1), words(why));
  }
  assert.equal(said.length, 3);
  clock.now += 60_000;
  lines.read();
  await answered([]);
  assert.equal(lines.read(), null, "it works again");
});

test("a client that cannot be started is a run that failed: it is said, and a later run has the lines", async (t) => {
  const { lines, runs, said, clock, answered } = channel(t);
  const run = lines.read();
  await runs.at(-1).rejects(new Error("spawn ETXTBSY"));
  await run;
  assert.deepEqual(said, ["the coordinators' channel could not be read: spawn ETXTBSY; turns go on without its new lines"]);
  clock.now += RETRY[0];
  assert.ok(lines.read());
  await answered([UPDATE]);
  assert.equal(lines.take().text, "It is up");
});

test("lines that the client could not read make nothing for a turn alone, and are counted with the next one", async (t) => {
  const { lines, runs, has, post } = await rested(t);
  const unreadable = (list) => { const { stdout, ...rest } = has(list, "m1"); return { ...rest, stdout: JSON.stringify({ ...JSON.parse(stdout), unreadable: 2 }) }; };
  for (const [list, taken] of [[[], undefined], [[UPDATE], 2]]) {
    post();
    lines.read();
    await runs.at(-1).answer(unreadable(list));
    assert.equal(lines.take()?.unreadable, taken);
  }
});
