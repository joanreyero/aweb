- `aweb mail sync` (this fork's) prints a mail that it cannot verify or read
  as `{"type":"withheld","message_id","conversation_id","created_at","code"}`
  in the place of its `mail` line: nothing of its content, its subject or its
  sender. `code` has the words of upstream's sync (`failed`,
  `identity_mismatch`, `unverified`, `verified_legacy`,
  `encryption_key_missing`, `decrypt_failed`); `created_at` is this fork's
  addition, for the program to place the row. The sync goes on past it, and
  the cursor moves. A mail whose evidence cannot be read for now
  (`verification_stale`) has no line yet: the process reads it again after 1
  s, doubling to 1 min, and the cursor of a `synced` line does not pass it
  until its line is printed. A program that does not know the `withheld` line
  does not see that mail at all.
