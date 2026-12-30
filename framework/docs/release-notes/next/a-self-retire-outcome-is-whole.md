## Fixed

- **The outcome of a `retire --self` that did not complete is never read half
  written.** `.oats-retired-<instance>.json` was written in place, so `oats
  status` could find it empty and say `unreadable result file`. It is written
  beside its place and renamed now. See
  [Self-retire](../souls-and-instances.md#self-retire-not-completed).
