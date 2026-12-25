- `aweb refresh --when-quiet` restarts an agent at most once in 24 hours when only
  aweb's own build is newer. Each merge of aweb made every quiet agent restart
  again after an hour. `aweb refresh AGENT` still brings a new build at once.
