- `aweb refresh AGENT` ends with an error when nothing moved because the new
  client could not read the agent's seat: `refresh_client_stays`, with the
  reason. It said "already current" and ended with 0, and the agent kept its old
  client.
