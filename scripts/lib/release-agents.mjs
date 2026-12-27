// An organization's directory, and agents that a built release's own framework
// starts in tmux in it, with a program that only waits in the place of Claude
// and writes down how it was started: what scripts/test-agent-restart.mjs and
// scripts/test-agent-model.mjs run on. It asks no registry and no hosted
// service, and `ends` ends all that it started.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { chmodSync, cpSync, existsSync, mkdirSync, readdirSync, readFileSync, realpathSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath, pathToFileURL } from "node:url";
import { fixtureBase, fixtureEnv, noLoginShell, privateTmuxTmpdir, removeTmuxTmpdir } from "../../framework/test/helpers/host-fixture.mjs";
import { nativeHistoryPath } from "../../framework/packages/record/lib/native-history.mjs";

const OATS_PACKAGE = fileURLToPath(new URL("../../framework/oats-package", import.meta.url));

/** `given`: the release's aweb. `asked`: shell lines that the program runs, and ends, when it is asked something
 *  (`-p`); `dies`: shell lines before it waits. */
export function releaseAgents(given, { asked = "exit 1", dies = "" } = {}) {
  const AWEB = realpathSync(resolve(given));
  const started = Date.now();
  const say = (text) => console.log(`${((Date.now() - started) / 1000).toFixed(1).padStart(6)} s  ${text}`);

  // ---- an organization's directory ----------------------------------------------------------------
  const base = fixtureBase("restart-"), tmux = privateTmuxTmpdir();
  const quietly = { env: { ...fixtureEnv(base), GIT_AUTHOR_NAME: "Test", GIT_AUTHOR_EMAIL: "test@acme.example", GIT_COMMITTER_NAME: "Test", GIT_COMMITTER_EMAIL: "test@acme.example" }, encoding: "utf8" };
  const git = (cwd, ...args) => execFileSync("git", ["-c", "init.defaultBranch=main", "-c", "gc.auto=0", "-c", "maintenance.auto=false", ...args], { cwd, ...quietly }).trim();
  /** A bare repository of what `fill` writes. */
  function repository(name, fill) {
    const bare = join(base, `${name}.git`), seed = join(base, name);
    mkdirSync(seed);
    git(base, "init", "-q", "--bare", bare);
    git(base, "init", "-q", seed);
    fill(seed);
    git(seed, "add", "-A"); git(seed, "commit", "-qm", name); git(seed, "push", "-q", bare, "HEAD:main");
    return { url: pathToFileURL(bare).href, commit: git(seed, "rev-parse", "HEAD") };
  }
  const souls = repository("souls", (seed) => {
    mkdirSync(join(seed, "souls", "helper"), { recursive: true });
    writeFileSync(join(seed, "souls", "helper", "soul.yaml"), "schemaVersion: 2\nname: helper\ndescription: Waits.\nwork: directory\nmessaging: none\nlaunch:\n  harness: claude\n  model: claude-test-1\n");
    writeFileSync(join(seed, "souls", "helper", "AGENTS.md"), "# helper\n");
  });
  const pack = repository("pack", (seed) => cpSync(OATS_PACKAGE, join(seed, "framework", "oats-package"), { recursive: true, verbatimSymlinks: true }));
  writeFileSync(join(base, "catalog.json"), JSON.stringify({ packages: { "oats.framework": { url: pack.url, ref: "framework/v1.32.0", path: "framework/oats-package",
    pair: { version: `1.32.0+${pack.commit.slice(0, 12)}`, commit: pack.commit } } } }));
  const dir = join(base, "acme"), bin = join(base, "bin");
  mkdirSync(dir); mkdirSync(bin, { recursive: true });
  writeFileSync(join(dir, "aweb-org.yaml"), `organization: acme.example\nrepositories: [${souls.url}]\nteams:\n  product: { souls: [helper] }\n`);
  writeFileSync(join(bin, "claude"), `#!/bin/sh\ncase " $* " in *" -p "*)\n${asked}\nesac\necho "$$ $*" >> starts.log\n${dies}\necho waiting\nexec sleep 900\n`);
  chmodSync(join(bin, "claude"), 0o755);
  const env = fixtureEnv(base, { extra: { OATS_HOME_DIR: join(base, "oats"), OATS_REMOTE_CACHE: join(base, "cache"), OATS_PACKAGE_CATALOG: join(base, "catalog.json"),
    TMUX_TMPDIR: tmux, OATS_TEST_LOGIN_SHELL: noLoginShell(base) } });
  env.PATH = `${bin}:${env.PATH}`;

  /** Runs the release's aweb → its exit code, its JSON answer and what it said beside it; `kill` ends it. */
  function begin(...args) {
    const child = spawn(AWEB, args, { cwd: dir, env, stdio: ["ignore", "pipe", "pipe"] });
    const run = { out: "", said: "", kill: () => child.kill("SIGKILL") };
    child.stdout.on("data", (chunk) => { run.out += chunk; });
    child.stderr.on("data", (chunk) => { run.said += chunk; });
    run.ended = new Promise((done) => child.once("close", (exit) => {
      let answer;
      try { answer = JSON.parse(run.out); } catch { answer = null; }
      done({ exit, answer, out: run.out, said: run.said });
    }));
    return run;
  }
  const aweb = (...args) => begin(...args).ended;
  async function done(...args) {
    const run = await aweb(...args);
    assert.equal(run.exit, 0, `aweb ${args.join(" ")}: ${run.out}${run.said}`);
    return run;
  }
  const alive = (pid) => { try { process.kill(pid, 0); return true; } catch { return false; } };

  // ---- an agent -----------------------------------------------------------------------------------
  const agents = [];
  async function agent(name, ...more) {
    await done("spawn", "helper", "--team", "product", "--name", name, ...more);
    const home = join(dir, "agents", "helper", "instances", name), log = join(home, "starts.log");
    const starts = () => (existsSync(log) ? readFileSync(log, "utf8").trim().split("\n") : []);
    for (const end = Date.now() + 20_000; !starts().length;) { assert.ok(Date.now() < end, `${name} does not run`); await sleep(50); }
    const it = {
      name, home, starts,
      pid: () => Number(starts().at(-1).split(" ")[0]),
      /** What Claude keeps of a conversation, in the folder that the start's own record names. */
      talks: (id, more = []) => {
        const history = nativeHistoryPath(home), receipt = readdirSync(history).find((file) => file !== "history.json" && file.endsWith(".json"));
        const folder = join(JSON.parse(readFileSync(join(history, receipt), "utf8")).locations[0], home.replace(/[^A-Za-z0-9]/g, "-"));
        mkdirSync(folder, { recursive: true });
        const rows = [{ type: "user", message: { role: "user", content: "hello" } }, ...more];
        writeFileSync(join(folder, `${id}.jsonl`), rows.map((row) => `${JSON.stringify({ cwd: home, sessionId: id, timestamp: new Date().toISOString(), ...row })}\n`).join(""));
      },
      /** What Claude's own hook writes when a turn starts or ends. */
      turn: (event) => {
        const file = join(home, ".oats", "turn.json");
        writeFileSync(`${file}.next`, JSON.stringify({ event, at: new Date().toISOString() }));
        renameSync(`${file}.next`, file);
      },
    };
    agents.push(it);
    return it;
  }
  /** Stops every agent, and removes all that this made. */
  async function ends() {
    for (const { name } of agents) await aweb("stop", name, "--no-recursive");
    assert.ok(agents.every((it) => !alive(it.pid())), "an agent of this run still runs");
    removeTmuxTmpdir(tmux);
    rmSync(base, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
  return { say, env, begin, aweb, done, alive, agent, ends };
}
