## Fixed

- **A new build of aweb no longer restarts every quiet agent each time.** Each
  build is another client, because its bytes hold the commit, so an agent was due
  for a quiet restart after each merge. When only aweb's own build is newer (`old
  client`, `old aweb.messaging`, `old oats.core`), `oats instance rest` says that
  it is due at most once in 24 hours, counted from its last start
  ([The quiet restart](../upgrading.md#the-quiet-restart)).
