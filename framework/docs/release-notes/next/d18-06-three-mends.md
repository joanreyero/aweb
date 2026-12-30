## Added

- **`undoable: true` in the plan of `oats instance upgrade`**, when the home's
  last move can be undone now, and **`undo: "gone"` in a row of `oats instance
  renew`**, when the renewal ended that. Both were so before, and nothing said it
  ([New rules while an agent runs](../upgrading.md#new-rules-while-an-agent-runs)).
- **`staysStopped: true` in the answer of `oats instance rest <instance>`**, for
  an agent that does not run and that no restart brings back.

## Fixed

- **A stop by a person always holds against a quiet restart.** A stop that came
  between two steps of the restart, or within two minutes of one that died, was
  taken for the restart's own, and the agent was started again. The restart's own
  stop and start now say what they are (`--for-restart` on `oats stop` and on
  `oats start --continue`). Any other stop ends the restart, and what it does next
  is refused `E_RESTART_ENDED`. So does a stop that is itself refused, because a
  command of the restart is at work. A stop with the host ends none, so an agent
  whose restart did not end still comes back after a reboot
  ([The quiet restart](../upgrading.md#the-quiet-restart)).
- **A command in the foreground no longer hides whether an agent is quiet.**
  Claude Code reports each command and subagent as a started task, also one that
  its call waits for. `aweb.messaging`'s stream bridge took each for one in the
  background, and the agent was not due for a quiet restart before a day had passed.
  It now reads which of the two it is (`is_backgrounded`)
  ([The stream form](../aweb-messaging.md#the-stream-form)).
