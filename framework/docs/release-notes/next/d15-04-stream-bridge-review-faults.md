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
