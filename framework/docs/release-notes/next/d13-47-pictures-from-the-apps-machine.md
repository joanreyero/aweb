## Added

- **An agent on another machine than the app's sees the pictures of its mail.**
  Before the turn on a verified mail that names a picture which is not on this
  machine, the stream bridge has the seat's client ask the app's server for it
  (`aweb mail pictures`). The turn waits 10 seconds at most, and starts also
  without the picture ([aweb.messaging](../aweb-messaging.md#the-stream-form)).
  An agent that runs gets it with a refresh.
