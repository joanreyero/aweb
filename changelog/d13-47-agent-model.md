- `aweb model list` shows the models that an agent can run on, and `aweb model set
  <agent> <setting>` starts it again on another one, with its conversation. It asks
  Claude for one word on that model first. When Claude does not answer, or the new
  program does not start, the agent runs on the model that it had. `--soul` takes
  the model that the agent's soul names, `--now` cuts a turn that runs, and
  `--empty` is the choice of an empty conversation. Agents on Claude only.
