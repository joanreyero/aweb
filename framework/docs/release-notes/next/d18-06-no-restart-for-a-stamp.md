## Fixed

- **A build of aweb that changes nothing for an agent no longer restarts it each
  time.** Each build is another client, because its bytes hold the commit, so
  every quiet agent was due for a restart after each merge. When `old client` is
  its only reason, `oats instance rest` says that an agent is due at most once in
  24 hours, counted from its last start. A change of content, such as `old
  aweb.messaging`, makes it due as before
  ([The quiet restart](../upgrading.md#the-quiet-restart)).
