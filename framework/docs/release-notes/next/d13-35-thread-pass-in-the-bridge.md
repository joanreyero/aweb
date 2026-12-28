### A mail that carries a message of the person says whose words it has

`aweb thread pass` sends a message of the person on from one agent to another, or into
another thread. In the stream form, the agent that gets such a mail also gets whose words
these are, after the mail (`notice="passed_words"`): the client's own line, which says
whether the person signed them. The turn waits at most 5 seconds for it.

When a message comes back to the agent that the person wrote to, the bridge first says so in
that thread, so the message is owed there again until the agent answers it.

It needs the `aweb` of the same release: an earlier one gives no such mail its mark, and the
turn is as before. See `framework/docs/aweb-messaging.md`, "The stream form".
