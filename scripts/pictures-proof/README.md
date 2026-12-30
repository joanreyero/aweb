# The proof of the pictures between two machines

A scripted run of `aweb mail pictures` with two homes that stand for two
machines. It is not a test of this repository: it needs the app's server from
the app's repository. No gate runs it.

```sh
scripts/pictures-proof/run <the app's checkout>/apps/local/src/main.ts
```

It needs `podman`, `mise` and `uv`, and the app's packages installed. It starts
a PostgreSQL and a Redis of its own and removes them at its end.

- **Real:** the registry and the mail service, a person with two machines and an
  agent on each, the client's own code, and the app's server.
- **Stand-ins:** the framework's list of agents, and for the server
  `aweb who` and `aweb machine check` (the head of
  `zz_pictures_proof_test.go` says why).
- **All data is invented.**

What it shows: a picture that is on the first machine only goes to the agent on
the second one, when the server runs with `--machine-pictures`. Without that
switch, and for each ask that must be refused, no picture goes out. The server's
log and its state folder hold no text of the mail and no picture's name.

`stack-test` runs a test of the client that starts the real service, on the same
throwaway databases:

```sh
scripts/pictures-proof/stack-test -run TestMailPicturesAsks
```
