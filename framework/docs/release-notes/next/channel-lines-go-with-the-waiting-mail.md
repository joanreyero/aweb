## Fixed

- **A question or lines of the coordinators' channel have no turn of their own
  beside a mail that waits.** In the stream form, the turn that the channel has
  for itself can wait in the queue: at a start, or while a restart is near. An
  agent's mail with a later time then went behind it, and the coordinator had
  two turns. Now the channel's own turn comes last: the mail has the lines at
  its top, and no second turn follows it.
