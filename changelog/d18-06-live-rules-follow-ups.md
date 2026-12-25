- `aweb start AGENT` in the middle of a quiet restart of that agent
  (`aweb refresh --when-quiet`) waits for the restart's end, 2 minutes at most.
  It began an empty conversation in the place of the agent's own. When the agent
  runs then, the start ends with `E_SESSION_RUNNING`.
- `aweb status` says `not checked yet` of a running agent whose rules nobody
  compared, where it said `current`.
