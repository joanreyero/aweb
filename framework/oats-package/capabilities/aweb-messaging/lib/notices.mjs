/**
 * What the stream bridge and the kernel say to each other in the agent's home, in `.oats/live/`
 * (feature live-rules; the kernel's half is lib/home-notices.mjs and lib/renewal-record.mjs):
 *
 *   notices/waiting.json  the kernel's notice of what changed in the agent's rules. The bridge puts it
 *                         at the top of the agent's next turn, whatever starts that turn, and starts
 *                         none for it. It renames the file as it goes: `given.json` while the turn
 *                         runs, `known.json` once the turn has a result
 *   runner.json           the bridge's: that it gives notices, whether a turn runs and since when, and
 *                         what a restart would end (background commands and timers of the agent's own).
 *                         It stays when the bridge ends: the next start reads it, and removes it
 *   hold.json             the kernel's word to start no turn until a time: it is about to restart the
 *                         program. A message that comes meanwhile waits in the bridge's store
 *
 * A file that cannot be read or written is said, and never stops the bridge.
 */
import { existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

export const RULES_NOTICE = "rules_changed";
const API = 1;

const read = (file) => {
  try {
    const value = JSON.parse(readFileSync(file, "utf8"));
    return value?.api === API ? value : null;
  } catch { return null; }
};
const write = (file, value) => {
  writeFileSync(`${file}.tmp`, `${JSON.stringify({ api: API, ...value })}\n`, { mode: 0o600 });
  renameSync(`${file}.tmp`, file);
};

/** The notices of one home. */
export class RuleNotices {
  constructor(home, say) {
    const dir = join(home, ".oats", "live", "notices");
    this.file = (name) => join(dir, `${name}.json`);
    this.say = say;
  }
  /** The notice for the turn that starts now, in its channel tag, or "". One that an earlier turn had
   *  and that ended in an error comes again, before the newer one. */
  take() {
    try {
      const left = read(this.file("given"));
      if (existsSync(this.file("waiting"))) {
        renameSync(this.file("waiting"), this.file(left ? "next" : "given"));
        if (left) {
          const next = read(this.file("next"));
          if (next) write(this.file("given"), { ...next, text: `${left.text}\n\n${next.text}` });
          rmSync(this.file("next"), { force: true });
        }
      }
      const { text } = read(this.file("given")) ?? {};
      if (typeof text !== "string" || !text) return "";
      return `<channel source="aweb" type="channel" notice="${RULES_NOTICE}">\n${text.replace(/<\/channel/gi, "<\\/channel")}\n</channel>\n\n`;
    } catch (error) { this.say(`the notice of the changed rules could not be read: ${error.message}`); return ""; }
  }
  /** The turn that had the notice ended: with a result, the agent was told. */
  given(ok) {
    if (!ok) return this.say("the notice of the changed rules ended in an error: the next turn has it again");
    try { renameSync(this.file("given"), this.file("known")); }
    catch (error) { this.say(`the notice of the changed rules could not be marked as given: ${error.message}`); }
  }
}

/** Tools of Claude Code whose timer lives in the program and ends with it. */
const TIMER = "CronCreate", TIMER_GONE = "CronDelete", WAKE = "ScheduleWakeup";
const TIMER_TOOLS = new Set([TIMER, TIMER_GONE, WAKE]);
const WAKE_MAX_S = 3_600, WAKE_LATE_S = 60;

/** What the bridge says of the program that it runs. */
export class RunnerRecord {
  constructor(home, say, now = Date.now) {
    this.dir = join(home, ".oats", "live");
    this.on = existsSync(join(home, ".oats"));
    this.say = say;
    this.now = now;
    this.startedAt = now();
    this.value = { notices: true, pid: process.pid, turn: { running: false, since: this.time() }, waits: { background: 0, timers: 0, wakeAt: null } };
    this.calls = new Map();
    this.lists = false;
    this.save();
  }
  time(at = this.now()) { return new Date(at).toISOString(); }
  save() {
    if (!this.on) return;
    try { mkdirSync(this.dir, { recursive: true, mode: 0o700 }); write(join(this.dir, "runner.json"), this.value); }
    catch (error) { this.on = false; this.say(`what this program does could not be written in the home, and is not tried again: ${error.message}`); }
  }

  /** A turn starts now, unless the kernel holds it → how long it holds it (ms), 0 when the turn may
   *  start. The turn is written before the hold is read, and the kernel does the two the other way
   *  round, so one of them always sees the other. */
  begin() {
    const { turn } = this.value;
    this.turn(true);
    const held = read(join(this.dir, "hold.json"));
    const until = Date.parse(held?.until) - this.now();
    // (One from before this program is the hold that its own start ends.)
    if (!(until > 0) || !(Date.parse(held.at) >= this.startedAt)) return 0;
    this.value.turn = turn;
    this.save();
    return until;
  }
  turn(running) {
    if (this.value.turn.running === running) return;
    this.value.turn = { running, since: this.time() };
    this.save();
  }

  /** One line of Claude's: what the agent started that a restart would end. */
  line(message) {
    const { waits } = this.value, before = JSON.stringify(waits);
    if (message.type === "system" && message.subtype === "background_tasks_changed" && Array.isArray(message.tasks)) { this.lists = true; waits.background = message.tasks.length; }
    // A Claude that starts a task and never lists its tasks: nobody knows what still runs.
    else if (message.type === "system" && message.subtype === "task_started" && !this.lists) waits.background = null;
    else for (const part of Array.isArray(message.message?.content) ? message.message.content : []) {
      if (part.type === "tool_use" && TIMER_TOOLS.has(part.name)) this.calls.set(part.id, part);
      const call = part.type === "tool_result" ? this.calls.get(part.tool_use_id) : null;
      if (!call) continue;
      this.calls.delete(part.tool_use_id);
      if (part.is_error) continue;
      if (call.name === TIMER) waits.timers++;
      else if (call.name === TIMER_GONE) waits.timers = Math.max(0, waits.timers - 1);
      else waits.wakeAt = call.input?.stop ? null : this.time(this.now() + (Math.min(Number(call.input?.delaySeconds) || WAKE_MAX_S, WAKE_MAX_S) + WAKE_LATE_S) * 1000);
    }
    if (JSON.stringify(waits) !== before) this.save();
  }
}
