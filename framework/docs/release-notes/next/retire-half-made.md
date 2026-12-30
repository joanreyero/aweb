## Fixed

- **An agent whose start was killed can be retired, whatever the start had
  done.** The home of an agent now appears with the marker of a spawn in progress
  already in it, for every soul and in every work mode, and the work tree and its
  branch are in that marker before Git makes them. Before this, a spawn that was killed ahead of its
  hooks, or whose capabilities have no retire hook, left a home that `retire`
  refused (`E_UNIDENTIFIED_INSTANCE_HOME`; in an organisation's directory
  `E_HOME_MISMATCH`, `--force` included). Such a home reads `failed`, and a
  plain `retire` removes it, with its work tree and its branch. While the spawn
  runs, `retire` refuses with `E_LIFECYCLE_BUSY`.
- **In an organisation's directory, `retire` removes an empty home,** which a
  spawn of an earlier version left when it was killed at its first moment. It removes an empty folder only, of a
  soul of the organisation, and never a home that was whole once. A home that an
  older version left with files in it and no marker is refused as before. See
  [Hooks](../capabilities.md).
