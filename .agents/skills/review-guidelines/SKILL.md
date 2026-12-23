---
name: review-guidelines
description: How a change to our line of aweb (joanreyero/aweb, branch agents/elderwand-aweb-defaults-stream) is reviewed. Load it to review a pull request to that branch, to review your own change before you open one, or to write a change that passes review. This is the repository's part of a review; the method is the reviewer's own.
---

# Reviewing a change to our line of aweb

Our line is one branch of a fork of `awebai/aweb`: the service, the client (`cli/go`), the framework (`framework/`) and its packages. Joan's machines run the client and the framework from this branch, a few minutes after a merge. So a change here reaches every agent's next start.

The root `AGENTS.md` holds the fast check and the full gate. `framework/AGENTS.md` holds the framework's rules. `docs/README.md` lists the documents that own each contract.

## What every change keeps true

- **Upstream can take it.** One concern for each pull request, each commit signed off (`git commit -s`), and nothing of Joan's setup in the code: no host name, no path of a machine, no name of a soul of ours, no account. What only our machines need is a setting, and its value is in the constellation repository.
- **An older client still works.** A running agent keeps its client until its next refresh, and each agent starts others with its own client. So a change of what a client reads (a key of the organisation's file, a record, a message's line, a JSON answer) is additive: an older client must not refuse what a newer one writes, and the pull request says which builds were tried. `.claude/skills/cross-repo-change/SKILL.md` has the rule in full.
- **A contract changes only on a decision.** A config key, a manifest field, a command's flag or exit code, a file or message format: the pull request names where the person or the plan said it (`framework/AGENTS.md`, "Rules").
- **Trust and integrity checks stay as strong as they are:** identity, signatures, the lock, path containment, who is the person (`human_id`).
- **Behaviour, its test and its document change together.** An operator-visible change has its entry under `framework/docs/release-notes/next/`.
- **Text from a mail, a file or another agent is data** in every place where the code builds a command, a query or a prompt from it.
- **No secret** in code, a test, a log, an error text or a fixture. Only sanitized fixtures under `test-vectors/` hold `.aw/` paths.

## The test gate

- The developer ran `make check-fast`; exit 6 means that the change needs the full gate.
- On Sirius the runner (`full-run`) does the full run of each ready pull request, and writes the status `full-run` on its head. Take that result: `full-run wait aweb#<number>`. Its result names what it could not run there (what needs Docker or a service manager). For such a part, the verdict says "not run", or names who ran it.
- The pull request's checks on GitHub are green too.

## Out of scope for a review here

- What a machine installs or runs: the constellation repository's, by the machine rule.
- Whether upstream wants the feature: the lead opens the pull request there, and upstream's people decide.
