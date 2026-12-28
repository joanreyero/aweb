import "../scripts/test-file-tmpdir.mjs";
// aweb.messaging's stream bridge (lib/stream-bridge.mjs) with the real aweb client against the real
// server and registry, for a mail that gives a message of the person back to the agent they wrote to.
// cli/go/aweb/cmd/aweb TestStreamBridgeOnAMessageThatCameBackOnTheRealStack makes the world and runs
// this file. Only Claude is a stand-in.
import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { EventEmitter } from "node:events";
import { chmodSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { PassThrough } from "node:stream";
import { passedNotice, runBridge } from "../oats-package/capabilities/aweb-messaging/lib/stream-bridge.mjs";
import { CLAUDE } from "./helpers/stand-in-claude.mjs";

const WORLD = JSON.parse(process.env.AWEB_STREAM_BRIDGE_WORLD || "null");
if (!WORLD) throw new Error("this file is run by cli/go/aweb/cmd/aweb TestStreamBridgeOnAMessageThatCameBackOnTheRealStack, which sets AWEB_STREAM_BRIDGE_WORLD");
const CLIENT_ENV = { ...process.env, ...WORLD.env };

test("the agent gets whose words came back, and their thread says first that the message is back", async (t) => {
  const dir = realpathSync(mkdtempSync(join(tmpdir(), "stream-bridge-")));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "claude"), CLAUDE);
  chmodSync(join(dir, "claude"), 0o755);
  writeFileSync(join(dir, "turns.json"), JSON.stringify([[{ type: "message_start", message: {} }, { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: "[no reply]" } }]]));
  const stdout = new PassThrough(), stderr = new PassThrough();
  let shown = "";
  for (const stream of [stdout, stderr]) stream.on("data", (chunk) => { shown += chunk; });
  const env = { ...CLIENT_ENV, STAND_IN_DIR: dir, AWEB_STREAM_CLAUDE: join(dir, "claude"), AWEB_STANDING_CLIENT: WORLD.client, AWEB_STANDING_IDENTITY_HOME: WORLD.seat };
  // The wait is longer than in use: this machine may be loaded, and the time limit has its own test.
  const signals = new EventEmitter(), stop = setTimeout(() => signals.emit("SIGTERM"), 60_000);
  const status = await runBridge({ argv: ["--", ""], env, cwd: dirname(WORLD.seat), io: { stdin: new PassThrough(), stdout, stderr }, signals, passedWaitMs: 20_000 });
  clearTimeout(stop);
  assert.equal(status, 0, shown);
  const given = readFileSync(join(dir, "claude-turns.jsonl"), "utf8").trim().split("\n").map((line) => JSON.parse(line).message.content);
  assert.equal(given.length, 1, shown);
  assert.match(given[0], new RegExp(`message_id="${WORLD.back}"[^>]* thread_act="pass"[^>]*>\nNote of the agent that passed this on: It is your count\\.\n\nIs the sum right\\?\n</channel>\n`), given[0]);
  const notice = given[0].slice(given[0].indexOf('<channel source="aweb" type="channel" notice="passed_words">')), at = /, on \d{4}-\d\d-\d\d at \d\d:\d\d UTC: /.exec(notice)?.[0];
  assert.equal(notice, passedNotice(`The first line is chief's own note. The rest was written by the person you answer to, verified${at}message ${WORLD.message} of thread ${WORLD.thread}. chief gave it back to you: answer it in that thread, or pass this mail to another place.`));

  const r = spawnSync(WORLD.client, ["--identity-home", WORLD.seat, "mail", "show", "--conversation-id", WORLD.thread, "--json"], { env: CLIENT_ENV, encoding: "utf8", timeout: 60_000 });
  const bodies = JSON.parse(r.stdout).messages.sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at)).map((m) => m.body.trimEnd());
  assert.deepEqual(bodies, ["I start.", "parent: none", "task: none", "Is the sum right?", "state: read\npassed: agent:chief", `state: read\npassed: thread:${WORLD.thread}`]);
});
