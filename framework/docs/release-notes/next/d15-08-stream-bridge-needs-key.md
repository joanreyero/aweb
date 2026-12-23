## Changed

- **The stream form says why a reply could not go into an encrypted
  conversation.** A seat with no encryption key is now refused there by its
  client (`encrypted_conversation_needs_key`). The bridge tries such a reply
  one time, keeps it in the home, and tells the agent the code and the
  client's words, so that no reply is lost in silence. It never adds
  `--plaintext` by itself. A read line that is refused so is not tried again,
  and a waiting line that is already in the thread still holds
  ([aweb.messaging](../aweb-messaging.md#the-stream-form)).
