#!/usr/bin/env node
// Claude's `PostToolUse` hook behind the stream bridge (lib/mail-waits.mjs says what it does):
//   node mail-waits.mjs <home>/.aweb-stream/waiting
// It always ends with exit 0, and gives up after its own limit.
import { TIME_LIMIT_MS, main } from "../lib/mail-waits.mjs";

setTimeout(() => process.exit(0), TIME_LIMIT_MS).unref();
process.on("uncaughtException", () => process.exit(0));
main();
