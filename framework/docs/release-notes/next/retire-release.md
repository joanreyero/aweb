## Added

- **The `release` hook** (feature `retire-release`). A retire runs it right after
  it stopped the agent's session, before it copies the work or runs a retire hook.
  A capability ends there what others reach the agent by
  ([The release hook](../capabilities.md#the-release-hook)).
- **`oats retire <instance> --only-if-nothing-owed [--not <kind>]…`** retires an
  agent only when its messaging capability says that nothing is owed. It asks
  before the stop, and again directly before the end. When something came in
  between, nothing is ended, and the agent and the children that were stopped run
  again, with their conversations. It exits with 10 when something is owed, 11 when that is
  not known, and 12 when the agent is retired and a message came meanwhile, or
  nobody could look for one
  ([Retire only when nothing is owed](../desktop-cli-api.md#retire-only-if-nothing-owed)).

## Changed

- **A retire takes no new mail while it cleans up.** `aweb.messaging` ends the
  agent's address in its release hook. A home that was made before keeps the
  order that it had.
- A retire that did not finish after that leaves a home that reads
  `rollbackIncomplete`, with `released: true`. No start takes it, and the next
  retire finishes it without ending again what has ended. An earlier OATS does not
  know this mark: its `start` takes such a home, and starts an agent that nobody
  can write to. Finish the retire before you go back to an earlier version.
- `aweb.messaging` removes an agent's wake registration after its membership
  ended, and no longer before.
- The second inspection of a retire and the copy of the work come after the release,
  so `details.reached` of a refusal there says `phase: "after-hooks"` and
  `hooksStarted: true` for an agent with such a hook.
