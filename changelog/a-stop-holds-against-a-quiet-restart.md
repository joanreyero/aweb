- A stop by you always holds against a quiet restart (`aweb refresh
  --when-quiet`). It could start the agent again when the stop came while the
  restart was at work, or within two minutes of a restart that died. Now that
  stop ends the restart, whose row says `somebody stopped it`, and the run goes
  on with the next agent.
