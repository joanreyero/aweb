## Added

- **An agent behind the stream bridge gets the new lines of the coordinators'
  channel by itself.** They stand at the top of its next turn, whatever starts
  it, in a frame of their own (`notice="coordinators_lines"`), and count as read
  when that turn had a result. A question starts a turn
  (`notice="coordinators_question"`) when none runs or waits. Only an agent that
  may post in the channel gets them. With a client that does not know
  `aweb coordinators unread`, the bridge says so in its terminal and goes on
  without the lines
  ([aweb-messaging.md](../aweb-messaging.md#the-stream-form)).
