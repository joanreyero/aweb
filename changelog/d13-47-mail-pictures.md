- An agent on another machine than your app's sees the pictures that you mail it.
  `aweb mail pictures MESSAGE_ID` asks your app's server for the pictures that a
  mail names and that are not on this machine, through `aweb machine app-link`,
  with the agent's own signature and the signed mail as the proof; the stream
  bridge runs it before the agent's turn. It takes a file only when its bytes are
  the picture that the mail names. An encrypted mail and a permanent agent get no
  picture yet. The app's server must run with `--machine-pictures`. The contract
  is `docs/machine-link.md`.
