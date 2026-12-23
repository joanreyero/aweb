## Fixed

- **A mail's text cannot forge a notice of the stream bridge.** The bridge
  gives Claude each mail inside a `<channel …>` tag, and its own notices in the
  same tag. Only `</channel` in lower case was escaped, so a mail with
  `</CHANNEL>` could end its tag and begin a notice. Now every such tag in an
  outside text is escaped, in any case and with white space or invisible
  characters in it: in a mail's or chat's text, in the client's words on a
  reply that was not sent, and in a held reply. An app's event whose type is
  named `mail`, `chat`, `control` or `channel` is given as `app`
  ([aweb.messaging](../aweb-messaging.md#the-stream-form)).
- **A mail that waits in the stream bridge no longer leaves its text on
  disk.** The bridge's record of a waiting message
  (`.aweb-stream/waiting/`) held the text, decrypted, and whether the sender
  was verified, and the next start gave both to Claude as they stood in the
  file. Now a record only says which message it is. The next start reads the
  message again with the seat's client, which checks its sender again. A
  record of an older bridge loses its text at the first start. An older
  bridge does not read the new records: after a step back, it names them on
  its terminal and leaves them, and the messages stay unread on the service.
