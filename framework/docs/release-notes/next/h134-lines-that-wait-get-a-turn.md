## Added

- **A coordinator that waits reads the coordinators' channel with no timer of its
  own.** When the stream bridge gave no turn for 55 minutes to an agent that gets the
  channel's lines by itself, and a line is unread, it gives one turn with the lines
  that wait. So a line that is posted while the agent waits is read at most 55
  minutes later. It costs at most one turn in 55 minutes for each such agent, and none
  while no line is unread. The default rules of `aweb.threads` say so: a warm agent
  behind the bridge sets no timer for the channel, and one with no bridge reads it
  about each hour, as before. An agent that runs has the new bridge and its rules
  after a restart ([aweb-messaging.md](../aweb-messaging.md#the-stream-form)).
