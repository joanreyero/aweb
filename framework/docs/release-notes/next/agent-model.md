## Added

- **`oats model list [<instance>]`** and **`oats model set <instance> (<setting> |
  --soul) [--now] [--empty]`** (feature `agent-model`) show the models of Claude
  that an agent can run on here, and start it again on another one with its
  conversation. A choice is a launch configuration that names a model, or what the
  agent's soul names. Claude is asked for one word on the new model before anything
  is stopped (`E_MODEL_UNKNOWN`, `E_MODEL_UNCHECKED`). The home records the new
  launch only when its program lived for five seconds. Otherwise the agent comes
  back on the model and with the conversation that it had
  (`E_MODEL_START_FAILED`), under the same lock
  ([Change the model](../execution-targets.md#change-the-model)).
