- `aweb stop <agent> --plan` shows which agents a stop would stop, and stops
  nothing. The same command with that plan's `--plan-revision` and an
  `--idempotency-key` stops only what the plan showed.
- `aweb stop <agent> --no-recursive` of an agent whose machine was removed leaves
  the agents that it started. Before, it stopped them too.
