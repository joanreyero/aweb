import "../scripts/test-file-tmpdir.mjs";
// Feature top-level-threads (task-h13-06): a soul says that its agents may hold top-level threads with the
// person, `threads: { topLevel: true }` in its soul.yaml (lib/top-level-threads.mjs). The kernel records it
// in the home at spawn, `oats instance upgrade --members` rewrites it when the soul moved, and every
// `status --json` instance row says it as a boolean.
//
// What is pinned here:
// - the schema: true, false, `{}` and absent are valid; any other value, and any other key under
//   `threads:`, are refused as every bad soul key is, at a path that names the soul and the key;
// - spawn: instance.json records `topLevelThreads: true` only for a soul that declares it;
// - status: `topLevelThreads` on every instance row, true or false, and only exactly `true` in the
//   record reads true; the text roster does not change;
// - the souls answer: `topLevelThreads: true` on a soul that declares it, absent otherwise;
// - upgrade: the record follows the soul when it moved (on and off), and an undo restores it.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { v2Deployment, git } from "./helpers/v2-deployment.mjs";
import { briefingCore } from "./helpers/briefing-core.mjs";
import { contentDigest } from "../lib/remote.mjs";
import { writeLock } from "../lib/packages.mjs";
import { planUpgrade, applyUpgrade } from "../lib/instance-upgrade.mjs";
import { validateSoul } from "../lib/workspace.mjs";
import { KERNEL_FEATURES } from "../lib/kernel-features.mjs";
import { TOP_LEVEL_THREADS_FEATURE, recordedTopLevelThreads, soulHoldsTopLevelThreads, topLevelThreadsRecord } from "../lib/top-level-threads.mjs";

const json = (p) => JSON.parse(readFileSync(p, "utf8"));
function okResult(r, what) {
  assert.equal(r.status, 0, `${what}: ${r.stdout}${r.stderr}`);
  const j = JSON.parse(r.stdout.trim());
  assert.equal(j.ok, true, `${what}: ${r.stdout}`);
  return j.result;
}
/** status --json answers its document bare, not in an envelope: the row of `name`. */
function statusRow(fx, name) {
  const r = fx.cli(["status", "--json"]);
  assert.equal(r.status, 0, r.stderr);
  return JSON.parse(r.stdout).agents.flatMap((a) => a.instances).find((i) => i.instance === name);
}
const SOUL = { schemaVersion: 2, name: "coord", description: "x", work: "directory" };

test("the feature is listed, and the helpers read exactly true", () => {
  assert.equal(TOP_LEVEL_THREADS_FEATURE, "top-level-threads");
  assert.ok(KERNEL_FEATURES.includes(TOP_LEVEL_THREADS_FEATURE));
  assert.equal(soulHoldsTopLevelThreads({ threads: { topLevel: true } }), true);
  for (const definition of [undefined, null, {}, { threads: {} }, { threads: { topLevel: false } }, { threads: { topLevel: "true" } }, { threads: true }]) {
    assert.equal(soulHoldsTopLevelThreads(definition), false, JSON.stringify(definition));
  }
  assert.equal(recordedTopLevelThreads({ topLevelThreads: true }), true);
  for (const meta of [undefined, null, {}, { topLevelThreads: false }, { topLevelThreads: "true" }, { topLevelThreads: 1 }]) {
    assert.equal(recordedTopLevelThreads(meta), false, JSON.stringify(meta));
  }
  assert.deepEqual(topLevelThreadsRecord(true), { topLevelThreads: true });
  assert.deepEqual(topLevelThreadsRecord(false), {});
});

test("soul.yaml threads: true, false, {} and absent are valid; any other value or key is refused at its path", () => {
  for (const threads of [{ topLevel: true }, { topLevel: false }, {}, undefined]) {
    assert.deepEqual(validateSoul(threads === undefined ? SOUL : { ...SOUL, threads }), [], JSON.stringify(threads));
  }
  const problems = (threads) => validateSoul({ ...SOUL, threads });
  assert.deepEqual(problems({ topLevel: "yes" }), [{ path: "/threads/topLevel", message: "expected boolean, got string" }]);
  assert.deepEqual(problems({ topLevel: null }), [{ path: "/threads/topLevel", message: "expected boolean, got null" }]);
  assert.deepEqual(problems({ topLevel: true, parent: "x" }), [{ path: "/threads/parent", message: "unknown property \"parent\"" }]);
  assert.deepEqual(problems(true), [{ path: "/threads", message: "expected object, got boolean" }]);
  assert.deepEqual(problems(null), [{ path: "/threads", message: "expected object, got null" }]);
});

test("a soul with a bad threads value is not listed or spawned; the problem names the soul and the key", (t) => {
  const fx = v2Deployment({ t, souls: { odd: { soul: { threads: { topLevel: "yes" } } }, extra: { soul: { threads: { topLevel: true, parent: "x" } } }, dev: {} } });
  const souls = okResult(fx.cli(["souls", "--json"]), "souls");
  for (const [name, key] of [["odd", "topLevel"], ["extra", "parent"]]) {
    assert.equal(souls.souls.some((s) => s.name === name), false, `${name} is not listed`);
    const problem = souls.problems.find((p) => JSON.stringify(p).includes(`souls/${name}/soul.yaml`));
    assert.ok(problem, JSON.stringify(souls.problems));
    assert.match(problem.path, new RegExp(`^souls/${name}/soul\\.yaml#/threads/${key}$`), JSON.stringify(problem));
    const spawn = fx.cli(["spawn", name, "--purpose", "x", "--no-launch", "--json"]);
    assert.notEqual(spawn.status, 0, `${name} is not spawned`);
    assert.match(spawn.stdout, new RegExp(`souls/${name}/soul\\.yaml#/threads/${key}`), `${name}: the refusal names the soul and the key: ${spawn.stdout}`);
  }
});

test("spawn records the soul's value; every status row says it as a boolean; the souls answer marks the soul", (t) => {
  const fx = v2Deployment({ t, souls: { coord: { soul: { threads: { topLevel: true } } }, plain: { soul: { threads: { topLevel: false } } }, empty: { soul: { threads: {} } }, dev: {} } });
  const rows = Object.fromEntries(okResult(fx.cli(["souls", "--json"]), "souls").souls.map((s) => [s.name, s]));
  assert.equal(rows.coord.topLevelThreads, true);
  for (const name of ["plain", "empty", "dev"]) assert.equal(Object.hasOwn(rows[name], "topLevelThreads"), false, name);

  const spawned = {};
  for (const soul of ["coord", "plain", "empty", "dev"]) {
    const result = okResult(fx.cli(["spawn", soul, "--purpose", "t", "--no-launch", "--json"]), `spawn ${soul}`);
    spawned[soul] = result;
    const meta = json(join(result.home, "instance.json"));
    if (soul === "coord") assert.equal(meta.topLevelThreads, true, "recorded when true");
    else assert.equal(Object.hasOwn(meta, "topLevelThreads"), false, `${soul}: nothing recorded when false`);
  }
  for (const [soul, expected] of [["coord", true], ["plain", false], ["empty", false], ["dev", false]]) {
    assert.equal(statusRow(fx, spawned[soul].instance).topLevelThreads, expected, soul);
  }
  // Only exactly `true` in the record reads true; a home without the record (spawned before) reads false.
  const devMeta = join(spawned.dev.home, "instance.json");
  for (const value of ["true", 1, null]) {
    writeFileSync(devMeta, JSON.stringify({ ...json(devMeta), topLevelThreads: value }));
    assert.equal(statusRow(fx, spawned.dev.instance).topLevelThreads, false, JSON.stringify(value));
  }
  // The text roster does not change.
  const text = fx.cli(["status"]);
  assert.equal(text.status, 0, text.stderr);
  assert.doesNotMatch(text.stdout, /top-?level|topLevel/i);
});

const CORE_PACKAGE = {
  "core-package/oats-package.json": { json: { package: "acme.core", version: "1.0.0", capabilities: ["capabilities/oats.core"] } },
  "core-package/capabilities/oats.core/oats.json": { json: { capability: "oats.core", ...briefingCore()["oats.core"].manifest, description: "Fixture core: the work briefing alone" } },
  ...Object.fromEntries(Object.entries(briefingCore()["oats.core"].files).map(([rel, text]) => ["core-package/capabilities/oats.core/" + rel, text])),
};
const devSoul = (extra = {}) => ({ schemaVersion: 2, name: "dev", description: "dev fixture soul.", work: "directory", capabilities: { "oats.core": { from: "package" } }, ...extra });

/** The members-upgrade fixture of test/instance-upgrade-members.test.mjs: one `dev` soul, its core from a package. */
function memberFixture(t) {
  const fx = v2Deployment({ t, souls: { dev: { soul: { work: "directory", capabilities: { "oats.core": { from: "package" } } } } }, files: CORE_PACKAGE });
  fx.commit({ "oats-workspace.yaml": { yaml: { schemaVersion: 2, name: "fixture", members: [fx.ref], defaults: { knowledge: "none", messaging: "none", tasks: "none" }, packages: { "acme.core": `git:${fx.key}@main` } } } });
  const commit = git(fx.member, "rev-parse", "HEAD");
  writeLock(fx.dep, { lockfileVersion: 3, packages: { "acme.core": { source: `git:${fx.key}@main`, url: fx.ref, path: "core-package", version: "1.0.0", commit, integrity: contentDigest(join(fx.member, "core-package")), capabilities: ["oats.core"] } } });
  return fx;
}
async function upgrade(fx, opts, key) {
  const plan = await fx.inEnv(() => planUpgrade(fx.dep, fx.root, "seat", { remoteOptions: fx.remoteOptions, ...opts }));
  assert.equal(plan.soul.moved, true, key);
  const receipt = await fx.inEnv(() => applyUpgrade(fx.dep, fx.root, "seat", { remoteOptions: fx.remoteOptions, ...opts, planRevision: plan.planRevision, idempotencyKey: key }));
  assert.equal(receipt.status, "complete", key);
}

test("instance upgrade --members: the record follows the moved soul, on and off; an undo restores it", async (t) => {
  const fx = memberFixture(t);
  const { home } = await fx.spawn("dev", { name: "seat", noLaunch: true });
  const record = () => json(join(home, "instance.json"));
  assert.equal(Object.hasOwn(record(), "topLevelThreads"), false);
  assert.equal(statusRow(fx, "seat").topLevelThreads, false);

  fx.commit({ "souls/dev/soul.yaml": { yaml: devSoul({ threads: { topLevel: true } }) } });
  await upgrade(fx, { members: true }, "on");
  assert.equal(record().topLevelThreads, true, "the refreshed soul's value");
  assert.equal(statusRow(fx, "seat").topLevelThreads, true);

  await upgrade(fx, { undo: true }, "undo-on");
  assert.equal(Object.hasOwn(record(), "topLevelThreads"), false, "the undo restores the previous home's record");
  assert.equal(statusRow(fx, "seat").topLevelThreads, false);

  await upgrade(fx, { members: true }, "on-again");
  assert.equal(record().topLevelThreads, true);
  fx.commit({ "souls/dev/soul.yaml": { yaml: devSoul({ threads: { topLevel: false } }) } });
  await upgrade(fx, { members: true }, "off");
  assert.equal(Object.hasOwn(record(), "topLevelThreads"), false, "a soul that no longer declares it clears the record");
  assert.equal(statusRow(fx, "seat").topLevelThreads, false);

  // A move that leaves the soul's threads alone keeps the record.
  fx.commit({ "souls/dev/soul.yaml": { yaml: devSoul({ threads: { topLevel: true } }) } });
  await upgrade(fx, { members: true }, "on-third");
  fx.commit({ "souls/dev/AGENTS.md": "# Dev, the body moved\n" });
  await upgrade(fx, { members: true }, "body-only");
  assert.equal(record().topLevelThreads, true, "kept");
});
