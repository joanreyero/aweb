## Changed

- **Every start of a new agent asks the holder of the team's key**
  (`aweb.messaging`). A start in an own-domain team on the founder's own
  computer used the key in the founder home itself; it now asks the key holder
  through the team's service, as a start on each other computer does. So it
  needs the running key holder and the team's service, and takes about two
  seconds more. The key holder is a part of the wake service (`aweb wake run`):
  while that is stopped, no new agent starts in the team, and no agent that the
  key holder admitted can be retired. Agents that exist start as before, and one
  that a founder home admitted still retires by it. See
  [A team whose key is held elsewhere](../aweb-messaging.md#a-team-whose-key-is-held-elsewhere).

## Fixed

- **A start that no key holder let in leaves no home.** When nobody was asked,
  when the name is taken, or when the team lets no agent in this way, the start
  removes the home it made, and the name is free at once. Before, the home
  stayed and held the name. A start that gives up because no key holder has
  ever asked takes its request back first, so a key holder that is started later
  does not let in an agent that is gone. When a key holder can still answer, the
  home is kept, and the start names the command that settles it and when to run
  it ([Retire](../aweb-messaging.md#retire)).
