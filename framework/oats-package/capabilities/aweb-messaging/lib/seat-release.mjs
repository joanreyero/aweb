// The release of an agent's seat: its address ends, so that its team's service takes no more mail for it.
// The kernel runs it right after the agent's session stopped, before the retire copies or cleans up
// anything (framework docs/capabilities.md, "The release hook"). What the end is, and every answer about it,
// is the retire's own (seat-retire.mjs).
//
// With a condition (OATS_RELEASE_CONDITION: `{ onlyIfNothingOwed: true, not: [kind] }`) it runs twice. The
// "check", while the agent still runs, reads what is owed in its threads with its person, and ends nothing.
// The "end" has the client read it again directly before the end, in one command, since the agent was stopped
// in between. Each refusal says that nothing was ended, and why. An end that may have come to the service and
// is not confirmed is no refusal: it answers as a retire that did not finish, with no `lastLook`.
import { existsSync, readdirSync, realpathSync } from "node:fs";
import { join } from "node:path";
import { runNative } from "./native.mjs";
import { refusalOf, refused } from "./owed-answer.mjs";
import { SEAT_HOME } from "./receipt.mjs";
import { retireSeat, retiringWith } from "./seat-retire.mjs";
import { EFFECT_TIMEOUT_MS } from "./seat-start.mjs";

/** What the second read leaves out beside what the caller left out. The retire has just stopped the agents
 *  that this one started, so what they say is the retire's own doing; and a Task says nothing of a message
 *  that came meanwhile. */
export const LEFT_OUT_AT_THE_END = Object.freeze(["agent", "thread", "task"]);
/** The condition the kernel gives → `{ not }`, or null for none. */
export function releaseCondition(env) {
  const given = env.OATS_RELEASE_CONDITION;
  if (!given) return null;
  const { onlyIfNothingOwed, not, ...more } = JSON.parse(given);
  if (onlyIfNothingOwed !== true || Object.keys(more).length || !Array.isArray(not)) throw new Error("the condition of this release is not one that aweb.messaging knows");
  return { not };
}

/** Why this seat cannot be released on a condition, as a refusal, or null. */
function cannotRead(receipt, home) {
  const name = (step) => receipt?.steps?.[step]?.state;
  if (receipt?.binding?.team?.admission === "hosted") {
    return refused("unsupported", `it is in ${receipt.binding.team.id}, a team that aweb hosts: there its end is asked for and comes later, so nothing can be read directly before it`);
  }
  if (name("connect") !== "done" || !existsSync(join(home, SEAT_HOME))) {
    return refused("not_known", "what is owed in its threads with the person cannot be read: it is not connected to its team");
  }
  return null;
}

/** Whether the client began an end of this seat before, which may have come to the service: it keeps a receipt
 *  of each one that it began, and of none that it refused (`aweb workspace delete`). */
function begun(home) {
  try { return readdirSync(join(home, SEAT_HOME, "retirements")).some((name) => name.endsWith(".json")); }
  catch (e) { return e.code !== "ENOENT"; }
}
/** The commands of the client that end something. */
const ENDS = ["delete", "remove-member", "leave"];
/** The end of the seat on the condition `not` → `{ meta }` with a `lastLook` once its membership has ended, a
 *  refusal when nothing was ended for certain, or `{ meta: { retired: false } }` with no `lastLook`. */
function endSeat(env, home, run, not) {
  let asked = begun(home);
  const answer = retireSeat(env, (argv, limits) => { asked ||= ENDS.some((word) => argv.includes(word)); return run(argv, limits); },
    { onlyIfNothingOwed: [...new Set([...not, ...LEFT_OUT_AT_THE_END])] });
  if (answer.refused || answer.meta.lastLook) return answer;
  if (answer.meta.retired) return { ...answer, meta: { ...answer.meta, lastLook: { made: false, why: "its membership had ended before this retire", messages: [] } } };
  return asked ? answer : refused("not_known", `its membership could not be ended now, and nothing was: ${(answer.warning ?? answer.meta.reason).replace(/^aweb\.messaging: /, "")}`);
}

/** The answer of the release hook for an ordinary agent's seat. */
export function releaseSeat(env, run = runNative) {
  const condition = releaseCondition(env);
  if (!condition) return retireSeat(env, run);
  const home = realpathSync(env.OATS_INSTANCE_HOME);
  let receipt;
  try { receipt = JSON.parse(env.OATS_META || "{}"); } catch { receipt = null; }
  const cannot = cannotRead(receipt, home);
  if (cannot) return cannot;
  if (env.OATS_RELEASE_PHASE !== "check") return endSeat(env, home, run, condition.not);
  const answer = run([retiringWith(env, receipt), "--identity-home", join(home, SEAT_HOME), "thread", "owed", ...condition.not.flatMap((kind) => ["--not", kind]), "--json"], { timeoutMs: EFFECT_TIMEOUT_MS });
  if (answer.status === 0 && answer.json?.answer === "nothing_owed") return {};
  const refusal = refusalOf(answer, answer.json?.answer ? answer.json : null);
  if (refusal) return refusal;
  throw new Error(`what is owed in its threads could not be read: ${answer.json?.error?.message ?? `aweb thread owed exited ${answer.status}`}`);
}
