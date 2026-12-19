## Fixed

- **`aweb mail threads` lists unread threads fast.** To leave an agent's
  lines out of each row's unread count and last line, it read each thread
  with unread mail whole, and checked each mail's sender with a fresh read
  of the team roster: about 0.5 s for each row on a local service, 2.7 s on
  the hosted one (100 unread rows of the person: 271 s). It now walks the
  unread inbox once, and reads a thread's newest mails only when its last
  line looks like a line, a few threads at a time; a thread that the walk
  cannot settle is read whole, as before. The rows are the same. On a local
  service, 100 rows with about 1000 unread mails: 57 s before, 0.75 s after.
