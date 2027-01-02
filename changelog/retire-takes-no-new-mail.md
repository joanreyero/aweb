- A retire takes no new mail while it cleans up: `aweb retire` now ends the
  agent's address right after it stopped the agent, before it does anything else.
  When it does not finish after that, `aweb status` says so, and a second
  `aweb retire` finishes it.
