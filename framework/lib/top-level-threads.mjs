/** lib/top-level-threads.mjs — feature top-level-threads: whether an agent may hold top-level threads
 *  with the person (threads with no parent thread: its team's coordinator does). It is a fact of the
 *  agent's soul, `threads: { topLevel: true }` in its soul.yaml (docs/soul.schema.json refuses any other
 *  value, and any other key under `threads:`).
 *
 *  The kernel records it in the home's instance.json at spawn, from the soul it spawned
 *  (`topLevelThreads: true`, absent when false), and `oats instance upgrade` rewrites it when the soul
 *  moved (lib/instance-upgrade.mjs), so the value is always that of the instance's recorded soul. Every
 *  `oats status --json` instance row says it as a boolean (lib/instance-listing.mjs); a home without the
 *  record reads false. It is a fact for the apps that show threads, never a permission: no client
 *  enforces it, and like the colour it is a record in the agent's own home. A leaf: status loads it. */
export const TOP_LEVEL_THREADS_FEATURE = "top-level-threads";

/** Whether a soul definition (a soul.yaml value) says its agents may hold top-level threads. */
export const soulHoldsTopLevelThreads = (definition) => definition?.threads?.topLevel === true;

/** Whether an instance record (instance.json) says so: exactly `true`, anything else false. */
export const recordedTopLevelThreads = (meta) => meta?.topLevelThreads === true;

/** The instance record's field for `value`: `{ topLevelThreads: true }` when true, else nothing, so a
 *  home whose soul does not declare it records nothing new. */
export const topLevelThreadsRecord = (value) => (value === true ? { topLevelThreads: true } : {});
