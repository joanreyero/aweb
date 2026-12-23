# Working on our line of aweb

This is reyero's line of aweb: the branch `agents/elderwand-aweb-defaults-stream`
of `joanreyero/aweb`. A change starts from that branch, and its pull request goes
to that branch. How the repository works is in
[docs/contributing.md](docs/contributing.md); the framework's rules are in
[framework/AGENTS.md](framework/AGENTS.md).

## The fast check

`make check-fast` checks what your branch changed since its merge base with the
line, committed or not, in one to two minutes. Run it before each push; it does
not replace the full run.

- **It runs** the format, the vet and the builds of the client, for Windows and
  macOS too, and the tests of each changed Go package and of the packages that
  import it; the framework's validate and check, and the tests with the changed
  file's or capability's name, or else the one or two that name the file; the
  changed package in `packages/`, with all that build `channel-core` in; the
  imports of a changed Python part and of the parts that import it; the
  documents' paths and links. The map is `plan_of` in `scripts/check_fast.py`.
- **Green (exit 0)** says that every changed file was followed. It does not cover
  what the last line names as left to the full run: among them the client's tests
  that need PostgreSQL, its slowest tests when the change is not about them
  (`SLOW`; `python3 scripts/check_fast.py --slow` runs them), and the tests of
  the server, awid and the key holder.
- **"This change needs the full gate" (exit 6)** says that the map cannot follow a
  changed file; the lines above it name the file. A change to the framework's
  kernel (`framework/lib/core.mjs`, `framework/bin/oats.mjs`) is always one.
- **The full gate is the runner's.** No check runs on GitHub: our workflows are
  switched off. On Sirius, `full-run` runs the full gate for each pull request
  that is ready (a draft gets no run), and writes the status `full-run` on the
  head: what the workflows ran, and the suites below. Wait for it in the
  background with `full-run wait aweb#<number>` (exit 0 passed, 1 failed, 3 no
  run for this head, 4 the run broke, 75 not yet). On our line it takes the place
  of "Gates" in `framework/AGENTS.md`. Its result names what it could not run
  there. For such a part, or where no runner is, run the suite yourself when you
  change the part:
  `make test-key-holder` (PostgreSQL and Redis), `make test-mailbox-verifier`,
  `make test-channel`, `make test-channel-standing`, `make test-pi-extension`,
  `make test-pi-standing`, `make test-hermes-platform`,
  `make test-hermes-platform-standing`, `make test-scripts`. The fast check runs
  the tests of the mailbox verifier and of the four Node packages. It does not
  compare the channel plugin that the agents load
  (`framework/oats-package/capabilities/aweb-messaging/plugin`) with its source,
  as `make test-channel-standing` does.
- **Load.** It runs 4 things at once, 2 above a load of 8, and does not start
  above 24 (`FAST_CHECK_ANY_LOAD=1` starts it).
- **Exit codes** of `python3 scripts/check_fast.py [--slow] [<base ref>]`:
  0 green, 1 red, 2 no merge base, 5 not started for the load, 6 green but the
  change needs the full gate. `make` gives 2 for each of them but 0.

## The daily merge of upstream

`scripts/fork-daily-merge` brings the newest code of awebai/aweb,
`one-organisation`, into our line. It is made for a timer: a few runs each night,
on one machine. One run does one step and ends; a second run at the same state
does nothing new. Its head comment holds the steps, `STOP_RULES` in it holds what
a script may not merge alone, and `--help` holds the options.

- **A merge with no clash and no stop rule** becomes a merge commit on
  `agents/juan-daily-<date>` and a pull request, at most one for each date. A
  later run merges it as a merge commit when its `full-run` is green.
- **All else starts one agent,** `dumbledore-juan-daily-<date>`, with the facts: a
  clash, a stop rule, a red run. The script never touches what an agent or a
  person pushed.
- **To hold a daily merge,** make its pull request a draft. A merge by hand uses a
  branch `agents/juan-daily-<date>` too: the script sees no other name.
- **The way back** is in the text of each merged pull request: `pin=<commit>`, the
  newest commit of our line with a green `full-run` before the merge.
- **Command line:** `scripts/fork-daily-merge`, with no argument on our machines.
  `--dry-run` says the step and writes only in `--cache`. The others have our
  values as defaults: `--repo`, `--ours`, `--upstream`, `--theirs`, `--max-both`
  (40), `--aweb`, `--organisation` (the folder with `aweb-org.yaml`), `--cache`,
  `--date`.
- **Exit codes:** 0 it did its step, or there was nothing to do (also at a clash,
  a red run, or when another run holds the lock); 1 a fault that a person must
  see: git, GitHub or aweb failed, or the runner gave no result; 2 wrong use. The
  next run starts again from the state, so one 1 can be a short network fault.
- **It writes** one line for each step to standard output, and a line `FAULT:` to
  standard error. In `~/.cache/fork-daily-merge/` (about 150 MB): `repo.git`,
  `lock` and `state.json`, the last agent that it started. Without that folder it
  starts again from GitHub.
- **Its unit needs** `git`, `gh` (its login pushes and merges) and a real `node`
  on `PATH`, not a shim; `KillMode=process`, or the end of the unit can end the
  agent that it started; and no time limit below 45 minutes.
