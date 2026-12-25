## Fixed

- **`oats status` no longer says that rules are `current` when nobody looked.** A
  running agent whose program gives no notices, and which no renewal read yet, is
  `not checked yet` (`rules.state`: `unchecked`)
  ([New rules while an agent runs](../upgrading.md#new-rules-while-an-agent-runs)).
- **A start by somebody else no longer takes a conversation away in the middle of
  a quiet restart.** The restart stops the agent and starts it with its
  conversation. A plain start between the two began an empty one in its place. It
  now waits for the restart's end, two minutes at most
  ([Commands that meet on one home](../desktop-cli-api.md#lifecycle-pairs)).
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
