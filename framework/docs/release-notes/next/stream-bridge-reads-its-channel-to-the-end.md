## Fixed

- **The stream form misses no message that comes at the moment when it stops.**
  The bridge ended without the last lines of its channel. The channel had noted
  these messages as handed over, so it did not give them again for 24 h, and
  the next start did not have them. Now the bridge closes the channel's input
  and reads the channel to its end before it ends itself. A channel that does
  not end is killed after 5 s, and the bridge says so. An agent that runs gets
  this with a refresh.
