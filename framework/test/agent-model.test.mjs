import "../scripts/test-file-tmpdir.mjs";
/** `oats model list` and `oats model set` (feature agent-model, lib/agent-model.mjs): the agent on another
 *  model with its conversation, or as it was. Claude is a stand-in: what it answers to the one request of the
 *  check is a file of the test. */
import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { spawn } from "node:child_process";
import { CLI } from "./helpers/v2-deployment.mjs";
import { providerDeployment } from "./helpers/session-provider-fixture.mjs";
import { SID, streamAgents } from "./helpers/stream-agents.mjs";
import { setModel } from "../lib/agent-model.mjs";
import { conversationTokens } from "../lib/model-check.mjs";

const OLD = "claude-old-1", NEW = "claude-new-1", SOUL = "claude-soul-1", SECRET = "invented-secret-value";
const good = (model = NEW, contextWindow = 1_000_000) => [{ type: "assistant", message: { content: [{ type: "text", text: "ok" }] } }, { type: "result", is_error: false, modelUsage: { [model]: { contextWindow } } }];
const bad = (error) => [{ type: "assistant", error, message: { content: [{ type: "text", text: `failed with ${SECRET}` }] } }, { type: "result", is_error: true, terminal_reason: "api_error", result: `failed with ${SECRET}` }];
const noTurn = (sid = SID) => new RegExp(`--resume ${sid} .*\\[\\]$`);

/** One agent, `seat`, on the setting `stream`, which names OLD, and the setting `new`, which names NEW. */
async function world(t) {
  const w = streamAgents(t, { setting: { model: OLD, default: true }, soul: { launch: { harness: "claude", model: SOUL } },
    asked: `d=$(dirname "$0"); echo "$PWD|\${OATS_INSTANCE_HOME-none}|\${ANTHROPIC_API_KEY-none}|\${EFFORT-none}|$*" >> "$d/asked.log"; echo "$ANTHROPIC_API_KEY" >&2\n[ -e "$d/silent" ] && exec sleep 600\ncat "$d/answer"; exit "$(cat "$d/exit")"` });
  const bin = dirname(w.program), silent = join(bin, "silent"), log = join(bin, "asked.log");
  const answers = (rows) => { writeFileSync(join(bin, "answer"), rows.map((row) => `${JSON.stringify(row)}\n`).join("")); writeFileSync(join(bin, "exit"), rows.at(-1).is_error ? "1" : "0"); };
  answers(good());
  w.setting("new", { harness: "claude", executable: w.program, model: NEW, args: ["--verbose", "--settings", "/settings/own.json"], env: { EFFORT: "high", ANTHROPIC_API_KEY: { fromEnv: "SEAT_KEY" } } });
  w.fx.env.SEAT_KEY = SECRET;
  const seat = await w.agent("seat");
  const asked = () => (existsSync(log) ? readFileSync(log, "utf8").trim().split("\n") : []);
  /** The command beside the test: a change in the test's own process holds the test until it ends. */
  const begin = (...args) => {
    const child = spawn(process.execPath, [CLI, ...args], { cwd: w.fx.dep, env: w.fx.env });
    let out = "", said = "";
    child.stdout.on("data", (chunk) => { out += chunk; });
    child.stderr.on("data", (chunk) => { said += chunk; });
    return { child, ended: new Promise((resolve) => child.once("close", (exit) => { let answer = null; try { answer = JSON.parse(out); } catch { /* it was killed */ } resolve({ exit, answer, out, said }); })) };
  };
  const inProcess = async (options) => { try { return await setModel(seat.home, { env: w.fx.env, ...options }); } catch (error) { return { error }; } };
  /** What the home records of its launch. */
  const launch = () => { const { model, command, launch: recipe, launchFrom, modelFrom } = seat.record(); return { model, command, recipe, launchFrom, modelFrom }; };
  return { ...w, seat, answers, silent, asked, begin, inProcess, launch };
}

test("a change of the model keeps the conversation, and the home records it when the new program has lived", async (t) => {
  const { run, ok, begin, seat, asked, setting, launch, program } = await world(t);
  setting("other", { harness: "codex", model: "gpt-1" });
  setting("plain", { harness: "claude", executable: program });
  seat.talked();

  const choices = [{ launchConfig: "stream", harness: "claude", model: OLD }, { launchConfig: "new", harness: "claude", model: NEW }];
  const byName = (rows) => rows.toSorted((a, b) => (a.launchConfig < b.launchConfig ? -1 : 1));
  const here = ok("model", "list"), its = ok("model", "list", "seat");
  assert.deepEqual([here.agent, here.now, here.soul, byName(here.choices)], [null, null, null, byName(choices)]);
  assert.deepEqual([its.agent, its.harness, its.now, its.soul?.model, byName(its.choices), its.warnings], ["seat", "claude", { model: OLD, launchConfig: "stream" }, SOUL, byName(choices), []]);

  // Until the new program has lived for its first seconds, the home records the launch that it had.
  const before = launch(), first = seat.pid();
  const change = begin("model", "set", "seat", "new", "--json");
  await seat.ran(2);
  assert.deepEqual(launch(), before);
  const { exit, answer: { result }, out, said } = await change.ended;
  assert.equal(exit, 0, out);
  assert.deepEqual([result.instance, result.changed, result.model, result.launchConfig, result.before], ["seat", true, NEW, "new", { model: OLD, launchConfig: "stream" }]);
  assert.deepEqual([result.resume.sessionId, result.restart.wasRunning, result.restart.cut, result.warnings], [SID, true, false, []]);
  assert.match(seat.starts().at(-1), new RegExp(`--model ${NEW}.*${noTurn().source}`));
  assert.deepEqual([seat.runs(), seat.held(), seat.pid() === first], [true, false, false]);
  const after = launch();
  assert.deepEqual([after.model, after.recipe.model, after.recipe.launchConfig, after.launchFrom], [NEW, NEW, "new", "flag"]);
  assert.match(after.command, new RegExp(NEW));

  // The one request ran as the new launch will, and not in the agent's home or as the agent.
  const [[folder, instance, key, effort, args], ...rest] = asked().map((line) => line.split("|"));
  assert.deepEqual([rest.length, instance, key, effort], [0, "none", SECRET, "high"]);
  assert.match(args, new RegExp(`^--verbose --settings /settings/own.json -p --safe-mode .*--no-session-persistence.*--model ${NEW} `));
  assert.equal(args.split("--settings").length, 2, "the launch's own --settings is the only one: another would take its place");
  assert.notEqual(folder, seat.home);
  assert.equal(existsSync(folder), false, "its folder is gone");
  assert.equal(`${out}${said}`.includes(SECRET), false);

  // It has that launch: nothing is asked, and nothing is stopped.
  const again = ok("model", "set", "seat", "new");
  assert.deepEqual([again.changed, again.model, again.running, seat.starts().length, asked().length], [false, NEW, true, 2, 1]);

  // A restart stays on it. One that was stopped is started, on what its soul names now.
  ok("restart", "seat");
  assert.match(seat.starts().at(-1), new RegExp(`--model ${NEW}`));
  ok("stop", "seat", "--no-recursive");
  const own = run(["model", "set", "seat", "--soul"]);
  assert.deepEqual([own.result?.model, own.result?.before.model, own.result?.restart.wasRunning], [SOUL, NEW, false], JSON.stringify(own));
  assert.match(seat.starts().at(-1), new RegExp(`--model ${SOUL}.*--resume ${SID}`));
  assert.equal(launch().launchFrom, "soul");
});

test("a model that Claude does not answer on, and a setting that is no choice, stop nothing", async (t) => {
  const { run, seat, answers, silent, asked, inProcess, setting, launch } = await world(t);
  setting("other", { harness: "codex", model: "gpt-1" });
  setting("plain", { harness: "claude" });
  const pid = seat.pid(), before = launch();
  const refused = ({ error, ...rest }, code, details = {}) => {
    assert.equal(error?.code, code, JSON.stringify(rest) + error?.message);
    for (const [key, value] of Object.entries({ model: OLD, launchConfig: "stream", running: true, ...details })) assert.equal(error.details[key], value, `${key}: ${JSON.stringify(error)}`);
    assert.match(error.message, /nothing was stopped/);
    assert.equal(JSON.stringify([error, error.message, rest]).includes(SECRET), false);
    assert.deepEqual([seat.pid(), seat.starts().length, seat.runs(), seat.held(), launch()], [pid, 1, true, false, before], code);
  };
  refused(run(["model", "set", "seat", "none-such"]), "E_LAUNCH_CONFIG_UNKNOWN");
  refused(run(["model", "set", "seat", "plain"]), "E_LAUNCH_CONFIG_UNKNOWN");
  refused(run(["model", "set", "seat", "other"]), "E_LAUNCH_CONFIG_MISMATCH");
  refused(await inProcess({ launchConfig: "new" }), "E_CONTINUE_UNAVAILABLE", { reason: "no-conversation" });
  assert.equal(asked().length, 0, "Claude is asked when the rest is right");

  seat.talked();
  answers(bad("model_not_found"));
  refused(run(["model", "set", "seat", "new"]), "E_MODEL_UNKNOWN");
  answers(bad("rate_limit"));
  refused(run(["model", "set", "seat", "new"]), "E_MODEL_UNCHECKED", { reason: "rate_limit" });
  answers(bad(`No: ${SECRET}`));
  refused(await inProcess({ launchConfig: "new" }), "E_MODEL_UNCHECKED", { reason: "error" });
  answers([{ type: "system" }]);
  refused(await inProcess({ launchConfig: "new" }), "E_MODEL_UNCHECKED", { reason: "error" });
  writeFileSync(silent, "");
  refused(await inProcess({ launchConfig: "new", checkMs: 500 }), "E_MODEL_UNCHECKED", { reason: "no-answer" });
  rmSync(silent);
  answers(good());

  // An agent's own turn would end the command before its start.
  const own = run(["model", "set", "seat", "new"], { OATS_INSTANCE_HOME: seat.home });
  assert.deepEqual([own.exit, own.error.code, seat.pid()], [1, "E_RESTART_SELF", pid]);
  for (const args of [["set", "seat"], ["set", "seat", "new", "--soul"], ["set"], ["seat"]]) assert.equal(run(["model", ...args]).error.code, "E_USAGE", args.join(" "));

  // A turn that does not end, and a setting that was changed while it was waited for.
  seat.turn(true);
  refused(await inProcess({ launchConfig: "new", waitMs: 700 }), "E_TURN_RUNNING", { turn: "running" });
  const changed = await inProcess({ launchConfig: "new", say: (line) => { if (/waits for its end/.test(line)) { setting("new", { harness: "claude", model: "claude-else-1" }); seat.turn(false); } } });
  refused(changed, "E_MODEL_UNCHECKED", { reason: "setting-changed" });

  // Claude alone can be asked.
  const record = seat.record();
  writeFileSync(join(seat.home, "instance.json"), JSON.stringify({ ...record, harness: "codex", launch: { ...record.launch, harness: "codex" } }));
  const { error } = await inProcess({ launchConfig: "stream" });
  assert.deepEqual([error.code, error.details.reason, seat.pid(), seat.runs()], ["E_MODEL_UNCHECKED", "harness", pid, true]);
  writeFileSync(join(seat.home, "instance.json"), JSON.stringify(record));
});

test("a stop or a start that comes while Claude is asked wins over the change", async (t) => {
  const { ok, seat, asked, inProcess, launch } = await world(t);
  seat.talked();
  const before = launch();
  /** The change, with `meanwhile` done once the change has begun and before Claude is asked. */
  const change = (meanwhile, more = {}) => inProcess({ launchConfig: "new", ...more, say: (line) => { if (/asked for one word/.test(line)) meanwhile(); } });
  for (const now of [false, true]) {
    const starts = seat.starts().length;
    const { error } = await change(() => ok("stop", "seat", "--no-recursive"), { now });
    assert.deepEqual([error?.code, error?.details.running, error?.details.model], ["E_SESSION_NOT_RUNNING", false, OLD], error?.message);
    assert.deepEqual([seat.runs(), seat.starts().length, seat.held(), launch()], [false, starts, false, before], "the stop stays");
    if (now) break;
    ok("start", "seat", "--continue");
    await seat.ran(starts + 1);
  }
  // It is stopped now, and somebody starts it: that program runs on, on the model that it had.
  const starts = seat.starts().length;
  const { error } = await change(() => ok("start", "seat", "--continue"));
  await seat.ran(starts + 1);
  assert.deepEqual([error?.code, error?.details.running, seat.runs(), seat.starts().length, seat.held(), launch().model], ["E_SESSION_RUNNING", true, true, starts + 1, false, OLD], error?.message);
  assert.equal(asked().length, 3);
});

test("the account of the check is the agent's, and not that of who gives the command", async (t) => {
  const { run, seat, asked, setting, program } = await world(t);
  setting("bare", { harness: "claude", executable: program, model: NEW });
  seat.talked();
  const answer = run(["model", "set", "seat", "bare"], { ANTHROPIC_API_KEY: "the-callers-own" });
  assert.equal(answer.ok, true, JSON.stringify(answer));
  assert.equal(asked()[0].split("|")[2], "none");
});

test("an agent whose new program ends comes back on the model that it had, with its conversation", async (t) => {
  const { fx, ok, begin, seat, dies, inProcess, launch } = await world(t);
  const settleMs = 2_500, change = (more = {}) => inProcess({ launchConfig: "new", settleMs, ...more });
  seat.talked();
  const before = launch(), old = new RegExp(`--model ${OLD}.*${noTurn().source}`);
  writeFileSync(dies, NEW);

  const back = await change();
  assert.equal(back.error?.code, "E_MODEL_START_FAILED", JSON.stringify(back));
  assert.deepEqual(back.error.details, { model: OLD, launchConfig: "stream", failed: { model: NEW, launchConfig: "new", code: "E_SESSION_START_FAILED" }, running: true });
  assert.match(back.error.message, /it runs again on claude-old-1, with its conversation/);
  assert.deepEqual([seat.starts().length, seat.runs(), seat.held(), launch()], [3, true, false, before]);
  assert.match(seat.starts()[1], new RegExp(`--model ${NEW}.*--resume ${SID}`));
  assert.match(seat.starts().at(-1), old);

  // The caller chose an empty conversation for the new model, and there is none: the old one goes on, also when
  // the new program left a conversation of its own.
  const other = "bbbbbbbb-bbbb-cccc-dddd-ffffffffffff";
  const empty = begin("model", "set", "seat", "new", "--empty", "--json");
  await seat.ran(4);
  const left = seat.talked([], other);
  assert.equal((await empty.ended).answer.error?.code, "E_MODEL_START_FAILED");
  rmSync(left);
  assert.deepEqual([seat.starts().length, seat.runs(), launch()], [5, true, before]);
  assert.match(seat.starts()[3], /^\d+ (?!.*--resume).*\[@TASK\.md\]$/);
  assert.match(seat.starts().at(-1), old);

  // One that did not run stays stopped.
  ok("stop", "seat", "--no-recursive");
  const stopped = await change();
  assert.deepEqual([stopped.error?.code, stopped.error?.details.running, stopped.error?.details.model], ["E_MODEL_START_FAILED", false, OLD], stopped.error?.message);
  assert.match(stopped.error.message, /it is still stopped, on claude-old-1/);
  assert.deepEqual([seat.starts().length, launch()], [6, before]);
  ok("start", "seat", "--continue");
  await seat.ran(7);

  // Neither program starts: the agent is stopped, on the model that it had, and says so.
  writeFileSync(dies, "");
  const neither = await change();
  assert.deepEqual([neither.error?.code, neither.error?.details.running, neither.error?.details.model], ["E_SESSION_START_FAILED", false, OLD], neither.error?.message);
  assert.deepEqual([seat.starts().length, seat.runs(), launch()], [9, false, before]);
  // What it cannot come back on is not left: its references have to be those of its own start.
  rmSync(dies);
  ok("restart", "seat");
  const { launch: recipe } = seat.record();
  writeFileSync(join(seat.home, "instance.json"), JSON.stringify({ ...seat.record(), launch: { ...recipe, executable: join(fx.base, "gone") } }));
  const gone = await change();
  assert.deepEqual([gone.error?.code, gone.error?.details.running, seat.starts().length], ["E_LAUNCH_EXECUTABLE", true, 10], gone.error?.message);
});

test("a change that is killed in its last seconds leaves the model that the home had, and can be made again", async (t) => {
  const { ok, begin, seat, launch, asked } = await world(t);
  seat.talked();
  const before = launch(), { startId } = seat.record();
  const change = begin("model", "set", "seat", "new");
  await seat.ran(2);
  for (const end = Date.now() + 20_000; seat.record().startId === startId;) assert.ok(Date.now() < end && change.child.exitCode === null, "the start is recorded");
  change.child.kill("SIGKILL");
  await change.ended;
  assert.deepEqual([launch(), seat.runs(), seat.held()], [before, true, true]);
  rmSync(join(seat.home, ".oats", "live", "hold.json")); // (or two minutes later)

  // The program that runs is on the new model, so the old one is a change.
  assert.equal(ok("model", "set", "seat", "stream").changed, true);
  assert.deepEqual([seat.starts().length, asked().length, launch().model], [3, 2, OLD]);
  assert.match(seat.starts().at(-1), new RegExp(`--model ${OLD}`));

  // Killed earlier, before the start was recorded: the next command takes the start over, and not its launch.
  const pending = join(seat.home, ".oats-start-pending.json"), receipt = JSON.parse(readFileSync(pending, "utf8"));
  writeFileSync(pending, JSON.stringify({ ...receipt, id: "taken-over", model: NEW, trial: true }));
  const taken = ok("start", "seat");
  assert.deepEqual([taken.reused, seat.record().startId, launch().model, seat.starts().length], ["adopted", "taken-over", OLD, 3]);
});

test("a conversation that is larger than the new model's context goes on, and the answer says that it gets a summary", async (t) => {
  const { fx, seat, answers, inProcess } = await world(t);
  const answered = (tokens, more = {}) => ({ type: "assistant", message: { role: "assistant", usage: { input_tokens: 5, cache_read_input_tokens: tokens - 10, output_tokens: 5 } }, ...more });
  answers(good(NEW, 200_000));
  seat.talked([answered(537_000), { type: "user", message: { role: "user", content: "and now?" } }]);
  const large = await inProcess({ launchConfig: "new", settleMs: 500 });
  assert.equal(large.changed, true, large.error?.message);
  assert.deepEqual(large.warnings.map((line) => /about 537000 tokens.* takes 200000: Claude makes a summary/.test(line)), [true]);
  assert.match(seat.starts().at(-1), noTurn());

  const file = join(fx.base, "rows.jsonl"), tokens = (...rows) => { writeFileSync(file, rows.map((row) => (typeof row === "string" ? row : JSON.stringify(row))).join("\n")); return conversationTokens(file); };
  assert.equal(tokens(answered(100), answered(900, { isSidechain: true }), answered(0, { isApiErrorMessage: true }), "{"), 100);
  assert.equal(tokens(answered(100), { type: "system", subtype: "compact_boundary" }), null, "a summary has replaced it");
  assert.equal(tokens({ type: "user" }), null);
  assert.equal(conversationTokens(join(fx.base, "none-such")), null);
});

test("the model of an agent on a session provider is not changed, and its session runs on", async (t) => {
  const fx = providerDeployment(t);
  await fx.launch("seat-prov");
  const { error } = fx.cli(["model", "set", "seat-prov", "any", "--json"]).json();
  assert.deepEqual([error?.code, error?.details?.reason], ["E_MODEL_UNCHECKED", "harness"], JSON.stringify(error));
  assert.notEqual(error.details.running, false);
});
