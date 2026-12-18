## Added

- **`aweb spawn --for-thread <conversation_id>`** prepends a parent-thread
  block at the top of the spawned agent's task (naming the parent thread ID,
  the exact `aweb mail send ... --parent <conversation_id>` command, and the
  rule not to open a thread with the person without `--parent`), and sends the
  `starting: <name> | <title>` quiet line in `<conversation_id>` once the spawn
  succeeds. A failed spawn sends nothing; `--preview` shows the block and the
  line it would send without sending anything. Without `--for-thread`, `aweb
  spawn` behaves unchanged.
