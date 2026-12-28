## Fixed

- **An agent that only its own timers and commands wake is told of its changed
  rules.** `aweb.messaging`'s stream bridge put the notice only at the top of a
  turn that it gives. Now, when a turn that Claude started by itself ends and
  nothing else waits, the notice has one turn of its own. A change of the rules
  still wakes no agent that rests
  ([The stream form](../aweb-messaging.md#the-stream-form)).
