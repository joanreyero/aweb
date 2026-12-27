## Fixed

- **An agent whose start was killed can be retired, whatever the start had
  done.** The marker of a spawn in progress is now the first file of its home,
  for every soul and in every work mode, and the work tree and its branch are
  in it before Git makes them. Before this, a spawn that was killed ahead of its
  hooks, or whose capabilities have no retire hook, left a home that `retire`
  refused (`E_UNIDENTIFIED_INSTANCE_HOME`; in an organisation's directory
  `E_HOME_MISMATCH`, `--force` included). Such a home reads `failed`, and a
  plain `retire` removes it, with its work tree and its branch. While the spawn
  runs, `retire` refuses with `E_LIFECYCLE_BUSY`.
- **In an organisation's directory, `retire` removes an empty home,** which a
  spawn killed at its first moment leaves. It removes an empty folder only, of a
  soul of the organisation, and never a home that was whole once. A home that an
  older version left with files in it and no marker is refused as before. See
  [Hooks](../capabilities.md).
