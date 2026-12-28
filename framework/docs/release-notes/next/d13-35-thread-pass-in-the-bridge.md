## Added

- **A mail that carries a message of the person says whose words it has.** `aweb
  thread pass` sends a message of the person on from one agent to another, or into
  another thread. In the stream form, the agent that gets such a mail also gets,
  after it, the client's own line on these words (`notice="passed_words"`): which
  of them are the agent's that passed it, whether the person that it answers to
  signed the others, when, and what question they answer. The turn waits at most 5
  seconds for that read. When a message comes back to the agent that the person
  wrote to, the bridge first says so in that thread, and the turn waits for that
  command too; the message is owed there again until the agent answers it. An `aweb` before this one gives such a mail no mark, and the turn is
  as before ([aweb-messaging.md](../aweb-messaging.md#the-stream-form)).
