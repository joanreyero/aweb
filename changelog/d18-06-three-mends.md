- A stop by you always holds against a quiet restart (`aweb refresh
  --when-quiet`). It could start the agent again when the stop came while the
  restart was at work, or within two minutes of a restart that died. Now that
  stop ends the restart, whose row says `somebody stopped it`, and the run goes
  on with the next agent.
- An agent whose commands all ran in the foreground gets its quiet restart after
  a quiet hour. Each command that it waited for made the count of its background
  work unknown, so it was restarted only after a day.
- `aweb refresh AGENT --plan` says when the agent's last refresh can still be
  undone, and a `--live` run that ends that undo says so (`"undo": "gone"` in
  its JSON). The help of `aweb refresh` says both that, and that a refresh which
  leaves the agent `behind` ends with 1.
