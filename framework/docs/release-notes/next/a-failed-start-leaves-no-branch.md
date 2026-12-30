## Fixed

- **A spawn whose work tree fails leaves no branch.** When Git had made the branch
  and then not the tree, or when the repository's `post-checkout` hook failed, the
  spawn removed its home and left the branch, so the next spawn of that name was
  refused (`E_BRANCH_EXISTS`). It takes the branch back now, when it made it and
  nothing was committed there. What it cannot take back it names, as `rollback
  INCOMPLETE`.
- **A spawn of a name that was used before can be retired when it was killed right
  after its home was there.** For a soul that works in a folder of its own, `retire`
  read the earlier agent's receipt as the home's own and refused, `--force`
  included (`E_WORK_INSPECTION_FAILED`). See [Hooks](../capabilities.md#first-file).
