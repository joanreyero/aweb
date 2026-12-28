## Fixed

- **An agent that only its own timers and commands wake is told of its changed
  rules.** `aweb.messaging`'s stream bridge put the notice only at the top of a
  turn that it gives. Now, when a turn that Claude started by itself ends and
  nothing else waits, the notice has one turn of its own. A change of the rules
  still wakes no agent that rests
  ([The stream form](../aweb-messaging.md#the-stream-form)).
- **The notice of a restart names what ended.** It said only that each timer and
  background command of the agent ended. Now it names those that the stream
  bridge knew: what each is, a timer's time, and the first words of its prompt
  ([The quiet restart](../upgrading.md#the-quiet-restart)).
- **A refresh starts nothing beside a program that did not end.** `oats stop
  --json` says in a row that a program ran on, and `aweb refresh` read only that
  the command itself went well: it said "stopped", went on, and ended with an
  error of the upgrade; with `--when-quiet` it said that the agent was stopped.
  Now it names the program that runs on, and moves and starts nothing. The form
  of `oats stop --json` is as it was
  ([The quiet restart](../upgrading.md#the-quiet-restart)).
- **A refresh that moved nothing says so when the client stays old.** When the
  new client could not read the agent's seat, the framework keeps
  `aweb.messaging` and the old client. `aweb refresh` named the reason in one
  line and then ended with exit 0 and `already_current`. Now it ends with the
  error `refresh_client_stays`, the reason, and the word that nothing moved
  ([The agent's client moves with `aweb.messaging`](../upgrading.md#the-agents-client-moves-with-awebmessaging)).
- **A timer for one time that ran does not hold up a restart.** It went on
  counting as a timer of the agent, so the agent was never quiet, and got its
  restart only after a day. Now it counts until it ran
  ([The quiet restart](../upgrading.md#the-quiet-restart)).
