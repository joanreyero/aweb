/** lib/renewal-record.mjs — what a home says of its renewals (feature live-rules), beside its notices in
 *  `.oats/live/`. A leaf: the renewal, the quiet restart, a start and the status row read and write it.
 *
 *    renewal.json  the kernel's: when the home was last checked, what a restart must still bring (since
 *                  when, and which parts), and why the last renewal did not reach it
 *    runner.json   written by what runs the agent (the stream bridge): that it gives notices, whether a
 *                  turn runs and since when, and what the agent waits for (timers, background commands).
 *                  A start removes it, so it is always of the program that runs now
 *    hold.json     the kernel's word to that runner to start no turn until a time, just before a stop. It
 *                  goes when the program started again, so one that is past its time in a home where
 *                  nothing runs says that a restart died between its stop and its start */
import { readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import { noticeOf } from "./home-notices.mjs";
import { LIVE_DIR } from "./live-swap.mjs";
import { writeFileAtomic } from "./write-file-atomic.mjs";

const API = 1;
/** An agent is quiet when it did nothing for this long and waits for nothing of its own. */
export const QUIET_MS = 60 * 60_000;
/** After this long an agent that never is quiet is renewed too, between two turns. */
export const OVERDUE_MS = 24 * 60 * 60_000;
/** How long a runner starts no turn for a restart; a restart that takes longer cuts nothing that a
 *  stop would not cut. */
export const HOLD_MS = 2 * 60_000;
/** The reason of a program that started before its bridge could give notices: only a start ends it. */
export const OLD_BRIDGE = "old bridge";

const read = (home, name) => {
  try {
    const value = JSON.parse(readFileSync(join(home, LIVE_DIR, name), "utf8"));
    return value?.api === API ? value : null;
  } catch { return null; }
};
const write = (home, name, value) => writeFileAtomic(join(home, LIVE_DIR, name), `${JSON.stringify({ api: API, ...value }, null, 2)}\n`, { mode: 0o600 });

export const readRenewal = (home) => read(home, "renewal.json");
export const readRunner = (home) => { const r = read(home, "runner.json"); return r?.notices === true ? r : null; };

const restartOf = (old, reasons, at) => (reasons.length ? { since: old?.restart?.since ?? at, reasons } : null);
/** Records one renewal: `restart`, what only a restart brings; `respawn`, what only a new agent gets. */
export function recordRenewal(home, { restart = [], respawn = [], at = new Date().toISOString() }) {
  const old = readRenewal(home);
  const next = { at, restart: restartOf(old, restart, at), ...(respawn.length ? { respawn } : {}) };
  write(home, "renewal.json", next);
  return next;
}
/** Records that a renewal did not reach the home; the next one that does removes it. */
export function recordFailure(home, reason, at = new Date().toISOString()) {
  write(home, "renewal.json", { ...readRenewal(home), failed: { at, reason } });
}
/** An upgrade of the stopped home brought its files up: what is left for a start is the program itself. */
export function recordUpgraded(home) {
  const old = readRenewal(home);
  if (old) recordRenewal(home, { restart: (old.restart?.reasons ?? []).filter((reason) => reason === OLD_BRIDGE), respawn: old.respawn });
}
/** A start of the home's program → what the last one said of itself (runner.json), or null. */
export function recordStart(home) {
  const runner = readRunner(home), old = readRenewal(home);
  rmSync(join(home, LIVE_DIR, "runner.json"), { force: true });
  if (old?.restart?.reasons.includes(OLD_BRIDGE)) write(home, "renewal.json", { ...old, restart: restartOf(old, old.restart.reasons.filter((reason) => reason !== OLD_BRIDGE), old.at) });
  return runner;
}

export function hold(home, now = Date.now()) { write(home, "hold.json", { at: new Date(now).toISOString(), until: new Date(now + HOLD_MS).toISOString() }); }
export function release(home) { rmSync(join(home, LIVE_DIR, "hold.json"), { force: true }); }
/** Whether a hold is past its time: its restart died, or never came. */
export function holdOver(home, now = Date.now()) {
  const held = read(home, "hold.json");
  return held !== null && !(Date.parse(held.until) > now);
}
/** Somebody stopped the home: a restart that never came starts it no more. The restart's own stop comes
 *  inside its time, and leaves the hold. */
export function dropHold(home) { if (holdOver(home)) release(home); }

/** The status row's `rules` of an agent that runs:
 *    state    "current", "waiting" (it is told at its next turn), "restart" (a part of it is old until
 *             its program starts again) or "behind" (the last renewal did not reach it)
 *    notice   whether a notice waits for its next turn
 *    restart  `{ since, reasons }` or null
 *    reason   for "behind"
 *    checked  when a renewal last read its rules, or null */
export function rulesRow(home) {
  const renewal = readRenewal(home), notice = noticeOf(home) !== null;
  const restart = renewal?.restart ?? null;
  const behind = renewal?.failed?.reason ?? renewal?.respawn?.join("; ");
  return {
    state: behind ? "behind" : restart ? "restart" : notice ? "waiting" : "current",
    notice, restart, ...(behind ? { reason: behind } : {}), checked: renewal?.at ?? null,
  };
}
/** The row in one line, for the text of `oats status`. */
export function rulesLine({ state, notice, restart, reason }) {
  if (state === "behind") return `not renewed: ${reason}`;
  if (state !== "restart") return notice ? "told at its next turn" : "current";
  const told = restart.reasons.includes(OLD_BRIDGE) ? "told after it" : "told at its next turn";
  return `needs a restart (${restart.reasons.join(", ")})${notice ? `; new rules ${told}` : ""}`;
}
