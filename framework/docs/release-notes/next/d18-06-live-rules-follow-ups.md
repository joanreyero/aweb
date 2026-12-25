## Fixed

- **`oats status` no longer says that rules are `current` when nobody looked.** A
  running agent whose program gives no notices, and which no renewal read yet, is
  `not checked yet` (`rules.state`: `unchecked`)
  ([New rules while an agent runs](../upgrading.md#new-rules-while-an-agent-runs)).
- **An upgrade that was killed leaves its temporary folder for an hour, not for
  ever.** The folder's name now holds the process
  (`oats-upgrade-plan-<process>-…`), and the next upgrade or renewal removes it
  when that process is gone. So a quiet restart that a time limit ends leaves
  nothing for long. Folders with the old name stay.
- **A turn that Claude takes late marks only its own notice of changed rules.** A
  newer notice, which the turn after it has, was marked as told too: when the
  program was ended before that turn, the agent never got the newer change
  ([The stream form](../aweb-messaging.md#the-stream-form)). An agent that runs
  gets this with a restart.
