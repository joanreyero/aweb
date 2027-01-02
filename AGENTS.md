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
  import it; the framework's validate and check, the check of what its lock
  installed (`npm run check:installed`; red for older packages: run
  `npm ci --ignore-scripts` in `framework`), and the tests with the changed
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
  `make test-hermes-platform-standing`, `make test-scripts`,
  `make test-federation-authority-mutations`. The fast check runs the tests of
  the mailbox verifier and of the four Node packages. It does not compare the
  channel plugin that the agents load
  (`framework/oats-package/capabilities/aweb-messaging/plugin`) with its source,
  as `make test-channel-standing` does.
- **Load.** It runs 4 things at once, 2 above a load of 8, and does not start
  above 24 (`FAST_CHECK_ANY_LOAD=1` starts it).
- **Exit codes** of `python3 scripts/check_fast.py [--slow] [<base ref>]`:
  0 green, 1 red, 2 no merge base, 5 not started for the load, 6 green but the
  change needs the full gate. `make` gives 2 for each of them but 0.

## A test that starts agents

A test or a proof script that starts an agent (`spawn`, `start`,
`coordinators warm --ensure`, `take`) uses a stand-in for the harness program. It
must never start the real harness program: that one runs with a real account,
and nobody sees it.

The trap: a command counts as an agent when `OATS_INSTANCE_HOME` names that
agent's home, or when its working folder is inside that home (its `work` tree
too): `callerInstance` in `framework/lib/caller-instance.mjs`. With a test `HOME`,
the login environment is not read, and the new tmux server then gets a copy of
the environment of that agent's own tmux server: its real `HOME` and `PATH`. And
without a `TMUX_TMPDIR` of its own, the test starts no new server at all: its
window opens in the server of the machine's real agents.

So such a test keeps four rules:

1. **It runs its starts from a folder outside every agent's home, with a clean
   environment** (`env -i` and the names that it sets itself), **and with its own
   `HOME` and `TMUX_TMPDIR`,** each a folder that `mktemp -d` made. All of them
   are needed: `OATS_INSTANCE_HOME` alone makes it that agent in any folder, and
   the working folder alone does so in a clean environment.
2. **It names the stand-in by its full path,** in a launch configuration of the
   test. The harness's own settings folder (`CLAUDE_CONFIG_DIR` for Claude Code)
   is a folder of the test, set in the `env:` of that same configuration.
3. **After its first start it reads `launch.executable` in the new agent's
   `instance.json`,** and stops when that is not the stand-in.
4. **It never filters out the warning `could not read your login environment`,**
   and it stops when the warning names "a copy of the environment of the tmux
   server this instance's home records": that is the trap. A right test shows
   the warning with "this process's own environment".

## The daily merge of upstream

`scripts/fork-daily-merge`, made for a timer at night, starts one lead when
awebai/aweb `one-organisation` has code that our line does not hold. The lead gets
the facts of a trial merge and brings the code in by a pull request; the script
merges and pushes nothing. A merge by hand uses a branch `agents/juan-daily-<date>`
too: while a pull request of such a branch is open, no other lead starts. The head
of the script has the exit codes, what it writes and what its unit needs; `--help`
has the options.

Upstream took our line in and then removed the files that only our line has, so a
merge of theirs removes them from ours too, with no clash. In each such merge,
also one by hand, and before its commit:

```bash
git merge --no-ff --no-commit <their commit>
git show HEAD:scripts/fork-daily-merge | python3 -I - --keep-ours
```

It puts back each file of `OWN_FILES` (in the script) that theirs removed. It stops
with 1, and says what to do, where theirs has its own in the place of ours, where a
part of ours in a file of both is lost (`OWN_PARTS`), and where the work tree and
the index differ in one of these. Run it again until it ends with 0. A new file that
only our line has goes on the list in the same pull request.

## Which agents the service still accepts

`scripts/service-accepts --dir <organisation folder>`, run by hand after a refresh
of a machine's agents or an update of the service, asks the service as each agent
and names those that it refuses, or that still run an old client. `--help` has the
exit codes.
