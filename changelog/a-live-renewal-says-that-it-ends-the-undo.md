- `aweb refresh AGENT --plan` says when the agent's last refresh can still be
  undone, and a `--live` run that ends that undo says so (`"undo": "gone"` in
  its JSON). The help of `aweb refresh` says both that, and that a refresh which
  leaves the agent `behind` ends with 1.
