/** What a retire on a condition (retire-release.mjs) stopped and did not retire, started again.
 *
 *  Something can come between the stop of an agent and the end of its address. The retire then ends nothing,
 *  and the agent must run again, since what came is for it. So the command notes before its first stop which
 *  of the agent and its recorded children run (running), and starts again each of them that runs no more, with
 *  its conversation (startAgain): the agent first, then its children, each parent before its own. Where a retire
 *  ended before it knew that, the next one takes up what it had stopped (the mark of the home). A child is an
 *  agent like any other, and its home is as its stop left it, so its start is the ordinary one. */
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { look, restartAgent } from "./agent-restart.mjs";
import { doing } from "./quiet-restart.mjs";

/** Whether nothing of the agent's is cut when it stops now: no turn of it runs, and it waits for nothing.
 *  Its program's own record of it outlives the stop, so it is read before the stop and after it. */
function rests(home) {
  try {
    const { turn, waits } = doing(home, JSON.parse(readFileSync(join(home, "instance.json"), "utf8")), Date.now());
    return turn === false && waits === false;
  } catch { return false; }
}
/** Those of `agents` ({ instance, home }) that run, or may, and those that an earlier retire stopped (`stopped`:
 *  their homes, stoppedForRetire) and did not retire: what startAgain takes. */
export const running = (agents, stopped = []) => agents.filter(({ home }) => look(home).runs !== false || stopped.includes(home)).map(({ instance, home }) => ({ instance, home, rested: rests(home) }));

/** Starts each of `ran` (running's) that runs no more → `{ startedAgain: [name], notStarted: [{ instance, home,
 *  code, message }] }`. One that was at rest gets no turn for it: what came for it starts its next one.
 *  `optionsFor(home)` → what the start of that home takes beside that (restartAgent). */
export async function startAgain(ran, optionsFor) {
  const startedAgain = [], notStarted = [];
  const start = async ({ instance, home, rested }) => {
    if (look(home).runs === true) return;
    try {
      await restartAgent(home, { ...(await optionsFor(home)), rested: rested && rests(home) });
      startedAgain.push(instance);
    } catch (e) { notStarted.push({ instance, home, code: e?.code ?? "E_SESSION_START_FAILED", message: String(e?.message ?? e) }); }
  };
  const [agent, ...children] = ran;
  if (agent) await start(agent);
  await Promise.all(children.map(start));
  return { startedAgain, notStarted };
}
