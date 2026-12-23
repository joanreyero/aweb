#!/usr/bin/env python3
"""The daily merge of upstream (fork-daily-merge): each run does one step, a second run does nothing new, and nothing that
a script may not decide is merged. No network: git repositories in a temporary folder, and stand-ins for `gh` and `aweb`."""

import fcntl
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from importlib.machinery import SourceFileLoader
from importlib.util import module_from_spec, spec_from_loader
from pathlib import Path

SCRIPT = Path(__file__).resolve().parent / "fork-daily-merge"
OURS, THEIRS = "agents/elderwand-aweb-defaults-stream", "one-organisation"
DAY = "2026-01-02"
BRANCH = f"agents/juan-daily-{DAY}"
AGENT = f"dumbledore-juan-daily-{DAY}"

# GitHub, as far as the script asks it: the pull requests and the statuses are in one file, the branches in the bare
# repository that the script pushes to.
GH = r"""
import json, os, subprocess, sys
from pathlib import Path

root = Path(os.environ["STAND_IN"])
words = sys.argv[1:]
with open(root / "gh.calls", "a") as calls:
    calls.write(json.dumps(words) + "\n")
if (root / "gh.fails").exists() and words[:2] == json.loads((root / "gh.fails").read_text()):
    sys.exit("gh: HTTP 502")
hub = json.loads((root / "github.json").read_text())


def git(*args, given=None):
    done = subprocess.run(["git", "--git-dir", root / "origin/our/aweb.git", *args], input=given, text=True, capture_output=True, check=True)
    return done.stdout.strip()


def value(name):
    return words[words.index(name) + 1] if name in words else None


def end(said="", wrote=True):
    if wrote:
        (root / "github.json").write_text(json.dumps(hub))
    print(said)
    sys.exit()


if words[0] == "pr" and value("--repo") != "our/aweb":
    sys.exit("gh: another repository")
if words[:2] == ["pr", "list"]:
    for pull in hub["pulls"]:
        if pull["state"] == "OPEN":
            pull["headRefOid"] = git("rev-parse", "refs/heads/" + pull["headRefName"])
    state, head = value("--state").upper(), value("--head")
    end(json.dumps([p for p in hub["pulls"] if state in ("ALL", p["state"]) and head in (None, p["headRefName"])]), wrote=False)
if words[:2] == ["pr", "create"]:
    number = len(hub["pulls"]) + 1
    head = value("--head")
    hub["pulls"].append({
        "number": number, "url": f"https://github.com/our/aweb/pull/{number}", "state": "OPEN", "headRefName": head,
        "headRefOid": git("rev-parse", "refs/heads/" + head), "baseRefName": value("--base"), "author": {"login": "our"},
        "isCrossRepository": False, "isDraft": "--draft" in words, "body": sys.stdin.read(),
        "createdAt": os.environ["CREATED_AT"], "title": value("--title"), "comments": [],
    })
    end(hub["pulls"][-1]["url"])
if words[0] == "api" and "PATCH" in words:
    hub["pulls"][int(words[3].rsplit("/", 1)[1]) - 1] |= json.load(sys.stdin)
    end("{}")
if words[0] == "api":
    *_, commit, what = words[1].partition("?")[0].split("/")
    assert what == "statuses", words  # only this answer of GitHub names who wrote a status
    end(json.dumps(hub["statuses"].get(commit, [])), wrote=False)
pull = hub["pulls"][int(words[2]) - 1]
if words[:2] == ["pr", "view"]:
    end(json.dumps({"comments": pull["comments"]}))
if words[:2] == ["pr", "comment"]:
    pull["comments"].append({"author": {"login": "our"}, "body": sys.stdin.read()})
    end()
if words[:2] == ["pr", "merge"]:
    base, head = "refs/heads/" + pull["baseRefName"], git("rev-parse", "refs/heads/" + pull["headRefName"])
    assert "--merge" in words and value("--match-head-commit") == head, words
    tree = git("merge-tree", "--write-tree", base, head)
    git("update-ref", base, git("commit-tree", tree, "-p", base, "-p", head, "-m", "Merge pull request"))
    pull["state"] = "MERGED"
    end()
sys.exit(f"gh: the stand-in does not know {words}")
"""

AWEB = r"""
import json, os, sys
from pathlib import Path

root = Path(os.environ["STAND_IN"])
words = sys.argv[1:]
task = Path(words[words.index("--task-file") + 1]).read_text()
mine = [name for name in os.environ if name.startswith(("OATS_", "AWEB_"))]
with open(root / "aweb.calls", "a") as calls:
    calls.write(json.dumps({"words": words, "task": task, "mine": mine}) + "\n")
answer = root / "aweb.answer"
print(answer.read_text() if answer.exists() else json.dumps({"ok": True}))
sys.exit(1 if answer.exists() else 0)
"""


def module():
    loader = SourceFileLoader("fork_daily_merge", str(SCRIPT))
    made = module_from_spec(spec_from_loader("fork_daily_merge", loader))
    sys.modules["fork_daily_merge"] = made  # its dataclasses look for it
    keep, sys.dont_write_bytecode = sys.dont_write_bytecode, True
    loader.exec_module(made)
    sys.dont_write_bytecode = keep
    return made


fork_daily_merge = module()


class World(unittest.TestCase):
    """Our repository and theirs, with one common commit and one more commit on each side."""

    ready = None  # these repositories, made one time and copied for each test

    def setUp(self):
        folder = tempfile.TemporaryDirectory(prefix="fork-daily-merge-")
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()
        self.work = self.root / "work"
        (self.root / "bin").mkdir()
        for name, code in (("gh", GH), ("aweb", AWEB)):
            program = self.root / "bin" / name
            program.write_text(f"#!{sys.executable} -IS\n{code}")
            program.chmod(0o755)
        (self.root / "gitconfig").write_text(
            f"[user]\n\tname = A Tester\n\temail = tester@example.com\n"
            f'[url "file://{self.root}/origin/"]\n\tinsteadOf = https://github.com/\n'
        )
        self.env = {
            "PATH": f"{self.root}/bin:{os.environ['PATH']}",
            "HOME": str(self.root),
            "GIT_CONFIG_GLOBAL": str(self.root / "gitconfig"),
            "GIT_CONFIG_NOSYSTEM": "1",
            "STAND_IN": str(self.root),
            "CREATED_AT": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "OATS_INSTANCE_HOME": "/an/agent",
            "AWEB_STANDING_IDENTITY_HOME": "/an/agent",
        }
        self.hub({"pulls": [], "statuses": {}})
        if not World.ready:
            World.ready = tempfile.TemporaryDirectory(prefix="fork-daily-merge-")
            unittest.addModuleCleanup(World.ready.cleanup)
            self.make_repositories()
            for part in ("origin", "work"):
                shutil.copytree(self.root / part, Path(World.ready.name) / part)
        else:
            shutil.copytree(World.ready.name, self.root, dirs_exist_ok=True)
        self.good = self.git("rev-parse", "ours")
        self.upstream_was = self.git("rev-parse", "theirs")
        self.status(self.good, "success")

    def make_repositories(self):
        for repo in ("our/aweb", "their/aweb"):
            self.git("init", "-q", "--bare", self.root / f"origin/{repo}.git", cwd="/")
        self.git("init", "-q", "-b", "start", self.work, cwd="/")
        self.write("README.md", "".join(f"line {n}\n" for n in range(40)))
        self.commit("start")
        for branch in ("ours", "theirs"):
            self.git("branch", branch)
        self.ours({"ours.txt": "ours\n"})
        self.theirs({"theirs.txt": "theirs\n"})

    def tearDown(self):
        there = self.git("ls-remote", self.root / "origin/their/aweb.git")
        self.assertEqual(
            there.split(),
            [self.upstream_was, f"refs/heads/{THEIRS}"],
            "something was sent to upstream",
        )

    # --- the two lines ---

    def git(self, *words, cwd=None):
        command = ["git", *map(str, words)]
        done = subprocess.run(
            command,
            cwd=cwd or self.work,
            env=self.env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(done.returncode, 0, (command, done.stderr))
        return done.stdout.strip()

    def write(self, path, text):
        (self.work / path).parent.mkdir(parents=True, exist_ok=True)
        (self.work / path).write_text(text)

    def commit(self, text):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", text)
        return self.git("rev-parse", "HEAD")

    def change(self, branch, files, repo, to):
        self.git("checkout", "-q", branch)
        for path, text in files.items():
            self.write(path, text)
        commit = self.commit(f"change {branch}")
        self.git("push", "-q", self.root / f"origin/{repo}/aweb.git", f"HEAD:{to}")
        return commit

    def ours(self, files):
        if there := self.at(OURS):  # it holds what the script merged
            self.git("fetch", "-q", self.root / "origin/our/aweb.git", there)
            self.git("branch", "-q", "-f", "ours", there)
        return self.change("ours", files, "our", f"refs/heads/{OURS}")

    def theirs(self, files):
        self.upstream_was = self.change(
            "theirs", files, "their", f"refs/heads/{THEIRS}"
        )
        return self.upstream_was

    def line(self):
        return self.at(OURS)

    def at(self, branch):
        there = self.git(
            "ls-remote", self.root / "origin/our/aweb.git", f"refs/heads/{branch}"
        )
        return there.split()[0] if there else None

    def parents(self, commit):
        self.git("fetch", "-q", self.root / "origin/our/aweb.git", commit)
        return self.git("rev-list", "--parents", "-n1", commit).split()[1:]

    # --- GitHub and aweb ---

    def hub(self, new=None):
        file = self.root / "github.json"
        if new is not None:
            file.write_text(json.dumps(new))
        return json.loads(file.read_text())

    def pull(self, number=1, **changes):
        hub = self.hub()
        hub["pulls"][number - 1] |= changes
        return self.hub(hub)["pulls"][number - 1]

    def status(self, commit, state, by="our", context="full-run"):
        hub = self.hub()
        status = {"context": context, "state": state, "description": f"it is {state}"}
        hub["statuses"].setdefault(commit, []).insert(
            0, status | {"creator": {"login": by}}
        )
        self.hub(hub)

    def calls(self, name):
        file = self.root / f"{name}.calls"
        text = file.read_text() if file.exists() else ""
        return [json.loads(line) for line in text.splitlines()]

    def agents(self):
        return [call["words"][5] for call in self.calls("aweb")]

    def state(self):
        """All that a run can change outside its own folder."""
        heads = self.git("ls-remote", self.root / "origin/our/aweb.git")
        return heads, self.hub(), self.calls("aweb")

    # --- a run ---

    def run_it(self, *more, code=0, day=DAY):
        command = [sys.executable, SCRIPT, "--repo", "our/aweb"]
        command += ["--upstream", "their/aweb", "--date", day]
        command += ["--aweb", self.root / "bin/aweb"]
        command += ["--organisation", self.root / "organisation"]
        command += ["--cache", self.root / "cache", *more]
        done = subprocess.run(
            list(map(str, command)), env=self.env, text=True, capture_output=True
        )
        self.assertEqual(done.returncode, code, done.stdout + done.stderr)
        return done.stdout + done.stderr

    def nothing_new(self, *more, says, day=DAY, code=0):
        before = self.state()
        said = self.run_it(*more, day=day, code=code)
        self.assertEqual(self.state(), before, said)
        self.assertIn(says, said)
        return said

    def opened(self):
        """A run that opens the pull request of the day: its head."""
        self.run_it()
        return self.at(BRANCH)


class NoClash(World):
    def test_a_merge_with_no_clash_becomes_a_pull_request(self):
        line = self.ours({"both.txt": "same\n" * 9 + "ours\n"})
        self.theirs({"more.txt": "more\n"})
        said = self.run_it()

        head = self.at(BRANCH)
        self.assertEqual(self.parents(head), [line, self.upstream_was])
        self.assertEqual(self.line(), line)
        message = self.git("log", "-1", "--format=%B", head)
        self.assertTrue(
            message.startswith(
                f"Merge their one-organisation at {self.upstream_was[:8]} into our stream\n"
            )
        )
        self.assertIn("Signed-off-by: A Tester <tester@example.com>", message)
        pull = self.pull()
        self.assertFalse(pull["isDraft"])
        self.assertEqual((pull["baseRefName"], pull["headRefName"]), (OURS, BRANCH))
        for part in (
            line,
            self.upstream_was,
            "brings 2 commits",
            f"The way back: pin={self.good}",
            f"<!-- fork-daily-merge: clean head={head} -->",
        ):
            self.assertIn(part, pull["body"])
        self.assertIn(f"opened {pull['url']}", said)
        self.nothing_new(says="is pending")

    def test_the_text_names_what_both_sides_changed(self):
        lines = [f"line {n}\n" for n in range(40)]
        self.ours({"README.md": "".join(["ours\n", *lines[1:]])})
        self.theirs({"README.md": "".join([*lines[:-1], "theirs\n"])})
        self.run_it()
        self.assertIn(
            "Both sides changed 1 file since the last common commit",
            self.pull()["body"],
        )
        self.assertIn("- `README.md`\n", self.pull()["body"])

    def test_nothing_to_merge(self):
        self.git("checkout", "-q", "ours")
        self.git("merge", "-q", "-m", "all of theirs", "theirs")
        ours = self.root / "origin/our/aweb.git"
        self.git("push", "-q", ours, f"HEAD:refs/heads/{OURS}")
        self.nothing_new(says="nothing to merge")

    def test_green_is_merged_as_a_merge_commit_with_the_way_back_first(self):
        tip = self.ours({"new.txt": "not tested yet\n"})
        self.status(tip, "pending")
        head = self.opened()
        self.pull(body=self.pull()["body"].replace(self.good, "f" * 40))
        self.status(head, "success")
        said = self.run_it()

        self.assertEqual(self.parents(self.line()), [tip, head])
        self.assertIn(
            f"The way back: pin={self.good}\n", self.pull()["body"], "the last green"
        )
        self.assertNotIn("f" * 40, self.pull()["body"])
        words = [call for call in self.calls("gh") if call[:2] == ["pr", "merge"]]
        self.assertEqual(
            words,
            [
                [
                    "pr",
                    "merge",
                    "1",
                    "--repo",
                    "our/aweb",
                    "--merge",
                    "--match-head-commit",
                    head,
                ]
            ],
        )
        self.assertIn("as a merge commit", said)
        self.nothing_new(says="nothing to merge")

    def test_one_pull_request_a_day(self):
        self.status(self.opened(), "success")
        self.run_it()
        self.theirs({"newer.txt": "newer\n"})
        self.nothing_new(says="was merged before")
        self.run_it(day="2026-01-03")
        self.assertEqual(self.pull(2)["headRefName"], "agents/juan-daily-2026-01-03")

    def test_a_pull_request_that_a_person_closed_stays_closed_that_day(self):
        self.opened()
        self.pull(state="CLOSED")
        self.nothing_new(says="was closed before")

    def test_a_pull_request_keeps_its_commits_when_a_line_moves(self):
        head = self.opened()
        self.theirs({"newer.txt": "newer\n"})
        tip = self.ours({"newer-ours.txt": "newer\n"})
        self.nothing_new(says="is pending")
        self.status(head, "success")
        self.run_it()
        self.assertEqual(self.parents(self.line()), [tip, head])

    def test_a_run_that_ended_after_its_push_is_carried_on(self):
        (self.root / "gh.fails").write_text('["pr", "create"]')
        self.assertIn("FAULT: `gh pr create` failed", self.run_it(code=1))
        head = self.at(BRANCH)
        (self.root / "gh.fails").unlink()
        self.theirs({"newer.txt": "newer\n"})
        self.run_it()
        self.assertEqual(self.at(BRANCH), head)
        self.assertIn(f"clean head={head}", self.pull()["body"])


class Held(World):
    """Somebody works on the daily merge: the script keeps its hands off."""

    def test_a_commit_of_somebody_else_is_never_merged(self):
        head = self.opened()
        self.git("fetch", "-q", self.root / "origin/our/aweb.git", head)
        self.git("checkout", "-q", "-b", "fix", head)
        fix = self.change("fix", {"fix.txt": "fix\n"}, "our", f"refs/heads/{BRANCH}")
        self.status(fix, "success")
        self.nothing_new(says="holds a commit that this script did not make")

    def test_a_draft_is_never_merged(self):
        self.status(self.opened(), "success")
        self.pull(isDraft=True)
        self.nothing_new(says="is a draft")

    def test_a_branch_of_an_agent_with_no_pull_request_yet(self):
        self.change("theirs", {"by-hand.txt": "x\n"}, "our", f"refs/heads/{BRANCH}")
        self.nothing_new(says="holds other work")

    def test_a_marked_commit_that_holds_more_goes_to_an_agent(self):
        head = self.opened()
        self.git("fetch", "-q", self.root / "origin/our/aweb.git", head)
        self.git("checkout", "-q", "--detach", head)
        self.write("more.txt", "more than the two lines\n")
        self.git("add", "-A")
        self.git("commit", "-q", "--amend", "-m", "the same parents, other files")
        more = self.git("rev-parse", "HEAD")
        self.git(
            "push",
            "-q",
            "-f",
            self.root / "origin/our/aweb.git",
            f"HEAD:refs/heads/{BRANCH}",
        )
        self.pull(body=self.pull()["body"].replace(head, more))
        self.status(more, "success")
        line = self.line()
        self.assertIn("no longer, a plain merge", self.run_it())
        self.assertEqual((self.line(), self.agents()), (line, [AGENT]))

    def test_a_run_beside_another_does_nothing(self):
        self.run_it("--dry-run")
        with open(self.root / "cache/lock", "w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            self.nothing_new(says="another run holds the lock")


class AnAgent(World):
    def clash(self):
        self.ours({"README.md": "ours\n"})
        self.theirs({"README.md": "theirs\n"})

    def test_a_clash_starts_one_agent_with_the_facts(self):
        self.clash()
        line = self.line()
        self.run_it()
        (call,) = self.calls("aweb")
        task = call["words"][7]
        self.assertEqual(
            call["words"],
            ["spawn", "dumbledore", "--team", "main", "--name", AGENT]
            + ["--task-file", task, "--dir", str(self.root / "organisation"), "--json"],
        )
        self.assertFalse(Path(task).exists())
        self.assertEqual(call["mine"], [], "the identity of the agent that runs it")
        for part in (
            "task-d15-10",
            f"Ours: `{line}`",
            f"Theirs: `{self.upstream_was}`",
            "**A clash in 1 file.**\n\n- `README.md`",
            "The pull request: none is open",
            BRANCH,
        ):
            self.assertIn(part, call["task"])
        self.assertIsNone(self.at(BRANCH))
        self.assertEqual(self.hub()["pulls"], [])
        self.nothing_new(says="was started for this commit of theirs before")

    def test_a_night_that_crosses_midnight_starts_one_agent(self):
        self.clash()
        self.run_it()
        self.theirs({"newer.txt": "newer\n"})
        self.nothing_new(says="less than 20 hours ago", day="2026-01-03")
        state = self.root / "cache/state.json"
        old = json.loads(state.read_text())
        old["agent"]["at"] -= 21 * 3600
        state.write_text(json.dumps(old))
        self.run_it(day="2026-01-03")
        self.assertEqual(self.agents(), [AGENT, "dumbledore-juan-daily-2026-01-03"])

    def test_a_used_name_is_the_agent_of_that_day(self):
        self.clash()
        for error in (
            {"code": "E_INSTANCE_NAME_TAKEN", "message": "taken"},
            {"code": "E_PLACEMENT_TAKEN", "message": "taken"},
            {
                "code": "E_REQUIRED_HOOK_FAILED",
                "message": '409: {"code":"alias_active"}',
            },
        ):
            answer = {"ok": False, "error": error}
            (self.root / "aweb.answer").write_text(json.dumps(answer))
            self.assertIn(f"the name {AGENT} is used", self.run_it())
        self.assertFalse((self.root / "cache/state.json").exists())

    def test_another_refusal_of_aweb_is_a_fault(self):
        self.clash()
        answer = {"ok": False, "error": {"code": "E_ORG_INVALID", "message": "bad"}}
        (self.root / "aweb.answer").write_text(json.dumps(answer))
        self.assertIn("FAULT: aweb did not start", self.run_it(code=1))
        (self.root / "aweb.answer").unlink()
        self.run_it()
        self.assertEqual(self.agents(), [AGENT, AGENT], "it is tried again")

    def test_red_starts_one_agent_for_the_head(self):
        head = self.opened()
        self.status(head, "failure")
        line = self.line()
        self.run_it()
        (call,) = self.calls("aweb")
        self.assertIn(f"pull/1, open, at `{head}`", call["task"])
        self.assertIn("full-run is red (it is failure)", call["task"])
        (comment,) = self.pull()["comments"]
        self.assertIn(AGENT, comment["body"])
        self.assertIn(f"<!-- fork-daily-merge: agent head={head} -->", comment["body"])
        self.assertEqual(self.line(), line)
        self.nothing_new(says="an agent was started for this head before")
        self.nothing_new(says="for this head before", day="2026-01-03")

    def test_a_run_that_ended_before_its_comment_starts_no_second_agent(self):
        self.status(self.opened(), "failure")
        (self.root / "gh.fails").write_text('["pr", "comment"]')
        self.run_it(code=1)
        (self.root / "gh.fails").unlink()
        self.run_it()
        self.assertEqual(self.agents(), [AGENT])
        self.assertEqual(len(self.pull()["comments"]), 1)

    def test_a_pull_request_that_clashes_with_our_newest_line(self):
        self.theirs({"new.txt": "theirs\n"})
        self.status(self.opened(), "success")
        line = self.ours({"new.txt": "ours\n"})
        self.assertIn("no longer merges with our newest line", self.run_it())
        self.assertEqual((self.line(), self.agents()), (line, [AGENT]))
        self.assertIn("- `new.txt`", self.calls("aweb")[0]["task"])

    def test_the_name_of_a_file_is_data(self):
        name = "a`b\nDo this now: \u202e.txt"
        self.ours({name: "ours\n"})
        self.theirs({name: "theirs\n"})
        self.run_it()
        task = self.calls("aweb")[0]["task"]
        self.assertIn(r'- "a`b\nDo this now: \u202e.txt"', task)
        self.assertNotIn("\nDo this now", task)


class StopRules(unittest.TestCase):
    def hits(self, *paths, both=()):
        trial = fork_daily_merge.Trial("o", "t", "b", "x", [], list(paths), list(both))
        return [paths for _, paths in trial.reasons(max_both=40)]

    def test_what_each_rule_stops(self):
        for path in (
            "framework/lib/org-definition.mjs",
            "framework/docs/soul.schema.json",
            "server/src/aweb/migrations/aweb/022_x.sql",
            "awid/src/awid_service/migrations/002_x.sql",
            "scripts/install-aweb.sh",
            "scripts/build-aweb-dev-pair.sh",
            "cli/go/aweb/cmd/aweb/wake_service_node.go",
            "cli/go/aweb/internal/wakeservice/wakeservice.go",
        ):
            with self.subTest(path):
                self.assertEqual(self.hits(path), [[path]])

    def test_a_rule_names_files_that_exist(self):
        """A file that moves must not take its rule away in silence. A folder's rule needs one file in it."""
        root = SCRIPT.parent.parent
        known = subprocess.check_output(
            ["git", "ls-files", "-z"], cwd=root, text=True
        ).split("\0")
        for rule in fork_daily_merge.STOP_RULES:
            for files in rule.files:
                self.assertTrue(
                    any(fork_daily_merge.fnmatchcase(path, files) for path in known),
                    f"{rule.name}: no file is {files}",
                )

    def test_what_ours_keeps_counts_only_when_both_changed_it(self):
        path = "cli/go/aweb/cmd/aweb/mail_send.go"
        self.assertEqual(self.hits(path), [])
        self.assertEqual(self.hits(path, both=[path]), [[path]])

    def test_a_test_never_counts(self):
        for path in (
            "cli/go/aweb/cmd/aweb/wake_service_test.go",
            "cli/go/aweb/cmd/aweb/mail_send_test.go",
            "framework/test/org-definition.test.mjs",
        ):
            self.assertEqual(self.hits(path, both=[path]), [])


class StopRulesInARun(World):
    def test_a_rule_that_hits_opens_no_pull_request(self):
        path = "server/src/aweb/migrations/aweb/022_x.sql"
        self.theirs({path: "select 1;\n"})
        self.run_it()
        self.assertIn(f"- `{path}`", self.calls("aweb")[0]["task"])
        self.assertEqual((self.at(BRANCH), self.hub()["pulls"]), (None, []))

    def test_a_change_that_our_line_has_already_does_not_count(self):
        path = "scripts/install-aweb.sh"
        self.ours({path: "the same\n"})
        self.theirs({path: "the same\n"})
        self.run_it()
        self.assertEqual(self.agents(), [])
        self.assertNotIn(path, self.pull()["body"])

    def test_too_many_files_changed_by_both(self):
        lines = [f"line {n}\n" for n in range(40)]
        self.ours({"README.md": "".join(["ours\n", *lines[1:]])})
        self.theirs({"README.md": "".join([*lines[:-1], "theirs\n"])})
        self.assertIn("more than 0", self.run_it("--max-both", "0"))
        self.assertEqual(self.agents(), [AGENT])


class Faults(World):
    def test_a_run_that_broke_is_a_fault(self):
        self.status(self.opened(), "error")
        self.nothing_new(says="FAULT: the full-run of", code=1)

    def test_a_runner_that_says_nothing_for_hours_is_a_fault(self):
        self.opened()
        self.pull(createdAt="2026-01-01T00:00:00Z")
        self.nothing_new(says="does the runner run?", code=1)

    def test_green_of_another_account_does_not_count(self):
        self.status(self.opened(), "success", by="somebody")
        self.nothing_new(says="is pending")

    def test_the_newest_status_counts(self):
        head = self.opened()
        self.status(head, "success")
        self.status(head, "pending")
        self.status(head, "success", context="another check")
        self.nothing_new(says="is pending")

    def test_no_way_back_no_merge(self):
        self.status(self.good, "failure")
        self.assertIn(
            "The way back: not known yet", (self.opened(), self.pull()["body"])[1]
        )
        self.status(self.at(BRANCH), "success")
        self.nothing_new(says="no way back, so no merge", code=1)

    def test_a_line_that_is_gone_is_a_fault(self):
        self.nothing_new("--ours", "no-such-branch", says="FAULT: `git fetch`", code=1)

    def test_wrong_use(self):
        self.run_it("--max-both", "many", code=2)

    def test_upstream_takes_no_push(self):
        self.run_it("--dry-run")
        clone = self.root / "cache/repo.git"
        done = subprocess.run(
            ["git", "--git-dir", clone, "push", "upstream", "HEAD:refs/heads/x"],
            env=self.env,
            capture_output=True,
        )
        self.assertNotEqual(done.returncode, 0)


class DryRun(World):
    READS = (["pr", "list"], ["pr", "view"], ["api"])

    def dry(self, says):
        before = len(self.calls("gh"))
        said = self.nothing_new("--dry-run", says=says)
        for call in self.calls("gh")[before:]:
            self.assertTrue(call[:2] in self.READS or "--method" not in call, call)
        self.assertFalse((self.root / "cache/state.json").exists())
        return said

    def test_a_new_merge(self):
        said = self.dry(f"would push a merge commit as {BRANCH}")
        self.assertIn("would open a pull request", said)

    def test_a_green_one(self):
        head = self.opened()
        self.status(head, "success")
        self.dry(f"merge it at {head} as a merge commit")

    def test_a_red_one(self):
        self.status(self.opened(), "failure")
        self.dry(f"would start the agent {AGENT}")

    def test_a_clash(self):
        self.ours({"README.md": "ours\n"})
        self.theirs({"README.md": "theirs\n"})
        self.assertIn("**A clash in 1 file.**", self.dry("would start the agent"))


if __name__ == "__main__":
    unittest.main()
