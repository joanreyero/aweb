import "../scripts/test-file-tmpdir.mjs";
// A start of an organisation's agent that is killed (SIGKILL) before it writes its record, at each step from the
// first moment of its home on, and the home that it leaves: the list says "failed", and a plain retire removes it,
// with the work tree and the branch that the start made. A start that is killed inside its hooks is in
// retire-after-interrupted-spawn.test.mjs. Every start and retire is the real CLI, on real Git.
import test from "node:test";
import assert from "node:assert/strict";
import { spawn as spawnChild, spawnSync } from "node:child_process";
import { cpSync, existsSync, lstatSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, symlinkSync, utimesSync, writeFileSync } from "node:fs";
import { basename, dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { CLI, git, v2Deployment } from "./helpers/v2-deployment.mjs";
import { startGated } from "./helpers/fs-gate-preload.mjs";
import { waitUntil } from "./helpers/host-fixture.mjs";
import { hasEarlierReceipt } from "../lib/retire-admission.mjs";

const OATS_PACKAGE = fileURLToPath(new URL("../oats-package", import.meta.url));
const MARKER = ".oats-rollback-incomplete.json";

/** An organisation with two souls: `helper` works in a folder of its home, `builder` in a work tree of the
 *  repository `souls`. A checkout runs the person's own Git filter, which holds it while `hold` exists. */
function organisation(t) {
  const fx = v2Deployment({ t }), bare = join(fx.base, "souls.git"), seed = join(fx.base, "souls"), dir = join(fx.base, "acme");
  const soul = (name, work) => {
    mkdirSync(join(seed, "souls", name), { recursive: true });
    writeFileSync(join(seed, "souls", name, "soul.yaml"), `schemaVersion: 2\nname: ${name}\ndescription: Test.\nwork: ${work}\nmessaging: none\n`);
    writeFileSync(join(seed, "souls", name, "AGENTS.md"), `# ${name}\n`);
  };
  soul("helper", "directory"); soul("builder", "worktree");
  writeFileSync(join(seed, ".gitattributes"), "*.txt filter=slow\n");
  for (const name of ["a", "b", "c"]) writeFileSync(join(seed, `${name}.txt`), `${name}\n`);
  git(fx.base, "init", "-q", "--bare", bare); git(seed, "init", "-q");
  git(seed, "add", "-A"); git(seed, "commit", "-qm", "souls"); git(seed, "push", "-q", bare, "HEAD:main");
  // The package that every agent of aweb takes, from this checkout.
  const pack = join(fx.base, "aweb.git"), packed = join(fx.base, "aweb");
  git(fx.base, "init", "-q", "--bare", pack); git(fx.base, "init", "-q", packed);
  cpSync(OATS_PACKAGE, join(packed, "framework", "oats-package"), { recursive: true, verbatimSymlinks: true });
  git(packed, "add", "-A"); git(packed, "commit", "-qm", "pair"); git(packed, "push", "-q", pack, "HEAD:main");
  const commit = git(packed, "rev-parse", "HEAD");
  writeFileSync(join(fx.base, "catalog.json"), JSON.stringify({ packages: { "oats.framework": { url: pathToFileURL(pack).href, ref: "framework/v1.32.0", path: "framework/oats-package", pair: { version: `1.32.0+${commit.slice(0, 12)}`, commit } } } }));
  mkdirSync(dir);
  writeFileSync(join(dir, "aweb-org.yaml"), `organization: acme.example\nrepositories: [${pathToFileURL(bare).href}]\nteams:\n  product: { souls: [helper, builder] }\n`);
  const clone = join(dir, "souls"), hold = join(fx.base, "hold");
  git(fx.base, "clone", "-q", bare, clone);
  writeFileSync(join(fx.base, "gitconfig"), `[filter "slow"]\n\tsmudge = \"if [ -e '${hold}' ]; then echo held >> '${hold}'; sleep 60; fi; cat\"\n`);
  const env = { ...fx.env, OATS_PACKAGE_CATALOG: join(fx.base, "catalog.json"), GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: join(fx.base, "gitconfig"), GIT_TERMINAL_PROMPT: "0" };
  const home = (soulName, name) => join(dir, "agents", soulName, "instances", name);
  const start = (soulName, name) => [CLI, "spawn", soulName, "--team", "product", "--name", name, "--no-launch", "--harness", "claude", "--json"];
  const oats = (...args) => {
    const r = spawnSync(process.execPath, [CLI, ...args, "--json"], { cwd: dir, env, encoding: "utf8" });
    const said = JSON.parse(r.stdout);
    return { exit: r.status, result: said.result ?? said, error: said.error };
  };
  const row = (name) => oats("status").result.agents.flatMap((agent) => agent.instances).find((each) => each.instance === name);
  /** The start of `name`, held at `gate` (fs-gate-preload.mjs), and then what `held` does, before it is killed. */
  const cutAt = async (soulName, name, gate, held = () => {}) => {
    const run = startGated(start(soulName, name), { cwd: dir, env, gateDir: join(fx.base, "gates", name), gates: [{ name: "step", ...gate }] });
    try {
      await run.waitGate("step", 60_000);
      held(run);
      run.child.kill("SIGKILL");
    } finally { await run.finish(); }
    return home(soulName, name);
  };
  const branches = () => git(clone, "branch", "--format=%(refname:short)").split("\n").filter((branch) => branch !== "main");
  const trees = () => git(clone, "worktree", "list", "--porcelain").split("\n").filter((line) => line.startsWith("worktree ")).length - 1;
  /** `name` reads failed, its plan can be shown, and a plain retire takes all of it away. */
  const retires = (soulName, name, step) => {
    const it = row(name);
    assert.deepEqual([it?.liveState, it?.running], ["failed", false], `${step}: ${JSON.stringify(it)}`);
    const plan = oats("retire", name, "--plan");
    assert.deepEqual([plan.exit, plan.result.instance], [0, name], `${step}: ${JSON.stringify(plan)}`);
    const done = oats("retire", name, "--plan-revision", plan.result.planRevision, "--idempotency-key", `key-${name}`);
    assert.deepEqual([done.exit, done.result.retired, done.result.removedDir], [0, name, true], `${step}: ${JSON.stringify(done)}`);
    assert.equal(existsSync(home(soulName, name)), false, step);
    assert.equal(row(name), undefined, step);
  };
  return { fx, env, dir, clone, hold, home, start, oats, row, cutAt, branches, trees, retires };
}

const starting = (home) => join(dirname(home), `.oats-starting-${basename(home)}.`);

test("a start that is killed before its record, at any step, leaves an agent that the list calls failed and a plain retire removes", async (t) => {
  const org = organisation(t);
  const busy = (name) => () => {
    assert.equal(org.row(name).spawnInProgress, true);
    for (const more of [[], ["--force"]]) assert.equal(org.oats("retire", name, ...more).error?.code, "E_LIFECYCLE_BUSY", `${name}: its start still runs`);
  };
  const at = (name) => org.home("helper", name);
  const steps = [
    ["marker", { fn: "renameSync", prefix: starting(at("marker")), when: "after" }, busy("marker")],
    ["copy", { fn: "renameSync", arg: 1, path: join(at("copy"), "AGENTS.md") }],
    ["stub", { fn: "renameSync", arg: 1, path: join(at("stub"), "instance.json"), when: "after" }, busy("stub")],
    ["work", { fn: "mkdirSync", path: join(at("work"), "work"), when: "after" }],
    ["unwritten", { fn: "renameSync", arg: 1, path: join(at("unwritten"), "instance.json"), nth: 2 }],
    ["written", { fn: "renameSync", arg: 1, path: join(at("written"), "instance.json"), nth: 2, when: "after" }],
  ];
  // Two at once: each is a whole start.
  const cut = async ([name, gate, held]) => {
    const home = await org.cutAt("helper", name, gate, held);
    if (name === "marker") assert.deepEqual(readdirSync(home), [MARKER]);
    else assert.ok(existsSync(join(home, MARKER)), `${name}: ${readdirSync(home)}`);
  };
  for (let i = 0; i < steps.length; i += 2) await Promise.all(steps.slice(i, i + 2).map(cut));
  for (const [name] of steps) org.retires("helper", name, name);
});

test("a home is there with its first file or not at all, and a start that stands still there takes nothing from the next one of its name", async (t) => {
  const org = organisation(t), at = (name) => org.home("helper", name);
  const beside = () => (existsSync(dirname(at("x"))) ? readdirSync(dirname(at("x"))).filter((file) => file.startsWith(".oats-starting-")) : []);
  const next = (name) => { const r = spawnSync(process.execPath, org.start("helper", name), { cwd: org.dir, env: org.env, encoding: "utf8" }); assert.equal(r.status, 0, r.stdout + r.stderr); };
  const steps = [["write", { fn: "writeFileSync", prefix: starting(at("write")) }], ["rename", { fn: "renameSync", prefix: starting(at("rename")) }]];

  // Held there, while a retire of the name and its next start run: that agent keeps every file.
  for (const [step, { fn }] of steps) {
    const name = `twice-${step}`, home = at(name);
    const run = startGated(org.start("helper", name), { cwd: org.dir, env: org.env, gateDir: join(org.fx.base, "gates", name), gates: [{ name: "step", fn, prefix: starting(home) }] });
    let whole;
    try {
      await run.waitGate("step", 60_000);
      org.oats("retire", name);
      assert.equal(existsSync(home), false, step);
      next(name);
      whole = readdirSync(home, { recursive: true }).sort();
    } finally { await run.finish(); }
    const said = JSON.parse((await run.done).stdout);
    assert.deepEqual([said.ok, said.error?.code, said.error?.details?.home], [false, "E_PLACEMENT_TAKEN", home], JSON.stringify(said));
    assert.deepEqual(readdirSync(home, { recursive: true }).sort(), whole, step);
    assert.deepEqual([org.row(name).liveState, beside()], ["stopped", []], step);
  }

  // Killed there: no agent, and the next start of the name clears what is left beside the homes.
  await Promise.all(steps.map(async ([name, gate]) => {
    assert.equal(existsSync(await org.cutAt("helper", name, gate, () => assert.equal(existsSync(at(name)), false, name))), false, name);
    assert.equal(org.row(name), undefined, name);
  }));
  assert.equal(beside().length, 2);
  for (const [name] of steps) next(name);
  assert.deepEqual(beside(), []);

  /** The answer's code of a start of `name` that is held before its first file, while `meanwhile` runs. */
  const beaten = async (name, meanwhile) => {
    const run = startGated(org.start("helper", name), { cwd: org.dir, env: org.env, gateDir: join(org.fx.base, "gates", name), gates: [{ name: "step", fn: "writeFileSync", prefix: starting(at(name)) }] });
    try { await run.waitGate("step", 60_000); meanwhile(); } finally { await run.finish(); }
    return JSON.parse((await run.done).stdout).error?.code;
  };
  // An empty folder there, which only an earlier version makes, is no free place either.
  assert.deepEqual([await beaten("older", () => mkdirSync(at("older"))), readdirSync(at("older")), beside()], ["E_PLACEMENT_TAKEN", [], []]);
  org.retires("helper", "older", "older");
  // Another soul's agent took the name: the home that was made for it goes again.
  const other = org.start("builder", "shared");
  assert.equal(await beaten("shared", () => assert.equal(spawnSync(process.execPath, other, { cwd: org.dir, env: org.env }).status, 0)), "E_INSTANCE_NAME_TAKEN");
  assert.deepEqual([existsSync(at("shared")), beside(), org.row("shared").liveState], [false, [], "stopped"]);
  // The folder of the homes became a link: nothing stays where it leads.
  const instances = dirname(at("x")), elsewhere = join(org.fx.base, "elsewhere");
  assert.equal(await beaten("moved", () => { renameSync(instances, elsewhere); symlinkSync(elsewhere, instances); }), "E_NO_CANONICAL_ROOT");
  assert.deepEqual([existsSync(join(elsewhere, "moved")), beside()], [false, []]);
});

test("a start that is killed while Git makes its work tree: a retire waits for that Git, and then removes the tree and the branch", async (t) => {
  const org = organisation(t), at = (name) => org.home("builder", name);
  // Before Git ran, and once the tree is whole and the record is not written.
  await Promise.all([
    org.cutAt("builder", "before", { fn: "renameSync", arg: 1, path: join(at("before"), MARKER), when: "after" }),
    org.cutAt("builder", "whole", { fn: "renameSync", arg: 1, path: join(at("whole"), "instance.json"), nth: 2 }),
  ]);
  assert.deepEqual([org.trees(), org.branches().length, existsSync(join(at("whole"), "work", "c.txt"))], [1, 1, true]);
  // As it is when Git has made the branch and no tree yet.
  const { branch, baseOid } = JSON.parse(readFileSync(join(at("before"), MARKER), "utf8")).inProgress;
  git(org.clone, "branch", branch, baseOid);
  // Git makes no tree, and the start is killed while it takes its home back.
  const undone = startGated(org.start("builder", "undone"), { cwd: org.dir, env: org.env, gateDir: join(org.fx.base, "gates", "undone"), gates: [
    { name: "tree", fn: "renameSync", arg: 1, path: join(at("undone"), MARKER), when: "after" }, { name: "taken-back", fn: "rmSync", path: join(at("undone"), ".oats") }] });
  try {
    await undone.waitGate("tree", 60_000);
    mkdirSync(join(at("undone"), "work"));
    writeFileSync(join(at("undone"), "work", "in-the-way"), "");
    undone.release("tree");
    await undone.waitGate("taken-back", 60_000);
    assert.equal(existsSync(join(at("undone"), "AGENTS.md")), false);
    undone.child.kill("SIGKILL");
  } finally { await undone.finish(); }

  writeFileSync(org.hold, "");
  const child = spawnChild(process.execPath, org.start("builder", "checkout"), { cwd: org.dir, env: org.env, stdio: "ignore", detached: true });
  const ended = new Promise((done) => child.on("close", done));
  org.fx.beforeCleanup(() => { try { process.kill(-child.pid, "SIGKILL"); } catch { /* gone */ } });
  await waitUntil(() => readFileSync(org.hold, "utf8") !== "", "Git's checkout", 60_000);
  child.kill("SIGKILL");
  await ended;
  const early = org.oats("retire", "checkout");
  assert.equal(early.exit, 1, JSON.stringify(early));
  assert.match(early.error.message, /a process works in this home/);
  assert.equal(existsSync(join(at("checkout"), MARKER)), true, "the home is kept while Git writes in it");
  process.kill(-child.pid, "SIGKILL");
  rmSync(org.hold);
  await waitUntil(() => { try { process.kill(-child.pid, 0); return false; } catch { return true; } }, "the end of that Git");
  assert.match(git(org.clone, "worktree", "list", "--porcelain"), /^locked initializing$/m, "Git leaves the tree locked");
  assert.deepEqual([org.trees(), org.branches().length], [2, 3]);

  for (const name of ["undone", "before", "whole", "checkout"]) org.retires("builder", name, name);
  assert.deepEqual([org.trees(), org.branches()], [0, []], "no tree and no branch is left");
});

test("a start whose work tree fails, and that lives on, takes back the branch that it made and no other", async (t) => {
  const org = organisation(t), at = (name) => org.home("builder", name), hook = join(org.clone, ".git", "hooks", "post-checkout");
  const whole = (name) => { const r = spawnSync(process.execPath, org.start("builder", name), { cwd: org.dir, env: org.env, encoding: "utf8" }); return { exit: r.status, error: JSON.parse(r.stdout).error }; };
  /** The start of `name`, held after its last write before Git, while `meanwhile` runs. */
  const fails = async (name, meanwhile = () => {}, left = null) => {
    const run = startGated(org.start("builder", name), { cwd: org.dir, env: org.env, gateDir: join(org.fx.base, "gates", name), gates: [{ name: "tree", fn: "renameSync", arg: 1, path: join(at(name), MARKER), when: "after" }] });
    try { await run.waitGate("tree", 60_000); meanwhile(JSON.parse(readFileSync(join(at(name), MARKER), "utf8")).inProgress); } finally { await run.finish(); }
    const { error } = JSON.parse((await run.done).stdout);
    assert.match(error?.message ?? "", /^git worktree add/, name);
    assert.deepEqual([error.message.split("rollback INCOMPLETE — clean up manually: ")[1] ?? null, error.details?.unconfirmed ?? false], [left, left !== null], error.message);
    assert.equal(existsSync(at(name)), false, name);
  };
  // Git makes the branch, and no tree.
  await fails("filled", () => { mkdirSync(join(at("filled"), "work")); writeFileSync(join(at("filled"), "work", "in-the-way"), ""); });
  assert.deepEqual([org.trees(), org.branches()], [0, []]);
  // It makes both, and a hook of the repository fails.
  mkdirSync(dirname(hook), { recursive: true });
  writeFileSync(hook, "#!/bin/sh\nexit 1\n", { mode: 0o755 });
  await fails("hooked");
  assert.deepEqual([org.trees(), org.branches()], [0, []]);
  // What Git does not take away again is said.
  writeFileSync(hook, "#!/bin/sh\ngit worktree lock .\nexit 1\n");
  await fails("locked", undefined, `git worktree ${join(at("locked"), "work")}: still registered`);
  assert.deepEqual([org.trees(), org.branches()], [1, []]);
  rmSync(hook);
  git(org.clone, "worktree", "remove", "--force", "--force", join(at("locked"), "work"));
  // Somebody else makes the branch in that moment, at the same commit.
  let theirs;
  await fails("taken", ({ branch, baseOid }) => { theirs = branch; git(org.clone, "branch", branch, baseOid); });
  assert.deepEqual([org.trees(), org.branches()], [0, [theirs]], "the branch of somebody else stays");

  for (const name of ["filled", "hooked"]) assert.equal(whole(name).exit, 0, "the next start of the name");
  assert.equal(whole("taken").error?.code, "E_BRANCH_EXISTS");
});

test("a start of a reused name that is killed right after its home is there is retired, and a receipt that may be the home's own stays", async (t) => {
  const org = organisation(t), at = (name) => org.home("helper", name);
  const receipts = join(dirname(at("again")), ".oats-retirement", "baselines");
  const receipt = (name) => { const found = readdirSync(receipts).map((file) => join(receipts, file)).filter((path) => JSON.parse(readFileSync(path, "utf8")).home.endsWith(`/${name}`)); return found[0]; };
  assert.equal(spawnSync(process.execPath, org.start("helper", "again"), { cwd: org.dir, env: org.env }).status, 0);
  assert.equal(org.oats("retire", "again").exit, 0);
  const home = at("again"), marker = join(home, MARKER), kept = receipt("again");
  const refused = (what, code = "E_WORK_INSPECTION_FAILED", name = "again") => {
    const path = receipt(name), before = readFileSync(path, "utf8");
    for (const more of [[], ["--force"]]) {
      const answer = org.oats("retire", name, ...more);
      assert.deepEqual([answer.exit, answer.error?.code, existsSync(at(name))], [1, code, true], `${what} ${more}: ${JSON.stringify(answer)}`);
      assert.equal(readFileSync(path, "utf8"), before, what);
    }
  };
  /** The JSON file at `path` as `edit` changes it, while `during` runs: as old as it was, or written `at`. */
  const edited = (path, edit, during, at) => {
    const text = readFileSync(path, "utf8"), value = JSON.parse(text), { atime, mtime } = lstatSync(path);
    edit(value); writeFileSync(path, JSON.stringify(value)); utimesSync(path, atime, at ?? mtime);
    during(); writeFileSync(path, text); utimesSync(path, atime, mtime);
  };
  await org.cutAt("helper", "again", { fn: "renameSync", prefix: starting(home), when: "after" }, () => refused("its start runs", "E_LIFECYCLE_BUSY"));
  assert.deepEqual([readdirSync(home), existsSync(kept)], [[MARKER], true]);

  writeFileSync(join(home, "notes.md"), "mine\n");
  refused("the home holds more than its first file");
  rmSync(join(home, "notes.md"));
  edited(marker, (value) => { value.cleanup.outstanding.directory = true; }, () => refused("the marker owes something"));
  // A process that runs, and whose start the marker does not name: --force goes on, and the receipt stays.
  edited(marker, (value) => { value.inProgress = { pid: process.pid, startedAt: value.inProgress.startedAt }; }, () => {
    assert.equal(org.oats("retire", "again").error?.code, "E_LIFECYCLE_BUSY");
    assert.equal(org.oats("retire", "again", "--force").error?.code, "E_WORK_INSPECTION_FAILED");
    assert.equal(existsSync(kept), true);
  });
  const { ino, birthtimeNs } = lstatSync(home, { bigint: true });
  edited(kept, (value) => { delete value.directoryRoots; }, () => refused("the receipt records no folder"));
  edited(kept, (value) => { Object.assign(value.directoryRoots.home, { dev: 1, ino: Number(ino), birthtimeNs: String(birthtimeNs) }); }, () => refused("the receipt records this folder, on a volume that was mounted again"));
  edited(kept, (value) => { value.directoryRoots.home.ino = Number(ino); delete value.directoryRoots.home.birthtimeNs; }, () => refused("the same inode, and no time of birth"));
  edited(kept, () => {}, () => refused("the receipt is not older than the start"), new Date(JSON.parse(readFileSync(marker, "utf8")).inProgress.startedAt));

  // A home that was whole once: its start wrote its own receipt, and of the home the marker alone is left.
  await org.cutAt("helper", "once", { fn: "renameSync", arg: 1, prefix: receipts, when: "after" });
  for (const file of readdirSync(at("once"))) if (file !== MARKER) rmSync(join(at("once"), file), { recursive: true });
  const { outstanding, capabilityRuntime } = JSON.parse(readFileSync(join(at("once"), MARKER), "utf8")).cleanup;
  assert.deepEqual([outstanding, capabilityRuntime], [{ hooks: [], git: [] }, []], "its marker owes nothing");
  const own = (what, edit) => edited(receipt("once"), (value) => edit(value.directoryRoots.home), () => refused(what, "E_WORK_INSPECTION_FAILED", "once"));
  own("the home was whole once", () => {});
  // Where the system refuses `statx`, Node gives the last change of the home as its birth.
  own("its own receipt, with another time of birth", (folder) => { folder.birthtimeNs = "1"; });
  own("its own receipt, on a volume that numbers its inodes anew", (folder) => { folder.ino += 1; });

  // An inode that the volume gave again is another folder by its time of birth.
  edited(kept, (value) => { value.directoryRoots.home.ino = Number(ino); }, () => {
    if (birthtimeNs !== 0n) assert.equal(hasEarlierReceipt(home), true);
  });
  assert.equal(hasEarlierReceipt(home), true);
  org.retires("helper", "again", "again");
  assert.equal(existsSync(kept), false);
});

test("a start that is killed while Git writes the first files of its work tree: a retire removes the tree, and keeps one that holds a file", async (t) => {
  const org = organisation(t), at = (name) => org.home("builder", name), work = (name) => join(at(name), "work");
  // No hook of Git's runs between these writes. So the start is cut before its Git, a real Git makes the tree, and
  // what Git writes after the moment of the kill is taken away again: its entry's HEAD is the last (Git 2.56).
  const entry = ["locked", "gitdir", "commondir"], moments = { folder: [entry.slice(0, 1), []], entry: [entry.slice(0, 2), []], gitfile: [entry, [".git"]], filled: [entry, [".git"]] };
  const cut = async (name) => {
    await org.cutAt("builder", name, { fn: "renameSync", arg: 1, path: join(at(name), MARKER), when: "after" });
    const { branch } = JSON.parse(readFileSync(join(at(name), MARKER), "utf8")).inProgress;
    git(org.clone, "worktree", "add", "-q", "-b", branch, work(name));
    const admin = readFileSync(join(work(name), ".git"), "utf8").slice("gitdir: ".length).trim(), [kept, files] = moments[name];
    writeFileSync(join(admin, "locked"), "initializing");
    for (const [folder, keep] of [[admin, kept], [work(name), files]]) for (const file of readdirSync(folder)) if (!keep.includes(file)) rmSync(join(folder, file), { recursive: true });
  };
  await Promise.all(["folder", "entry"].map(cut));
  await Promise.all(["gitfile", "filled"].map(cut));
  assert.equal(org.branches().length, 4);

  // A file that somebody wrote there is nowhere else.
  const notes = join(work("filled"), "notes.md");
  writeFileSync(notes, "mine\n");
  const kept = org.oats("retire", "filled");
  assert.deepEqual([kept.exit, kept.result.removedDir, readFileSync(notes, "utf8")], [1, false, "mine\n"], JSON.stringify(kept));
  assert.match(kept.result.rollbackIncomplete[0], /its admin entry is missing; the directory is kept/);
  assert.equal(org.oats("retire", "filled", "--force").error?.code, "E_WORK_PRESERVATION_FAILED");
  rmSync(notes);

  for (const name of Object.keys(moments)) org.retires("builder", name, name);
  assert.deepEqual([org.trees(), org.branches()], [0, []], "no tree and no branch is left");
});

test("a retire removes an empty folder only as the home of a soul of the organisation, by its name", async (t) => {
  const org = organisation(t), elsewhere = join(org.fx.base, "elsewhere"), instances = dirname(org.home("helper", "x"));
  assert.equal(spawnSync(process.execPath, org.start("helper", "whole"), { cwd: org.dir, env: org.env }).status, 0);
  const refused = (code, folder, ...args) => {
    const answer = org.oats("retire", ...args);
    assert.deepEqual([answer.exit, answer.error?.code, existsSync(folder)], [1, code, true], `${args.join(" ")}: ${JSON.stringify(answer)}`);
  };
  const make = (path) => { mkdirSync(path, { recursive: true }); return path; };

  // A path that the caller names: --home only says which of the name's homes, and a name is no path.
  const outside = make(join(elsewhere, "helper", "instances", "outside"));
  refused("E_SESSION_UNKNOWN", outside, "outside", "--home", outside);
  refused("E_SESSION_UNKNOWN", outside, "../../../../elsewhere/helper/instances/outside");
  const empty = make(join(instances, "empty"));
  refused("E_HOME_MISMATCH", outside, "empty", "--home", outside);
  // Beside the instances folders of the organisation, and not in one.
  refused("E_SESSION_UNKNOWN", make(join(org.dir, "agents", "helper", "beside")), "beside");
  // A link, of the home and of the folder that holds the homes.
  symlinkSync(outside, join(instances, "linked"));
  refused("E_SESSION_UNKNOWN", outside, "linked");
  make(join(org.dir, "agents", "moved", "soul"));
  cpSync(join(org.dir, "agents", "helper", "soul", "soul.yaml"), join(org.dir, "agents", "moved", "soul", "soul.yaml"));
  symlinkSync(join(elsewhere, "helper", "instances"), join(org.dir, "agents", "moved", "instances"));
  refused("E_UNIDENTIFIED_INSTANCE_HOME", outside, "outside");
  // A folder of no soul of the organisation.
  const nobody = make(join(org.dir, "agents", "nobody", "instances", "stray"));
  refused("E_UNIDENTIFIED_INSTANCE_HOME", nobody, "stray");
  // A folder that is not empty, and a home that was whole once: what it made outside may still be there.
  const file = join(make(join(instances, "filled")), "notes.md");
  writeFileSync(file, "mine\n");
  refused("E_UNIDENTIFIED_INSTANCE_HOME", file, "filled");
  const whole = org.home("helper", "whole");
  for (const entry of readdirSync(whole)) rmSync(join(whole, entry), { recursive: true, force: true });
  refused("E_UNIDENTIFIED_INSTANCE_HOME", whole, "whole");
  // Outside an organisation's directory nothing changed.
  renameSync(join(org.dir, "aweb-org.yaml"), join(org.dir, "away.yaml"));
  writeFileSync(join(org.dir, "oats-local.yaml"), "");
  const plain = org.oats("retire", "empty");
  assert.deepEqual([plain.exit, existsSync(empty)], [1, true], JSON.stringify(plain));
  rmSync(join(org.dir, "oats-local.yaml"));
  renameSync(join(org.dir, "away.yaml"), join(org.dir, "aweb-org.yaml"));

  // Until it is removed, the list and a start say what to do.
  assert.equal(org.row("empty").liveState, "failed");
  const listed = spawnSync(process.execPath, [CLI, "status"], { cwd: org.dir, env: org.env, encoding: "utf8" });
  assert.match(listed.stdout + listed.stderr, /• empty {2}FAILED {2}its start or its removal did not finish: run `oats retire empty`/);
  assert.equal(org.oats("start", "empty").error?.code, "E_INSTANCE_RETIRING");
  assert.equal(org.oats("retire", "empty").result.removedDir, true);
  assert.deepEqual([existsSync(empty), existsSync(outside)], [false, true]);
});
