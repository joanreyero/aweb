## Added

- **A soul says that its agents may hold top-level threads (feature
  `top-level-threads`).** `soul.yaml` takes `threads: { topLevel: true }`: a
  boolean, absent means `false`; any other value, and any other key under
  `threads:`, is refused as every bad soul key is
  ([souls-and-instances.md](../souls-and-instances.md)). The kernel records the
  value in the home at spawn (`instance.json` `topLevelThreads`, `true` or
  `false`), and `oats instance upgrade --members` (`aweb refresh`) writes the
  value of the soul the home then records whenever the record is not it, also
  when the soul did not move: its plan's `topLevelThreads: {from, to}`
  ([upgrading.md](../upgrading.md)). An `oats status --json` and
  `aweb status --json` instance row says the record as `topLevelThreads`; the
  row of a home without a record (spawned before this release) has no such
  key: not known, never `false`
  ([the row](../desktop-cli-api.md#row-top-level-threads)). The text of status
  does not change. An `oats souls --json` soul row that declares it carries
  `topLevelThreads: true`. `aweb org check` reads the souls from this host's
  cache only, and warns, and does not fail, for a team of `aweb-org.yaml` that
  lists souls and none that may hold top-level threads; a team whose souls
  this host has not read is "Not checked"
  ([aweb-threads.md](../aweb-threads.md#who-may-hold-a-top-level-thread)).
  A fact for the apps: no client enforces it. `aweb-agent`, the soul that
  comes with aweb, declares it. Add the key to a committed soul only once
  every deployment reading it runs this release: an earlier kernel refuses it.

## Changed

- **`aweb refresh` writes the record of top-level threads.** A home whose
  record is not what its soul says is not current: the first `aweb refresh`
  of an agent spawned before this release stops it, writes the record and
  starts it again, also when nothing else moved. Its plan says
  `top-level threads: not recorded → true`.
- **`aweb org check` no longer says "This reads only the file."** after what
  it did not check: it now also reads the souls, from this host's cache.

- **A spawn of a soul whose `soul.yaml` is not valid says why.** The refusal
  `E_SOUL_UNKNOWN` ("no soul … among the confirmed members …") now names the
  file and the key of each problem when a soul of that name is not listed
  because its file is not valid (`souls/<name>/soul.yaml#/<key>: <problem>`),
  and its `details` carry them as `invalid`. It said only that no such soul
  exists.
