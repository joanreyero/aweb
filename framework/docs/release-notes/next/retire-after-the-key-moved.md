## Fixed

- **An agent can be retired after the team's key moved to another computer.** An
  agent that a founder's home let in was ended with the team's key in that
  home, so it could not be retired once the key was gone from there. When that
  home holds no key of the team, `aweb retire` now asks the team's key holder,
  as it does for an agent that the key holder let in. The agent signs the
  request with its own key, so no agent can end another one. While the key is
  there, nothing changes. An agent that an earlier version made can need
  `aweb retire` two times: the first one still looks for the key, ends nothing
  and keeps the home ([Retire](../aweb-messaging.md#retire)).
- **A retire that keeps the home says to run it again first**, and to look for a
  cause only when it says the same: the second one is made by the installed aweb.
