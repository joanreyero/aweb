/** The release: a retire ends what others reach the agent by right after the agent's session stopped, before
 *  it copies or cleans up anything, so that nobody sends to an agent that is gone
 *  (docs/capabilities.md, "The release hook").
 *
 *  A capability declares it as its `release` hook, beside its `retire` hook: a release that ended stands for
 *  the whole of both, and the retire hook is then not run. A home whose capability was recorded without one
 *  (an earlier version's) keeps its order: its retire hook does it all, in its place.
 *
 *  From the release on the agent is gone for others while its home is still here. The removal record says so
 *  (retire-removal.mjs, `released`): the home reads as one whose removal did not finish, no start takes it,
 *  and the next retire goes on from there. A release that ended nothing takes that mark away again.
 *
 *  A condition (`onlyIfNothingOwed`) is the capability's to judge. The kernel asks twice: before it stops
 *  anything ("check"), and as the release itself ("end"), since something can come while the agent stops. An
 *  "end" that is neither refused nor confirmed (`lastLook`) stops the retire with the mark alone: no other
 *  hook runs, so that the next one can still find that nothing ended, and have the agent run again. The mark
 *  names the homes that the retire stopped (`stopped`) for that. */
import { oatsError } from "./errors.mjs";
import { isFrameworkPair } from "./framework-pair.mjs";
import { hookCleanupComplete } from "./hook-outcome.mjs";
import { isPlainObject } from "./session-receipt.mjs";
import { shq } from "./shell-word.mjs";

/** The capabilities of a home whose release this retire runs: each has a retire hook too. */
export const releasesOf = (capabilities) => (capabilities || []).filter((cap) => cap?.hooks?.release && cap.hooks.retire);

/** What a release hook gets beside what every hook gets. Both are always set, so that no ambient one is read.
 *  `condition`: `{ not: [kind] }`, or undefined for none. */
export const releaseEnv = (phase, condition) => ({
  OATS_RELEASE_PHASE: phase,
  OATS_RELEASE_CONDITION: condition ? JSON.stringify({ onlyIfNothingOwed: true, not: condition.not }) : "",
});

/** The code of a retire that a condition refused, by the `kind` its capability answers. */
export const RETIRE_REFUSALS = Object.freeze({ owed: "E_RETIRE_OWED", not_known: "E_RETIRE_NOT_KNOWN", unsupported: "E_RETIRE_CONDITION" });
/** The exit codes of `retire --only-if-nothing-owed`: two refusals, and a retire whose capability found a
 *  message that came meanwhile, or could not look for one. */
export const RETIRE_EXITS = Object.freeze({ E_RETIRE_OWED: 10, E_RETIRE_NOT_KNOWN: 11 });
export const RETIRED_UNREAD_EXIT = 12;

/** A release hook's answer → `{ later }`, `{ refused: { kind, message, details? } }` or `{}`. `later`: nothing is
 *  ended here, and the retire hook runs in its place. A refusal nobody can read is a failed hook. */
export function releaseAnswer(capability, answer) {
  if (answer.later === true) return { later: true };
  if (answer.refused === undefined) return {};
  const { kind, message, details } = isPlainObject(answer.refused) ? answer.refused : {};
  if (!Object.hasOwn(RETIRE_REFUSALS, kind) || typeof message !== "string" || !message.trim()) throw new Error(`${capability}'s release hook answered a refusal that says nothing`);
  return { refused: { kind, message: message.trim(), ...(isPlainObject(details) ? { details } : {}) } };
}

/** The error of a retire of `name` that its condition stops, from what the release hooks answered
 *  (`results`, runLifecycleHooks's), or null when nothing stops it. `said` is what the retire has done. */
export function conditionRefusal(name, results, said) {
  const [failure] = results.failures;
  if (failure) return oatsError("E_LIFECYCLE_FAILED", `${name} is not retired: ${failure.capability}: ${failure.message}. ${said}`);
  for (const [capability, { later, refused }] of Object.entries(results.releases)) {
    if (refused) return Object.assign(oatsError(RETIRE_REFUSALS[refused.kind], `${name} is not retired: ${refused.message}. ${said}`), refused.details ? { details: refused.details } : {});
    if (later) return oatsError("E_RETIRE_CONDITION", `${name} is not retired: ${capability} ends nothing of it on a condition. ${said}`);
  }
  for (const [capability, meta] of Object.entries(results.meta)) {
    if (!hookCleanupComplete(meta) && !meta.lastLook) return oatsError("E_LIFECYCLE_FAILED", `${name} is not retired: whether its address ended is not known (${results.warnings.join("; ") || `${capability}: ${meta.reason}`}). ${said}`);
  }
  return null;
}

/** The flags of a condition, as a command that goes on with it has them. */
export const conditionFlags = (condition) => condition ? ["", "--only-if-nothing-owed", ...condition.not.map((kind) => `--not ${shq(kind)}`)].join(" ") : "";

/** The refusal of a condition for a home none of whose capabilities has a release. */
export const noRelease = (name, said) => oatsError("E_RETIRE_CONDITION",
  `${name} is not retired: its messaging was made by an earlier version, which cannot read what is owed directly before it ends the agent's address. Move the agent to this version first (\`${isFrameworkPair() ? "aweb refresh" : `oats instance upgrade ${name}`}\`), or retire it without --only-if-nothing-owed. ${said}`);

/** A last look that found something, or was not made, as the lines of a message. */
export const lastLookLines = ({ made, why, messages }) => made
  ? messages.map((m) => `A message of the person came while the address ended, and no agent read it: thread "${m.title || "(untitled)"}" (${m.conversationId}), message ${m.messageId}, sent at ${m.createdAt}`)
  : [`Whether a message of the person came while the address ended is not known: ${why}`];
/** What the capabilities found in their last look, as the first of them answered it, or undefined. */
export const lastLookIn = (meta) => Object.values(meta || {}).map((m) => m?.lastLook).find(isPlainObject);
