/** lib/model-check.mjs — whether Claude answers on a model, asked before an agent is stopped for it (feature
 *  agent-model; docs/execution-targets.md "Change the model"): `aweb model set`.
 *
 *  A wrong model shows nowhere else before the agent's first turn: its program starts, and looks alive. So
 *  Claude gets one very small request, with the program, the arguments and the environment of the launch that
 *  is planned, and so on the agent's own account. It has no tool, no MCP server, no skill, no hook and no
 *  transcript, and its folder is a private one that is empty and is removed. Never the agent's home, whose
 *  hooks would write into it.
 *
 *  Claude's safe mode turns off what the launch's own arguments bring too: the hooks of a `--settings` and the
 *  servers of an `--mcp-config`. So the request brings no `--settings` of its own, which would take the place of
 *  the launch's, and with it the service or the account that is named there. Claude has it since 2.1.169; an
 *  older one refuses the request (E_MODEL_UNCHECKED). What an administrator's policy sets still applies.
 *
 *  Nothing of that environment, and no text that Claude answers or prints, leaves this file: only the kind of
 *  an error, which is one word, and the size of the model's context. */
import { spawn } from "node:child_process";
import { closeSync, fstatSync, mkdtempSync, openSync, readSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { oatsError } from "./errors.mjs";

/** How long the answer is waited for. A good model and a wrong one both answer in about two seconds. */
const ANSWER_MS = 30_000;
const OUTPUT_MAX = 4 * 1024 * 1024, TAIL_MAX = 4 * 1024 * 1024;
const KIND = /^[a-z][a-z_]{0,39}$/;
const REQUEST = ["-p", "--safe-mode", "--tools", "", "--disable-slash-commands", "--no-session-persistence", "--system-prompt", "Answer in one word.",
  "--output-format", "stream-json", "--verbose"];

/** The names that say with which account, and through which service, Claude works. */
const ACCOUNT = ["ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"];
const CLAUDES_OWN = /^(?:ANTHROPIC|CLAUDE)_/;

const unchecked = (instance, model, reason, why) => Object.assign(oatsError("E_MODEL_UNCHECKED", `whether ${instance} can run on ${model} could not be checked: ${why}; nothing was stopped or started`), { details: { reason } });

/** The environment of the request: the launch's (core.mjs plannedLaunchOf), and each name that Claude reads as
 *  the launch's pane has it. What this command inherited from its caller, which can be an agent on another
 *  account, is not the agent's. */
function requestEnv(launch, refuse) {
  const env = launch.env();
  for (const name of new Set([...ACCOUNT, ...Object.keys(env).filter((key) => CLAUDES_OWN.test(key))])) {
    const answer = launch.of(name);
    if (answer.unreadable) throw refuse("environment", `the ${name} that its launch has cannot be read`);
    if (typeof answer.value === "string") env[name] = answer.value; else delete env[name];
  }
  // The request is no agent's: nothing that reads these may take it for one.
  for (const name of Object.keys(env)) if (name.startsWith("OATS_")) delete env[name];
  return env;
}

/** Runs the request → { said, exit }, or { failed: "not-started" | "no-answer" }. It is a process group of its
 *  own, so that nothing that it began outlives the wait. */
function ask(executable, args, { cwd, env, waitMs }) {
  return new Promise((resolve) => {
    let child, said = "", failed = null, timer;
    const kill = () => { try { process.kill(-child.pid, "SIGKILL"); } catch { /* it ended */ } };
    const done = (answer) => { clearTimeout(timer); resolve(answer); };
    try { child = spawn(executable, args, { cwd, env, detached: true, stdio: ["ignore", "pipe", "ignore"] }); } catch { return done({ failed: "not-started" }); }
    child.once("error", () => done({ failed: "not-started" }));
    timer = setTimeout(() => { failed = "no-answer"; kill(); child.stdout.destroy(); }, waitMs);
    child.stdout.setEncoding("utf8").on("data", (chunk) => { if (said.length < OUTPUT_MAX) said += chunk; });
    child.once("close", (exit) => done(failed ? { failed } : { said, exit }));
  });
}

/** What Claude said → { ok, kind, contextWindow }. */
function readAnswer(said, model) {
  let kind = null, result = null;
  for (const line of said.split("\n")) {
    let row; try { row = JSON.parse(line); } catch { continue; }
    if (row?.type === "assistant" && typeof row.error === "string" && KIND.test(row.error)) kind = row.error;
    if (row?.type === "result") result = row;
  }
  const used = result?.modelUsage && typeof result.modelUsage === "object" ? result.modelUsage : {}, names = Object.keys(used);
  const contextWindow = used[Object.hasOwn(used, model) ? model : names.length === 1 ? names[0] : ""]?.contextWindow;
  return { ok: result !== null && result.is_error !== true && kind === null, kind, contextWindow: Number.isSafeInteger(contextWindow) && contextWindow > 0 ? contextWindow : null };
}

/** Asks Claude for one word on `launch.model` → { contextWindow } (null when Claude did not say it).
 *    E_MODEL_UNKNOWN    Claude does not know the model, or the account may not use it
 *    E_MODEL_UNCHECKED  every other end: no answer, a limit that is used up, a service that is down */
export async function checkModel(instance, launch, { waitMs = ANSWER_MS } = {}) {
  const { model, recipe } = launch, refuse = (reason, why) => unchecked(instance, model, reason, why);
  const env = requestEnv(launch, refuse);
  const cwd = mkdtempSync(join(tmpdir(), "oats-model-check-"));
  let answer;
  try { answer = await ask(recipe.executable, [...(recipe.args || []), ...REQUEST, "--model", model, "Say ok."], { cwd, env, waitMs }); }
  finally { try { rmSync(cwd, { recursive: true, force: true }); } catch { /* an empty folder of the machine's temporary ones */ } }
  if (answer.failed) throw refuse(answer.failed, answer.failed === "no-answer" ? `Claude gave no answer in ${Math.round(waitMs / 1000)} s` : "Claude could not be started");
  const { ok, kind, contextWindow } = readAnswer(answer.said, model);
  if (kind === "model_not_found") throw oatsError("E_MODEL_UNKNOWN", `Claude does not know the model ${model}, or the account of ${instance} may not use it; nothing was stopped or started`);
  if (!ok || answer.exit !== 0) throw refuse(kind ?? "error", `Claude answered with an error (${kind ?? "it did not say which"})`);
  return { contextWindow };
}

/** How many tokens the conversation in the transcript at `path` holds, as Claude counted them at its last
 *  answer; null when that cannot be told, or when a summary has replaced them since. */
export function conversationTokens(path) {
  let text;
  try {
    const fd = openSync(path, "r");
    try {
      const { size } = fstatSync(fd), bytes = Buffer.alloc(Math.min(size, TAIL_MAX));
      readSync(fd, bytes, 0, bytes.length, size - bytes.length);
      text = bytes.toString("utf8");
    } finally { closeSync(fd); }
  } catch { return null; }
  for (const line of text.split("\n").reverse()) {
    let row; try { row = JSON.parse(line); } catch { continue; }
    if (row?.isSidechain === true) continue;
    if (row?.type === "system" && row.subtype === "compact_boundary") return null;
    const usage = row?.type === "assistant" ? row.message?.usage : null;
    if (!usage || row.isApiErrorMessage === true) continue;
    const counted = [usage.input_tokens, usage.cache_read_input_tokens, usage.cache_creation_input_tokens, usage.output_tokens].filter(Number.isSafeInteger);
    return counted.length ? counted.reduce((sum, n) => sum + n, 0) : null;
  }
  return null;
}
