- A retire takes no new mail while it cleans up: `aweb retire` now ends the
  agent's address right after it stopped the agent, before it does anything else.
  When it does not finish after that, `aweb status` says so, and a second `aweb
  retire` finishes it.
- `aweb retire <agent> --only-if-nothing-owed` retires an agent only when nothing
  is owed in its threads with its person. When something comes while the agent
  stops, nothing is ended, and the agent runs again with its conversation. Exit
  codes: 0 retired, 10 something is owed, 11 that is not known, 12 retired, and a
  message came meanwhile or nobody could look for one. `--not <kind>` leaves a
  kind out.
