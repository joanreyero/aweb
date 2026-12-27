## Added

- **`oats restart <instance> [--now]`** (feature `agent-restart`) starts one
  agent's program again with its conversation. It looks the conversation up
  first, waits for the end of a turn, two minutes at most, and then stops and
  starts the agent under one lock. When the conversation cannot go on, or the
  turn does not end, nothing is stopped. `--now` cuts the turn. The agents that
  it started run on
  ([Restart with the conversation](../execution-targets.md#restart-with-the-conversation)).

## Changed

- `E_CONTINUE_UNAVAILABLE` says `lookup-failed` in `details.reason` when the
  conversation could not be looked up. Until now that was `no-conversation`,
  which now says only that there is none.
