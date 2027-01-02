/** Agents that run a stand-in for the stream bridge, for the tests of `oats restart` and `oats model`: it says
 *  what the bridge says of itself (.oats/live/runner.json) and then waits. */
import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { spawnSync } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";
import { CLI, v2Deployment } from "./v2-deployment.mjs";
import { briefingCore } from "./briefing-core.mjs";
import { nativeHistoryPath } from "../../packages/record/lib/native-history.mjs";

export const SID = "aaaaaaaa-bbbb-cccc-dddd-ffffffffffff";

/** A deployment with the soul `dev` (`soul`: more of its soul.yaml) and the launch setting `stream`.
 *  `asked`: shell lines that the program runs, and ends, when it is asked something (`-p`).
 *  `capabilities`: what `dev` has beside the core (v2Deployment's).
 *  The file `dies`: a program ends in its first second when one of its arguments holds the file's text. */
export function streamAgents(t, { soul = {}, setting = {}, asked = "exit 1", capabilities = {} } = {}) {
  const fx = v2Deployment({ t, souls: { dev: { soul: { work: "directory", capabilities: Object.fromEntries(["oats.core", ...Object.keys(capabilities)].map((id) => [id, { from: "here" }])), ...soul }, agents: "# Dev\n" } }, capabilities: { ...briefingCore(), ...capabilities } });
  const program = join(fx.env.PATH.split(":")[0], "claude-stream"), dies = join(fx.base, "dies"), names = [];
  const idle = { api: 1, notices: true, pid: 1, turn: { running: false, since: "2026-01-01T10:00:00.000Z" }, waits: { background: 0, timers: 0, wakeAt: null } };
  // Each start is a line of the home's own log: its pid, its arguments, and its prompt in brackets.
  writeFileSync(program, `#!/bin/sh\n# aweb.messaging:claude-stream-bridge:1\ncase " $* " in *" -p "*)\n${asked}\nesac\nfor last; do :; done\nmkdir -p .oats/live\nrm -f left.json; [ ! -e .oats/live/runner.json ] || cp .oats/live/runner.json left.json\necho '${JSON.stringify(idle)}' > .oats/live/runner.json\necho "$$ $* [$last]" >> starts.log\nif [ -e "${dies}" ]; then case "$*" in *"$(cat "${dies}")"*) sleep 1; exit 1;; esac; fi\ntrap "exit 0" TERM INT\nwhile true; do sleep 1; done\n`);
  chmodSync(program, 0o755);
  const run = (args, env = {}) => {
    const r = spawnSync(process.execPath, [CLI, ...args, "--json"], { cwd: fx.dep, env: { ...fx.env, ...env }, encoding: "utf8" });
    return { exit: r.status, said: r.stderr, ...JSON.parse(r.stdout) };
  };
  const ok = (...args) => { const answer = run(args); assert.equal(answer.ok, true, JSON.stringify(answer)); return answer.result; };
  const setting_ = (name, value) => {
    const file = join(fx.base, `${name}.json`);
    writeFileSync(file, JSON.stringify(value));
    ok("launch-config", "set", name, "--file", file, "--dir", fx.dep);
  };
  setting_("stream", { harness: "claude", executable: program, yolo: true, ...setting });
  t.after(() => { for (const name of names) spawnSync(process.execPath, [CLI, "stop", name], { cwd: fx.dep, env: fx.env, stdio: "ignore" }); });
  const agent = async (name, ...more) => {
    names.push(name);
    const { home } = ok("spawn", "dev", "--name", name, "--launch-config", "stream", ...more);
    const starts = () => (existsSync(join(home, "starts.log")) ? readFileSync(join(home, "starts.log"), "utf8").trim().split("\n") : []);
    const live = (file) => join(home, ".oats", "live", file);
    const ran = async (times) => { for (const end = Date.now() + 60_000; starts().length < times;) { assert.ok(Date.now() < end, `${name} does not run`); await sleep(50); } };
    await ran(1);
    return {
      home, starts, ran, pid: () => Number(starts().at(-1).split(" ")[0]), held: () => existsSync(live("hold.json")),
      record: () => JSON.parse(readFileSync(join(home, "instance.json"), "utf8")),
      runs: () => { try { process.kill(Number(starts().at(-1).split(" ")[0]), 0); return true; } catch { return false; } },
      turn: (running, waits = {}, own = {}) => writeFileSync(live("runner.json"), JSON.stringify({ ...idle, turn: { running, since: new Date().toISOString() }, waits: { ...idle.waits, ...waits }, own })),
      notice: () => JSON.parse(readFileSync(live("notices/waiting.json"), "utf8")).text,
      says: (text) => writeFileSync(live("runner.json"), text),
      /** Its conversation, with `more` rows → its file; `sid`: another one than SID. */
      talked: (more = [], sid = SID) => {
        const history = nativeHistoryPath(home), receipt = readdirSync(history).find((file) => file !== "history.json" && file.endsWith(".json"));
        const folder = join(JSON.parse(readFileSync(join(history, receipt), "utf8")).locations[0], home.replace(/[^A-Za-z0-9]/g, "-"));
        mkdirSync(folder, { recursive: true });
        const rows = [{ type: "user", message: { role: "user", content: "hi" } }, ...more];
        const file = join(folder, `${sid}.jsonl`);
        writeFileSync(file, rows.map((row) => `${JSON.stringify({ cwd: home, sessionId: sid, timestamp: new Date().toISOString(), ...row })}\n`).join(""));
        return file;
      },
    };
  };
  return { fx, run, ok, agent, dies, program, setting: setting_ };
}
