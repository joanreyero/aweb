/** lib/agent-model.mjs — the model that an agent runs on (feature agent-model; docs/execution-targets.md
 *  "Change the model"): `aweb model list` and `aweb model set`.
 *
 *  A choice is a launch setting of this machine, or of the deployment, that names a model of Claude; or what
 *  the agent's soul names now (`soul`). There is no list of models here: a new one is a new setting.
 *
 *  The rule of a change: the agent runs on the new model, or it is as it was. So Claude is asked for one word
 *  on that model before anything is stopped (model-check.mjs), the turn is waited for as a restart waits for it
 *  (agent-restart.mjs), and the start is on trial (core.mjs tryInstanceLaunch): the home records the new launch
 *  only when its program lived for its first seconds, and otherwise the old program comes back with its
 *  conversation, under the same claim. The conversation is kept; an empty one is the caller's own choice. */
import { readFileSync } from "node:fs";
import { basename, join } from "node:path";
import { continuedConversation, homeLaunchLayers, identifiedHomeRecord, launchConfigsAt, plannedLaunchOf, resolveModelPreference, sameLaunch, selectNewLaunch, upgradeHomeMeta } from "./core.mjs";
import { look, restartAgent } from "./agent-restart.mjs";
import { oatsError } from "./errors.mjs";
import { clientCommand } from "./framework-pair.mjs";
import { checkModel, conversationTokens } from "./model-check.mjs";
import { instanceSessionTarget, providerHomeOf } from "./session-inspect.mjs";
import { START_PENDING_FILE } from "./turn-activity.mjs";
import { lastConversation } from "../packages/record/lib/last-conversation.mjs";

/** The one harness whose model can be changed: the check asks Claude. */
const HARNESS = "claude";
const NOTHING = "nothing was stopped or started";

function recordOf(home) {
  const { meta, path } = identifiedHomeRecord(home, NOTHING);
  if (!meta) throw oatsError("E_UNIDENTIFIED_INSTANCE_HOME", `${path} is not there, so ${basename(home)} cannot be told; ${NOTHING}`);
  return upgradeHomeMeta(meta, home);
}
const harnessOf = (meta) => meta.launch?.harness ?? meta.harness ?? null;
const recordedChoice = (meta) => ({ model: meta.model ?? null, launchConfig: meta.launch?.launchConfig ?? null });

/** The settings in effect at `dir` that name a model of Claude. Nothing else of a setting is told: its
 *  environment, its arguments and its paths are the machine's own. */
function modelChoices(dir) {
  return Object.values(launchConfigsAt(dir)).flatMap(({ name, harness, model }) => {
    const id = harness === HARNESS ? resolveModelPreference(model, harness) : "";
    return id ? [{ launchConfig: name, harness, model: id }] : [];
  });
}

/** `model list` → `{ agent, harness, now, choices, soul, warnings }`. Without a `home`: `agent`, `now` and `soul`
 *  are null, and `choices` are those of `dir`.
 *    now    { model, launchConfig }: what the home records, each null when it names none
 *    soul   { model, launchConfig }: what its soul names now; null when that is no model of Claude
 *  `launchOffered`: homeLaunchLayers' `offered`, read by the caller. */
export function listModels({ dir, home = null, launchOffered = null }) {
  if (!home) return { agent: null, harness: HARNESS, now: null, choices: modelChoices(dir), soul: null, warnings: [] };
  const meta = recordOf(home), warnings = [];
  let soul = null;
  try {
    const { launchSelection: { harness, model, config } } = selectNewLaunch({ launchConfigs: launchConfigsAt(home), agent: {}, layers: homeLaunchLayers(home, meta, { offered: launchOffered }) });
    if (harness === HARNESS && model) soul = { model, launchConfig: config?.name ?? null };
  } catch (error) { warnings.push(`what the soul of ${meta.instance} names cannot be told: ${error.message}`); }
  return { agent: meta.instance, harness: harnessOf(meta), now: recordedChoice(meta), choices: modelChoices(home), soul, warnings };
}

/** Whether the agent has the launch `recipe` already: its home records it, and its last start ran it. (The two
 *  differ after a change that was killed in its last seconds: core.mjs startOnTrial.) */
function hasLaunch(home, meta, recipe) {
  let last; try { last = JSON.parse(readFileSync(join(home, START_PENDING_FILE), "utf8")); } catch { last = null; }
  return sameLaunch(recipe, meta.launch) && !(last?.trial === true && last.id === meta.startId && !sameLaunch(recipe, last.launch));
}

/** `model set`: the agent of `home` on the setting `launchConfig`, or on what its soul names (`soul`) → the
 *  start's answer with `restart` (agent-restart.mjs), and
 *    changed  true; false when it has that launch already: then only `instance`, `home`, `model`,
 *             `launchConfig`, `running` and `warnings` are there, and nothing was stopped or started
 *    before   { model, launchConfig } of before
 *  Every refusal says in `details` what the home records after it (`model`, `launchConfig`) and whether the
 *  agent runs (`running`: true, false or null). `start`: what a start takes from its caller (env, teams). */
export async function setModel(home, { launchConfig, soul = false, now = false, empty = false, waitMs, settleMs, checkMs, launchOffered = null, say, io, ...start }) {
  const meta = recordOf(home), { instance } = meta;
  try {
    if (harnessOf(meta) !== HARNESS || providerHomeOf(instanceSessionTarget(home))) throw Object.assign(oatsError("E_MODEL_UNCHECKED", `${instance} does not run Claude in a window of this machine (${harnessOf(meta) ?? "no harness is recorded"}), and only there a model can be checked and changed; ${NOTHING}`), { details: { reason: "harness" } });
    if (!soul) {
      const setting = launchConfigsAt(home)[launchConfig];
      const list = `\`${clientCommand()} model list ${instance}\` shows the choices`;
      if (!setting) throw oatsError("E_LAUNCH_CONFIG_UNKNOWN", `there is no launch setting ${JSON.stringify(launchConfig)} here; ${NOTHING}; ${list}`);
      if (setting.harness !== HARNESS) throw oatsError("E_LAUNCH_CONFIG_MISMATCH", `the launch setting ${launchConfig} is for ${setting.harness}, and ${instance} runs ${HARNESS}; ${NOTHING}; ${list}`);
      if (!resolveModelPreference(setting.model, HARNESS)) throw oatsError("E_LAUNCH_CONFIG_UNKNOWN", `the launch setting ${launchConfig} names no model; ${NOTHING}; ${list}`);
    }
    const choice = soul ? { reselectLaunch: true, launchOffered } : { launchConfig };
    const planned = plannedLaunchOf(home, meta, { ...start, io, ...(soul ? { reselect: homeLaunchLayers(home, meta, { offered: launchOffered }) } : { selection: choice }) });
    const { recipe, model } = planned;
    if (recipe.harness !== HARNESS) throw oatsError("E_LAUNCH_CONFIG_MISMATCH", `the soul of ${instance} names ${recipe.harness}, and ${instance} runs ${HARNESS}; ${NOTHING}`);
    if (!model) throw oatsError("E_MODEL_UNKNOWN", `the soul of ${instance} names no model; ${NOTHING}`);
    // (Read before Claude is asked: an agent that is stopped meanwhile stays stopped.)
    const running = look(home, io).runs;
    if (hasLaunch(home, meta, recipe)) return { instance, home, changed: false, model, launchConfig: recipe.launchConfig, running, warnings: [] };

    if (!empty) continuedConversation(home, meta, NOTHING);
    say?.(`Claude is asked for one word on ${model}`);
    const { contextWindow } = await checkModel(instance, planned, { waitMs: checkMs });
    const warnings = empty ? [] : summaryWarning(home, meta, model, contextWindow);
    for (const line of warnings) say?.(line);
    const again = `${clientCommand()} model set ${instance} ${soul ? "--soul" : launchConfig}${empty ? " --empty" : ""}`;
    const started = await restartAgent(home, { ...start, ...choice, io, now, empty, waitMs, settleMs, say, trial: { recipe, again, running } });
    return { ...started, changed: true, warnings: [...started.warnings, ...warnings] };
  } catch (error) {
    if (error && typeof error === "object") error.details = { ...recordedChoice(meta), running: look(home, io).runs, ...error.details };
    throw error;
  }
}

/** Claude goes on with a conversation that is larger than the context of its model: it makes a summary of it
 *  first, by itself. The summary stays also when the agent goes back to the larger model, so it is said. */
function summaryWarning(home, meta, model, contextWindow) {
  if (!contextWindow) return [];
  let tokens = null;
  try { tokens = conversationTokens(lastConversation(home, { harness: HARNESS, since: meta.createdAt }).path); } catch { /* it is said only when it is known */ }
  if (!tokens || tokens <= contextWindow) return [];
  return [`the conversation of ${meta.instance} holds about ${tokens} tokens, and ${model} takes ${contextWindow}: Claude makes a summary of it in the next turn, and goes on from the summary, also on a larger model later`];
}
