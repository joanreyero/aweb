## Added

- **A coordinator that waits reads the coordinators' channel with no timer of its
  own.** When an agent that gets the channel's lines by itself had no turn for 55
  minutes and a line is unread, the stream bridge gives it one turn with the lines
  that wait. It costs at most one turn in 55 minutes for each such agent, and none
  while no line is unread. The default rules of `aweb.threads` say so: a warm agent
  behind the bridge sets no timer for the channel, and one with no bridge reads it
  about each hour, as before. An agent that runs has the new bridge and its rules
  after a restart ([aweb-messaging.md](../aweb-messaging.md#the-stream-form)).
