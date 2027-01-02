#!/usr/bin/env node
// `aweb model list` and `aweb model set` with a built release
// (framework/docs/execution-targets.md, "Change the model"):
//
//   scripts/build-aweb-dev-pair.sh --version 0.0.0-dev.model --out <new folder>
//   node scripts/test-agent-model.mjs <new folder>/stage/aweb
//
// The run shows the choices, a change that keeps the conversation, a model that
// Claude does not know, a conversation that is larger than the new model's
// context, a new program that ends, whose agent comes back on the model that it
// had, and a change that is killed before the new program has lived. The
// program in the place of Claude answers the one request of the check too.
import assert from "node:assert/strict";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { releaseAgents } from "./lib/release-agents.mjs";

const [given, ...more] = process.argv.slice(2);
assert.ok(given && !more.length, "give the release's aweb: node scripts/test-agent-model.mjs <folder>/stage/aweb");
const said = (error, window) => [{ type: "assistant", ...(error ? { error } : {}), message: {} }, { type: "result", is_error: !!error, modelUsage: error ? {} : { it: { contextWindow: window } } }].map((row) => JSON.stringify(row)).join("\n");
const { say, env, begin, aweb, done, alive, agent, ends } = releaseAgents(given, {
  asked: `case "$*" in\n*claude-none-such*) echo '${said("model_not_found")}'; exit 1;;\n*claude-small-1*) echo '${said(null, 200_000)}'; exit 0;;\n*) echo '${said(null, 1_000_000)}'; exit 0;;\nesac`,
  dies: `case "$*" in *claude-dies-1*) sleep 1; exit 1;; esac`,
});
const config = join(env.OATS_HOME_DIR, "config");
mkdirSync(config, { recursive: true });
writeFileSync(join(config, "launch-configs.yaml"), `launch-configs:\n  plain: { harness: claude, default: true }\n${[["opus", "claude-opus-1"], ["small", "claude-small-1"], ["wrong", "claude-none-such"], ["dies", "claude-dies-1"]].map(([name, model]) => `  ${name}: { harness: claude, model: ${model} }\n`).join("")}`);
const CONVERSATION = "aaaaaaaa-bbbb-cccc-dddd-000000000001";

let failed;
try {
  say(`release: ${(await done("version")).out.trim().split("\n")[0]}`);
  const lead = await agent("lead"), child = await agent("child", "--parent", "lead"), childPid = child.pid();
  const record = () => { const { model, launch } = JSON.parse(readFileSync(join(lead.home, "instance.json"), "utf8")); return { model, launchConfig: launch.launchConfig }; };
  const FIRST = record();
  lead.talks(CONVERSATION);
  lead.turn("turn-end");

  say("aweb model list lead");
  for (const line of (await done("model", "list", "lead")).out.trim().split("\n")) say(`  ${line}`);

  say("aweb model set lead opus");
  let old = lead.pid(), at = Date.now();
  const changed = await done("model", "set", "lead", "opus", "--json"), { result } = changed.answer;
  assert.deepEqual([result.changed, result.model, result.before.model, result.resume.sessionId], [true, "claude-opus-1", FIRST.model, CONVERSATION]);
  assert.deepEqual([alive(old), alive(lead.pid()), child.pid(), alive(childPid), record().model], [false, true, childPid, true, "claude-opus-1"]);
  say(`  exit 0 after ${((Date.now() - at) / 1000).toFixed(1)} s: ${JSON.stringify({ model: result.model, launchConfig: result.launchConfig, before: result.before, restart: result.restart })}`);
  say(`  the program starts with "${lead.starts().at(-1).replace(/^\d+ /, "")}"; child runs on (pid ${childPid})`);

  say("aweb model set lead wrong, a model that Claude does not know");
  lead.turn("turn-end");
  old = lead.pid();
  const wrong = await aweb("model", "set", "lead", "wrong", "--json");
  assert.deepEqual([wrong.exit, wrong.answer.error.code, wrong.answer.error.details.running, wrong.answer.error.details.model, lead.pid(), alive(old)], [1, "E_MODEL_UNKNOWN", true, "claude-opus-1", old, true], wrong.out);
  say(`  exit 1, E_MODEL_UNKNOWN: "${wrong.answer.error.message}"`);
  say(`  the same program runs on (pid ${old})`);

  say("aweb model set lead dies, a model whose program ends in its first second");
  at = Date.now();
  const back = await aweb("model", "set", "lead", "dies", "--json");
  assert.deepEqual([back.exit, back.answer.error.code, back.answer.error.details.running, record().model], [1, "E_MODEL_START_FAILED", true, "claude-opus-1"], back.out);
  assert.match(lead.starts().at(-1), new RegExp(`--model claude-opus-1.*--resume ${CONVERSATION}`));
  assert.equal(alive(lead.pid()), true);
  say(`  exit 1 after ${((Date.now() - at) / 1000).toFixed(1)} s, E_MODEL_START_FAILED: "${back.answer.error.message}"`);

  say("aweb model set lead small, with a conversation of 537000 tokens");
  lead.talks(CONVERSATION, [{ type: "assistant", message: { role: "assistant", usage: { input_tokens: 537_000, output_tokens: 0 } } }]);
  lead.turn("turn-end");
  const small = await done("model", "set", "lead", "small", "--json");
  assert.equal(small.answer.result.warnings.length, 1, small.out);
  say(`  exit 0: "${small.answer.result.warnings[0]}"`);

  say("aweb model set lead --soul, killed when the new program was started");
  lead.turn("turn-end");
  const starts = lead.starts().length, killed = begin("model", "set", "lead", "--soul", "--json");
  while (lead.starts().length === starts) await sleep(20);
  await sleep(1_000);
  killed.kill();
  await killed.ended;
  assert.deepEqual([record().model, alive(lead.pid())], ["claude-small-1", true]);
  say(`  the program runs with "${lead.starts().at(-1).replace(/^\d+ /, "")}", and the home still names ${record().model}`);
  const busy = await aweb("model", "set", "lead", "--soul", "--json");
  assert.equal(busy.answer.error.code, "E_LIFECYCLE_BUSY", busy.out);
  say("  the same command at once: exit 1, E_LIFECYCLE_BUSY (for two minutes at most)");
} catch (error) {
  failed = error;
} finally {
  await ends();
}
if (failed) throw failed;
say("passed");
