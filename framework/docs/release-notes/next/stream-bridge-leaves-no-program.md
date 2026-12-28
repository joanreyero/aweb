## Fixed

- **The stream form leaves no program behind when it stops.** At its start the
  bridge asks Claude for its help (`claude --help`), to see whether Claude can
  say when it takes a message. A help that never ended stayed after a stop of
  the bridge. Now the bridge ends it with itself.
