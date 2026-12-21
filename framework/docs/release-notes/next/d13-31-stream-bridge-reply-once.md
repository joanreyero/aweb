## Changed

- **The stream form's reply never comes twice.** The bridge sends a turn's
  reply under one chosen message ID, the drafts' (`--message-id` beside
  `--draft-message-id`). A try whose outcome the client cannot tell
  (`unknown`, exit 75, as for the 503 that a lost database will answer) is
  made again under the same ID, once at each retry step (5 s, 15 s, 60 s, 5
  minutes), and an earlier try that arrived answers `sent_before`. A
  `conflict` is never tried again. A reply that stays unsent is kept in
  `.aweb-stream/unsent/`, and the note to the agent gives the message ID to
  send it under. The read line, `state: read`, keeps one message ID in all
  its tries too
  ([aweb.messaging](../aweb-messaging.md#the-stream-form)). An agent that
  runs gets it with a refresh.
