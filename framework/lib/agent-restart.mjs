/** lib/agent-restart.mjs — one agent's program started again, with its conversation (feature agent-restart;
 *  docs/execution-targets.md "Restart with the conversation"): `oats restart <instance>`.
 *
 *  The rule: the conversation goes on, or nothing is stopped. So the conversation is looked up before
 *  anything else, and once more under the lock that the stop and the start share (core.mjs
 *  restartInstanceSession with `continue`). There is no fall back to an empty conversation: `empty` is
 *  the caller's own choice of one, with the same wait and the same lock, and it looks up nothing.
 *
 *  A turn that runs is waited for, two minutes at most: the home's hold (renewal-record.mjs) keeps the
 *  agent's next turn back meanwhile, and keeps any other restart away until this one has its answer.
 *  `now` cuts the turn. */
import { readFileSync } from "node:fs";
import { basename, join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { continuedConversation, inspectInstanceSession, restartInstanceSession } from "./core.mjs";
import { lifecycleBusy, oatsError } from "./errors.mjs";
import { clientCommand } from "./framework-pair.mjs";
import { doing } from "./quiet-restart.mjs";
import { hold, holdOn, HOLD_MS, release } from "./renewal-record.mjs";
import { instanceSessionTarget, providerHomeOf } from "./session-inspect.mjs";

/** How long a restart waits for the end of the agent's turn. */
export const TURN_WAIT_MS = HOLD_MS;
/** How long the new program must live before the restart is a restart. */
const SETTLE_MS = 5_000;
const LOOK_MS = 500;

const runs = (home, io) => { try { return inspectInstanceSession(home, { io }).running; } catch { return null; } };

/** Waits until no turn of the agent runs → how long, in ms. The hold is written before the turn is read, and
 *  the program that runs the agent does the two the other way round, so no turn starts unseen. */
async function turnEnded(home, meta, { waitMs, say, again }) {
  const begun = Date.now();
  for (let said = false; ; said = true) {
    holdOn(home);
    const { turn } = doing(home, meta, Date.now());
    const waitedMs = Date.now() - begun;
    if (turn === false) return waitedMs;
    const now = `\`${again} --now\` cuts it`;
    if (turn === null) throw Object.assign(oatsError("E_TURN_RUNNING", `whether a turn of ${meta.instance} runs cannot be told; nothing was stopped. If one runs, ${now}`), { details: { turn: "unknown", waitedMs } });
    if (waitedMs >= waitMs) throw Object.assign(oatsError("E_TURN_RUNNING", `a turn of ${meta.instance} still runs after ${Math.round(waitedMs / 1000)} s; nothing was stopped. ${now}`), { details: { turn: "running", waitedMs } });
    if (!said) say?.(`a turn of ${meta.instance} runs: the restart waits for its end, ${Math.round(waitMs / 1000)} s at most`);
    await sleep(LOOK_MS);
  }
}

/** Restarts the agent of `home` with its conversation, or with an empty one (`empty`) → the start's answer,
 *  and `restart`:
 *    wasRunning  whether its program ran before (a stopped agent is started)
 *    waitedMs    how long the end of its turn was waited for
 *    cut         whether a turn was cut: true, false, or null when that cannot be told (`now` alone)
 *  Every refusal says in `details.running` whether the agent runs after it: true, false or null. Until the
 *  old program was asked to end, a refusal leaves the agent as it was. */
export async function restartAgent(home, { now = false, empty = false, waitMs = TURN_WAIT_MS, settleMs = SETTLE_MS, say, io, ...start } = {}) {
  let holds = false;
  try {
    const meta = JSON.parse(readFileSync(join(home, "instance.json"), "utf8"));
    const again = `${clientCommand()} restart ${meta.instance}${empty ? " --empty" : ""}`;
    const startAgain = () => restartInstanceSession(home, { ...start, io, holdsHome: true, ...(empty ? {} : { continue: true }) });
    if (!empty) {
      // (A session provider continues no conversation: the restart says so, before anything is waited for.)
      if (providerHomeOf(instanceSessionTarget(home))) return startAgain();
      continuedConversation(home, meta, "nothing was stopped or started");
    }
    const running = runs(home, io);
    if (!hold(home)) throw lifecycleBusy("running", `another restart of ${meta.instance} is at work; nothing was stopped or started`, "wait for it to finish, two minutes at most", { instance: basename(home), home });
    holds = true;
    const before = running === false ? { turn: false } : now ? doing(home, meta, Date.now()) : null;
    const waitedMs = before ? 0 : await turnEnded(home, meta, { waitMs, say, again });
    const cut = before ? before.turn : false;
    // It gets a turn when the restart ended something of its own that it must take up again. (An empty
    // conversation begins with its task, always.)
    if (!empty && cut === false && doing(home, meta, Date.now()).waits === false) start.noTurn = true;
    const started = startAgain();
    for (const end = Date.now() + settleMs; Date.now() < end;) await sleep(Math.min(LOOK_MS, settleMs));
    if (runs(home, io) !== true) throw oatsError("E_SESSION_START_FAILED", `${meta.instance} was started again, and its program does not run${empty ? "" : "; its conversation is kept"}: \`${again}\` tries again`);
    return { ...started, restart: { wasRunning: running !== false, waitedMs, cut } };
  } catch (error) {
    if (error && typeof error === "object") error.details = { ...error.details, running: runs(home, io) };
    throw error;
  } finally { if (holds) release(home); }
}
