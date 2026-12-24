## Fixed

- **The stream bridge no longer sends the text of Claude's own turn as the
  reply to a mail.** Claude starts a turn by itself when a background task
  ends. When it did so right after a start, before it had confirmed any
  message, and the bridge had just given it a mail, the bridge took that turn
  for the mail's: the sender got its text, each later mail got the answer to
  the mail before it, and the last answer reached nobody. Now the bridge waits
  up to 30 s for Claude's confirmation before it decides, and a confirmation
  that comes later still puts the next mails right
  ([aweb.messaging](../aweb-messaging.md#the-stream-form)). An agent that runs
  gets it with a refresh.
