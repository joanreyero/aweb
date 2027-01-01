import "../scripts/test-file-tmpdir.mjs";
// aweb.messaging's release (lib/seat-release.mjs): the end of an agent's address right after its session stopped,
// and, on a condition, the read of what is owed in its threads: before the stop, and directly before the end.
import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { SEAT_HOME, STEPS, artifactRefs, initialReceipt, withStep } from "../oats-package/capabilities/aweb-messaging/lib/receipt.mjs";
import { releaseSeat } from "../oats-package/capabilities/aweb-messaging/lib/seat-release.mjs";

const TEAM = "main:acme.example", CERTIFICATE = "0babb54a-1a31-4030-b9a5-ac90baad5ed7", WORKSPACE = "cf391a4b-db0d-4e44-a0b0-563e815ca0ca", MEMBER = "did:key:z6MkSeat";
const MAIN = fileURLToPath(new URL("../oats-package/capabilities/aweb-messaging/bin/aweb-messaging.mjs", import.meta.url));

/** A home whose seat is done up to the step `last`, and its receipt. */
function seat(t, last = "wake", team = {}) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "aweb-release-")));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const home = join(root, "dev-1");
  mkdirSync(join(home, SEAT_HOME), { recursive: true });
  let receipt = initialReceipt({ binding_id: "0b6f0f5e-6a0e-4c4b-9a52-2c3a4f1b7d10", instance_home: home, seat_home: join(home, SEAT_HOME), client: { path: "/pair/aweb" },
    team: { id: TEAM, name: "main", namespace: "acme.example", api_base: "https://aweb.example", ...team } });
  mkdirSync(artifactRefs(home).dir, { recursive: true });
  for (const step of STEPS.slice(0, STEPS.indexOf(last) + 1)) {
    const bytes = JSON.stringify(step === "connect" ? { status: "connected", team_id: TEAM, aweb_url: "https://aweb.example", workspace_id: WORKSPACE }
      : { admission: { team_id: TEAM, certificate_id: CERTIFICATE, member_did_key: MEMBER } });
    writeFileSync(artifactRefs(home).result(step), bytes);
    receipt = withStep(receipt, step, { state: "done", attempt_key: "k", intent: { path: "/i", sha256: "0" }, result: { path: artifactRefs(home).result(step), sha256: createHash("sha256").update(bytes).digest("hex") } });
  }
  return { home, receipt };
}
const ended = (more = {}) => ({ identity_deleted: true, alias_released: true, ...more, release: { effect: "retire_member", outcome: "confirmed", code: "retired_and_revoked", team_id: TEAM,
  subject: { did: MEMBER }, target: { workspace_id: WORKSPACE, certificate_id: CERTIFICATE } } });
/** The release in `phase` with the condition `not` (undefined: none) → its answer, and the client's commands. */
function release({ home, receipt }, phase, not, answer = () => ({ status: 0, json: ended() })) {
  const ran = [];
  const env = { OATS_INSTANCE_HOME: home, OATS_META: JSON.stringify(receipt), OATS_SETTINGS: JSON.stringify({ team_key_holder: true }), OATS_RELEASE_PHASE: phase,
    OATS_RELEASE_CONDITION: not ? JSON.stringify({ onlyIfNothingOwed: true, not }) : "" };
  const said = releaseSeat(env, (argv, { timeoutMs } = {}) => { ran.push(argv.slice(1)); assert.ok(timeoutMs === undefined || timeoutMs < 120_000, "a client runs for less than the kernel gives the hook"); return argv.includes("deregister") ? { status: 0, json: {} } : answer(argv); });
  return { said, ran };
}
const nots = (...kinds) => kinds.flatMap((kind) => ["--not", kind]);
const ends = (home, ...condition) => ["--identity-home", join(home, SEAT_HOME), "workspace", "delete", WORKSPACE, "--retire-member", "--expect-certificate", CERTIFICATE, "--key-holder", ...condition, "--json"];
const OWED = { answer: "owed", threads: [
  { conversation_id: "c-1", title: "An invented thread", owed: [{ kind: "message" }, { kind: "task", name: "an-invented-task" }] },
  { conversation_id: "c-2", title: "", owed: [{ kind: "agent", name: "dev-2" }] }] };
const WHAT = 'something is owed in its threads with the person: "An invented thread" (c-1): a message of the person waits, the Task an-invented-task is in progress; "(untitled)" (c-2): dev-2 runs for it';

test("with no condition the release is the whole end of the seat, and reads nothing", (t) => {
  const s = seat(t), { said, ran } = release(s, "end");
  assert.deepEqual([said, ran], [{ meta: { retired: true } }, [ends(s.home), ["wake", "deregister", "--home", s.home]]]);
});

test("the check reads what is owed without what the caller leaves out, and ends nothing", (t) => {
  const s = seat(t), read = ["--identity-home", join(s.home, SEAT_HOME), "thread", "owed", ...nots("task"), "--json"];
  const check = (status, json) => release(s, "check", ["task"], () => ({ status, json }));
  assert.deepEqual(check(0, { answer: "nothing_owed", threads: [] }), { said: {}, ran: [read] });
  assert.deepEqual(check(10, OWED).said, { refused: { kind: "owed", message: WHAT, details: { owed: OWED } } });
  const unknown = { answer: "not_known", not_known: [{ why: "the service gave no answer" }], threads: [] };
  assert.deepEqual(check(11, unknown).said, { refused: { kind: "not_known", message: "what is owed in its threads with the person is not known: the service gave no answer", details: { owed: unknown } } });
  // An answer that says neither is no answer: the hook fails, and the kernel stops nothing.
  for (const [status, json] of [[0, {}], [1, { error: { message: "no such command" } }], [10, null], [null, null]]) assert.throws(() => check(status, json), /what is owed in its threads could not be read/);
});

test("the end reads and ends in one command, without what the retire itself changed, and says what its last look found", (t) => {
  const s = seat(t), condition = ["--only-if-nothing-owed", ...nots("task", "agent", "thread")];
  const end = (status, json) => release(s, "end", ["task"], () => ({ status, json }));
  const made = (messages) => ({ made: true, messages });
  const quiet = end(0, ended({ last_look: made([]) }));
  assert.deepEqual([quiet.said, quiet.ran[0]], [{ meta: { retired: true, lastLook: { made: true, messages: [] } } }, ends(s.home, ...condition)]);
  const message = { conversation_id: "c-1", title: "An invented thread", message_id: "m-1", created_at: "2026-01-01T10:00:00.000Z" };
  assert.deepEqual(end(12, ended({ last_look: made([message]) })).said.meta.lastLook.messages, [{ conversationId: "c-1", title: "An invented thread", messageId: "m-1", createdAt: "2026-01-01T10:00:00.000Z" }]);
  assert.deepEqual(end(12, ended({ last_look: { made: false, why: "the service gave no answer" } })).said.meta, { retired: true, lastLook: { made: false, why: "the service gave no answer", messages: [] } });
  // Refused: nothing ended, so the agent can start again, and is woken as before.
  const refused = end(10, { owed: OWED, release: { outcome: "refused", code: "something_owed", nothing_ended: true } });
  assert.deepEqual([refused.said, refused.ran], [{ refused: { kind: "owed", message: WHAT, details: { owed: OWED } } }, [ends(s.home, ...condition)]]);
  assert.equal(end(11, { owed: { answer: "not_known", threads: [] }, release: { outcome: "refused", code: "owed_not_known", nothing_ended: true } }).said.refused.kind, "not_known");
  // So is every other failure of the client where it says for certain that nothing ended.
  const registry = { error: { message: "the registry gave no answer" }, release: { outcome: "refused", code: "certificate_binding_unavailable" } };
  assert.deepEqual(end(2, { ...registry, release: { ...registry.release, nothing_ended: true } }).said, { refused: { kind: "not_known", message: `its membership in ${TEAM} could not be ended now, and nothing was: the registry gave no answer` } });
  // An end that nobody confirmed is no refusal: the address may have ended, also where this run was refused.
  assert.deepEqual(end(2, registry).said.meta, { retired: false, reason: "seat_workspace_unsettled" });
  assert.deepEqual(end(1, { release: { outcome: "pending", code: "x" } }).said.meta, { retired: false, reason: "seat_workspace_unsettled" });
  assert.deepEqual(end(12, { ...ended(), identity_deleted: false }).said.meta.retired, false);
});

test("an end that the hook cannot ask for is refused, unless an earlier one may have come to the service", (t) => {
  const s = seat(t);
  writeFileSync(artifactRefs(s.home).result("admit"), "{}");
  const end = () => release(s, "end", []);
  const first = end();
  assert.deepEqual([first.ran, first.said.refused?.kind], [[], "not_known"], JSON.stringify(first));
  assert.match(first.said.refused.message, /^its membership could not be ended now, and nothing was: the admission's result in the home is not the one the receipt pins/);
  mkdirSync(join(s.home, SEAT_HOME, "retirements"));
  writeFileSync(join(s.home, SEAT_HOME, "retirements", `${WORKSPACE}.json.lock`), "");
  assert.equal(end().said.refused?.kind, "not_known", "a lock is no end that began");
  writeFileSync(join(s.home, SEAT_HOME, "retirements", `${WORKSPACE}.json`), "{}");
  assert.deepEqual(end().said.meta, { retired: false, reason: "seat_admission_unreadable" });
});

test("a retire with no condition says what the client's last look found, for an end that began with one", (t) => {
  const look = { made: true, messages: [{ conversation_id: "c-1", title: "An invented thread", message_id: "m-1", created_at: "2026-01-01T10:00:00.000Z" }] };
  const { said } = release(seat(t), "end", undefined, () => ({ status: 12, json: ended({ last_look: look }) }));
  assert.deepEqual([said.meta.retired, said.meta.lastLook.messages.map((m) => m.messageId)], [true, ["m-1"]]);
});

test("each seat that cannot be read right before its end is refused in the check, with its reason", (t) => {
  const refused = (s) => { const { said, ran } = release(s, "check", []); assert.deepEqual(ran, []); return [said.refused.kind, said.refused.message]; };
  assert.deepEqual(refused(seat(t, "wake", { admission: "hosted" })), ["unsupported", `it is in ${TEAM}, a team that aweb hosts: there its end is asked for and comes later, so nothing can be read directly before it`]);
  const NOT_READ = ["not_known", "what is owed in its threads with the person cannot be read: it is not connected to its team"];
  assert.deepEqual(refused(seat(t, "admit")), NOT_READ);
  const gone = seat(t);
  rmSync(join(gone.home, SEAT_HOME), { recursive: true });
  assert.deepEqual(refused(gone), NOT_READ);
  const unknown = { ...seat(t) };
  assert.throws(() => releaseSeat({ OATS_INSTANCE_HOME: unknown.home, OATS_META: JSON.stringify(unknown.receipt), OATS_RELEASE_PHASE: "check", OATS_RELEASE_CONDITION: JSON.stringify({ onlyIfNothingOwed: true, not: [], more: 1 }) }, () => assert.fail("nothing runs")), /not one that aweb\.messaging knows/);
});

test("a permanent agent keeps its address: its release leaves it to the retire hook, and takes no condition", (t) => {
  const { home } = seat(t), run = (condition) => {
    const r = spawnSync(process.execPath, [MAIN, "release"], { encoding: "utf8", cwd: home, env: { PATH: process.env.PATH, HOME: home, OATS_INSTANCE_HOME: home, OATS_META: "{}", OATS_SETTINGS: JSON.stringify({ permanent_run: "x" }), OATS_RELEASE_PHASE: "check", OATS_RELEASE_CONDITION: condition } });
    assert.equal(r.status, 0, r.stderr);
    return JSON.parse(r.stdout);
  };
  assert.deepEqual(run(""), { later: true });
  assert.deepEqual(run(JSON.stringify({ onlyIfNothingOwed: true, not: [] })), { refused: { kind: "unsupported", message: "it is a permanent agent: its address stays when its run ends, and mail waits there for the next one" } });
  assert.equal(existsSync(join(home, SEAT_HOME)), true);
});
