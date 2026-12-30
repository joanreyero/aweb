## Fixed

- **A notice of changed rules has no turn of its own beside a mail that
  waits.** In the stream form, a turn of Claude's own can end while the start
  still asks who the agent's person is. The notice then waited in the queue
  before the mail did, and had its own turn first when both had the same
  time, or the mail a later one. Now the notice's own turn comes last: the
  mail has the notice at its top, and no second turn follows it.
