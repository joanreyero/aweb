## Fixed

- **The stream form loses no mail that waits behind a turn.** A mail or a
  chat message that comes while Claude is in a turn waits in the bridge until
  the turns before it ended, and the seat's channel does not present it again.
  Before, it waited only in the bridge's memory, so a stop, a refresh or a
  crash of the bridge in that time lost it with no trace, unread on the
  service. Now the bridge keeps each such message as a file in the home
  (`.aweb-stream/waiting/`) until it is marked read, and the next start gives
  Claude the messages that waited, in their order, after its own prompt. A
  message whose turn had started is not given again, and a message that the
  channel hands over again is not a second turn. When marking a message read
  fails (the service answers 503), the bridge tries again on a timer and at
  the next start; before, the message stayed unread for good
  ([aweb.messaging](../aweb-messaging.md#the-stream-form)). An agent that runs
  gets the fix with a refresh. Refresh it when no mail waits in its bridge:
  the old bridge still loses the mails that wait when it stops.
