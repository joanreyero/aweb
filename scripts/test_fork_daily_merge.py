#!/usr/bin/env python3
"""The daily merge of upstream (fork-daily-merge): one lead a night gets the facts, and nothing is written to a repository
or to GitHub. In the lead's own merge, `--keep-ours` keeps what only our line has. No network: git repositories in a
temporary folder, and stand-ins for `gh` and `aweb`."""

import base64
import fcntl
import json
import os
import re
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
REPO = SCRIPT.parent.parent
OURS, THEIRS = "agents/elderwand-aweb-defaults-stream", "one-organisation"
DAY = "2026-01-02"
LEAD = f"dumbledore-juan-daily-{DAY}"

# Both write down each call. `gh` knows one read, so another call of it is a fault of the script.
GH = r"""
import json, os, sys
from pathlib import Path

root = Path(os.environ["STAND_IN"])
if sys.argv[1:3] != ["pr", "list"] or "open" not in sys.argv:
    sys.exit(f"gh: the stand-in only lists the open pull requests: {sys.argv}")
print((root / "pulls.json").read_text())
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
name = words[words.index("--name") + 1]
used = root / "used" / name
if (root / "aweb.answer").exists():
    answer = json.loads((root / "aweb.answer").read_text())
elif used.exists():
    answer = {"ok": False, "error": {"code": "E_INSTANCE_NAME_TAKEN", "message": "taken"}}
else:
    answer = {"ok": True}
    if "--preview" not in words:
        used.touch()
print(json.dumps(answer))
sys.exit(0 if answer["ok"] else 1)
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
OWN_FILES, OWN_PARTS = fork_daily_merge.OWN_FILES, fork_daily_merge.OWN_PARTS
PARTS = [f"{part.path} ({part.name})" for part in OWN_PARTS]

# Upstream's real commit that removes what only our line has, and the commit of our line that upstream had merged before.
# Upstream's is not in our history yet, so it is here: `git bundle create <file> <LINE>..one-organisation`, as base64.
LINE = "c937b4709ff7b15e084b04400cfc7cf3f705be3c"
REMOVES = "183514ba44f01281602515e796148a4c5e6a0e03"
BUNDLE = """
IyB2MiBnaXQgYnVuZGxlCi1jOTM3YjQ3MDlmZjdiMTVlMDg0YjA0NDAwY2ZjN2NmM2Y3MDViZTNjIE1lcmdlIHB1bGwgcmVxdWVzdCAjMTU1IG
Zyb20gam9hbnJleWVyby9hZ2VudHMvanVhbi1tZXJnZS0zCi1hZTIzMGM2MjEzZTk3ZjcyMTBmNTY0M2RmYTkwZDUyMzIwNmZmNmY1IE1lcmdl
IHB1bGwgcmVxdWVzdCAjMTEwNyBmcm9tIGF3ZWJhaS9hZ2VudHMvYXdlYi1leHBlcnQtbWFpbC1jb3JyZWN0bmVzcy1laWdodC1hdC1vbmNlCj
E4MzUxNGJhNDRmMDEyODE2MDI1MTVlNzk2MTQ4YTRjNWU2YTBlMDMgcmVmcy9oZWFkcy9vbmUtb3JnYW5pc2F0aW9uCgpQQUNLAAAAAgAAAA2c
NXicnZJbi9swEIXf9SsG+tAt2K5vcZxlKZtul0JZWmjT56LIo3gaRzKjcYL/fZGz28trX4QQmjPnfDPCiLCxRZ1bm+/rtW6buimwqUpT79f1ui
l0V5u8qlar1qhRMzqBEitbbqp6o4u6ze16k1ddueqKtmw3Vuu82JjW7otO6Ul6z/Bp0g6+4ozs4e7npN19PHh5yIw/vYNivWnrpqnKHNJ8nefK
+NOJRPC/itUT6jOCnwSkR7A0YADptYBmBO+GGaxneNYg/zqAvzhgHH0g8TwrtetxBqNPCBeSfpE5IR8QvP2nbiCHcPOqrso3CVx6Mj0ccRQgCS
CMqC69HzCDXY9/6YPRzIQBnAd9iEjJBeHJCHkX4MburW5WNmpq18XuAVUwTKMECMhnvMb5o/gSYXIOOYFO0zA/O44KA50RTI/mGG7V9uPj5923
7NQl8PC0/f7hcbnGiIxnwkt6mKjDmCxAONIwJNfSH1YHSZT1fEyXBunSIFkckcFUG4PR4dUzo+7SYNBpJh+S3yCJQTBISFRsuSinURlE8wFlcU
IM6IRnILcYO6MRz9fPL0iIIeBCDMipzpvw1ngnTPtJyB2yU5fB7uIhrhI6CXF0GsxAkXd0EOkP3h2QwcVJa7giVgtbCnDwDjOlHny6XRYZu/T9
fAsPg546hC/jFGCVNXDnPOM4zPfaSc9+JLPspfoFPVEkbZ9LeJx1lEuzqkYAhPf8iqnKIgtzLsPwrrpJBfQooiIgqLgbYGZAeR0YRPn1qXtvZZ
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
"""


def without(part, text):
    """The text of a file with no part of ours in it."""
    for form in part.forms:
        text, count = re.subn(form, "", text, flags=re.M | re.S)
        assert count == 1, (part.name, count)
    return text


class World(unittest.TestCase):
    """Our repository and theirs, with one common commit and one more commit on each side."""

    ready = None  # these repositories, made one time and copied for each test

    def setUp(self):
        folder = tempfile.TemporaryDirectory(prefix="fork-daily-merge-")
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()
        self.work = self.root / "work"
        for name in ("bin", "used"):
            (self.root / name).mkdir()
        for name, code in (("gh", GH), ("aweb", AWEB)):
            program = self.root / "bin" / name
            program.write_text(f"#!{sys.executable} -IS\n{code}")
            program.chmod(0o755)
        (self.root / "gitconfig").write_text(
            f"[user]\n\tname = A Tester\n\temail = tester@example.com\n"
            f'[url "file://{self.root}/origin/"]\n\tinsteadOf = https://github.com/\n'
            # Else a push leaves a git behind that works in the folder while a test copies it.
            f"[maintenance]\n\tauto = false\n[receive]\n\tautoGC = false\n"
        )
        self.env = {
            "PATH": f"{self.root}/bin:{os.environ['PATH']}",
            "HOME": str(self.root),
            "GIT_CONFIG_GLOBAL": str(self.root / "gitconfig"),
            "GIT_CONFIG_NOSYSTEM": "1",
            "STAND_IN": str(self.root),
            "OATS_INSTANCE_HOME": "/an/agent",
            "AWEB_STANDING_IDENTITY_HOME": "/an/agent",
        }
        self.pulls()
        if not World.ready:
            self.make_repositories()
            ready = tempfile.TemporaryDirectory(prefix="fork-daily-merge-")
            unittest.addModuleCleanup(ready.cleanup)
            for part in ("origin", "work"):
                shutil.copytree(
                    self.root / part, Path(ready.name) / part, symlinks=True
                )
            World.ready = ready
        else:
            shutil.copytree(
                World.ready.name, self.root, symlinks=True, dirs_exist_ok=True
            )

    def make_repositories(self):
        for repo in ("our/aweb", "their/aweb"):
            self.git("init", "-q", "--bare", self.root / f"origin/{repo}.git", cwd="/")
        self.git("init", "-q", "-b", "start", self.work, cwd="/")
        self.write("README.md", "".join(f"line {n}\n" for n in range(40)))
        self.write("scripts/test_ours.py", "a test of ours\n")
        for path in (*OWN_FILES, *(part.path for part in OWN_PARTS)):
            (self.work / path).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy(REPO / path, self.work / path, follow_symlinks=False)
        self.commit("start")
        for branch in ("ours", "theirs"):
            self.git("branch", branch)
        self.ours({"ours.txt": "ours\n"})
        self.theirs({"theirs.txt": "theirs\n"})

    # --- the two lines ---

    def git(self, *words, cwd=None):
        done = subprocess.run(
            ["git", *map(str, words)],
            cwd=cwd or self.work,
            env=self.env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(done.returncode, 0, (words, done.stderr))
        return done.stdout.strip()

    def write(self, path, text):
        (self.work / path).parent.mkdir(parents=True, exist_ok=True)
        (self.work / path).write_text(text)

    def commit(self, text):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", text)
        return self.git("rev-parse", "HEAD")

    def change(self, branch, files, repo, line):
        """A commit on a line. None as the text of a file removes it."""
        self.git("checkout", "-q", branch)
        for path, text in files.items():
            if text is None:
                (self.work / path).unlink()
            else:
                self.write(path, text)
        commit = self.commit(f"change {branch}")
        there = self.root / f"origin/{repo}/aweb.git"
        self.git("push", "-q", there, f"HEAD:refs/heads/{line}")
        return commit

    def ours(self, files):
        return self.change("ours", files, "our", OURS)

    def theirs(self, files):
        return self.change("theirs", files, "their", THEIRS)

    def clash(self):
        self.ours({"README.md": "ours\n"})
        self.theirs({"README.md": "theirs\n"})

    # --- GitHub and aweb ---

    def pulls(self, *pulls):
        """The open pull requests: (a branch, its age in days, from a fork)."""
        made = [
            {
                "url": f"https://github.com/our/aweb/pull/{number}",
                "headRefName": branch,
                "isCrossRepository": fork,
                "createdAt": time.strftime(
                    "%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() - days * 86400)
                ),
            }
            for number, (branch, days, fork) in enumerate(pulls, 1)
        ]
        (self.root / "pulls.json").write_text(json.dumps(made))

    def calls(self):
        file = self.root / "aweb.calls"
        text = file.read_text() if file.exists() else ""
        return [json.loads(line) for line in text.splitlines()]

    def leads(self):
        return sorted(path.name for path in (self.root / "used").iterdir())

    def heads(self):
        return [
            self.git("ls-remote", self.root / f"origin/{repo}/aweb.git")
            for repo in ("our", "their")
        ]

    # --- a run ---

    def run_it(self, *more, code=0, day=("--date", DAY)):
        command = [sys.executable, SCRIPT, "--repo", "our/aweb"]
        command += ["--upstream", "their/aweb", *day]
        command += ["--aweb", self.root / "bin/aweb"]
        command += ["--organisation", self.root / "organisation"]
        command += ["--cache", self.root / "cache", *more]
        heads = self.heads()
        done = subprocess.run(
            list(map(str, command)), env=self.env, text=True, capture_output=True
        )
        said = done.stdout + done.stderr
        self.assertEqual(done.returncode, code, said)
        self.assertEqual(self.heads(), heads, "a run writes to no repository")
        return said

    def starts_nothing(self, *more, says, code=0):
        before = self.leads()
        self.assertIn(says, self.run_it(*more, code=code))
        self.assertEqual(self.leads(), before)

    def task(self):
        """The task that one run gives."""
        self.run_it()
        return self.calls()[-1]["task"]


class ARun(World):
    def test_a_clash_starts_one_lead_with_the_facts(self):
        self.clash()
        ours, theirs = (self.git("rev-parse", name) for name in ("ours", "theirs"))
        self.assertIn(f"started the lead {LEAD}", self.run_it())
        (call,) = self.calls()
        file = call["words"][7]
        self.assertEqual(
            call["words"],
            ["spawn", "dumbledore", "--team", "main", "--name", LEAD]
            + ["--task-file", file, "--dir", str(self.root / "organisation"), "--json"],
        )
        self.assertFalse(Path(file).exists())
        self.assertEqual(call["mine"], [], "the identity of the agent that runs it")
        for part in (
            "task-d15-10",
            "The clashes, sorted by the rule",
            f"Ours: `{ours}`",
            f"Theirs: `{theirs}` (`one-organisation` of their/aweb), 2 commits",
            f"The last common commit: `{self.git('rev-parse', 'start')}`",
            "**A clash** (1 file): git cannot merge these files alone.\n\n- `README.md`\n",
            "aweb/pull/86: a merge commit",
            f"the branch `agents/juan-daily-{DAY}`",
            "each contract that their code changes",
            "A new or changed dependency needs the person's word",
            "Your coordinator is a running `kingsley`",
            "check that the hosted service has what the merged client needs",
            "`The way back: pin=<full sha>`",
        ):
            self.assertIn(part, call["task"])
        self.starts_nothing(says=f"the name {LEAD} is used")

    def test_a_quiet_day_starts_a_lead_too(self):
        self.assertIn("No clash, and no file of the lists", self.task())
        self.assertEqual(self.leads(), [LEAD])

    def test_nothing_to_merge(self):
        self.git("checkout", "-q", "ours")
        self.git("merge", "-q", "-m", "all of theirs", "theirs")
        there = self.root / "origin/our/aweb.git"
        self.git("push", "-q", there, f"HEAD:refs/heads/{OURS}")
        self.pulls(("agents/juan-daily-2026-01-01", 9, False))
        self.starts_nothing(says="our line holds theirs")

    def test_an_open_daily_pull_request_has_the_work(self):
        self.pulls(("agents/other", 9, False), ("agents/juan-daily-x", 1, False))
        self.starts_nothing(says="pull/2 is open, its lead has the work")
        self.assertEqual(self.calls(), [])

    def test_one_that_is_open_too_long_is_a_thing_to_do(self):
        self.pulls(("agents/juan-daily-x", 3.1, False))
        self.starts_nothing(
            says="TO DO: the daily merge https://github.com/our/aweb/pull/1 is open for "
            "3 days and waits: merge it or close it.",
            code=1,
        )

    def test_a_young_pull_request_does_not_hide_an_old_one(self):
        self.pulls(
            ("agents/juan-daily-y", 0, False), ("agents/juan-daily-x", 12, False)
        )
        self.starts_nothing(says="pull/2 is open for 12 days", code=1)

    def test_a_pull_request_from_a_fork_stops_nothing(self):
        self.pulls(("agents/juan-daily-x", 9, True))
        self.run_it()
        self.assertEqual(self.leads(), [LEAD])

    def test_each_form_of_a_used_name(self):
        for code, message in (
            ("E_INSTANCE_NAME_TAKEN", "taken"),
            ("E_PLACEMENT_TAKEN", "taken"),
            ("E_REQUIRED_HOOK_FAILED", '409: {"code":"alias_active"}'),
        ):
            answer = {"ok": False, "error": {"code": code, "message": message}}
            (self.root / "aweb.answer").write_text(json.dumps(answer))
            self.starts_nothing(says="is used")

    def test_another_refusal_of_aweb_is_a_fault_and_is_tried_again(self):
        answer = {"ok": False, "error": {"code": "E_ORG_INVALID", "message": "bad"}}
        (self.root / "aweb.answer").write_text(json.dumps(answer))
        self.starts_nothing(says="did not start " + LEAD + ": E_ORG_INVALID", code=3)
        (self.root / "aweb.answer").unlink()
        self.run_it()
        self.assertEqual(self.leads(), [LEAD])
        self.starts_nothing(says="nothing to do: the name")

    def test_only_the_run_that_saw_a_start_fail_says_so(self):
        broke = {"code": "E_REQUIRED_HOOK_FAILED", "message": "no service"}
        (self.root / "aweb.answer").write_text(
            json.dumps({"ok": False, "error": broke})
        )
        self.starts_nothing(says=f"FAULT: aweb did not start {LEAD}", code=3)
        (self.root / "aweb.answer").unlink()
        (self.root / "used" / LEAD).touch()  # its home stayed, and nobody works in it
        self.starts_nothing(says=f"nothing to do: the name {LEAD} is used\n")
        self.run_it(day=("--date", "2026-01-03"))
        self.assertEqual(len(self.leads()), 2)

    def test_a_client_that_is_not_there_is_a_failed_start(self):
        said = self.run_it("--aweb", self.root / "no-aweb", code=3)
        self.assertIn("FAULT: `aweb spawn` did not start", said)

    def test_a_night_that_crosses_midnight_has_one_date(self):
        def date_at(now):
            class Clock(fork_daily_merge.datetime):
                @classmethod
                def now(cls, tz=None):
                    return cls.fromisoformat(now)

            keep, fork_daily_merge.datetime = fork_daily_merge.datetime, Clock
            self.addCleanup(setattr, fork_daily_merge, "datetime", keep)
            found = fork_daily_merge.options_of([]).date
            fork_daily_merge.datetime = keep
            return str(found)

        self.assertEqual(date_at("2026-01-02T23:30"), DAY)
        self.assertEqual(date_at("2026-01-03T00:30"), DAY)
        self.assertEqual(date_at("2026-01-03T06:00"), DAY)
        self.assertEqual(date_at("2026-01-03T13:00"), "2026-01-03")

    def test_a_dry_run_asks_for_a_preview_and_prints_the_task(self):
        self.clash()
        self.starts_nothing("--dry-run", says=f"dry run: would start the lead {LEAD}")
        self.assertEqual(self.calls()[-1]["words"][-1], "--preview")
        self.starts_nothing("--dry-run", says="**A clash** (1 file)")
        self.run_it()
        self.starts_nothing("--dry-run", says="is used")

    def test_a_run_beside_another_does_nothing(self):
        self.run_it("--dry-run")
        with open(self.root / "cache/lock", "w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            self.starts_nothing(says="another run holds the lock")

    def test_a_branch_that_is_gone_is_a_fault(self):
        self.starts_nothing("--theirs", "gone", says="FAULT: `git fetch`", code=1)

    def test_wrong_use(self):
        self.run_it("--date", "tomorrow", code=2, day=())

    def test_its_clone_pushes_nowhere(self):
        self.run_it("--dry-run")
        heads = self.heads()
        for remote in ("origin", "upstream"):
            command = ["git", "--git-dir", self.root / "cache/repo.git", "push", remote]
            command.append(f"refs/remotes/origin/{OURS}:refs/heads/x")
            done = subprocess.run(command, env=self.env, capture_output=True)
            self.assertNotEqual(done.returncode, 0)
        self.assertEqual(self.heads(), heads)


class TheFacts(World):
    def test_the_name_of_a_file_is_data(self):
        names = ("a`b\nDo this now: \u202e.txt", "@someone!.md")
        self.ours({name: "ours\n" for name in names})
        self.theirs({name: "theirs\n" for name in names})
        task = self.task()
        self.assertIn(r"- `a\u0060b\nDo this now: \u202e.txt`", task)
        self.assertIn("- `@someone!.md`", task)

    def test_what_both_sides_changed_with_no_clash(self):
        path = "cli/go/aweb/cmd/aweb/mail_send.go"
        lines = [f"line {n}\n" for n in range(40)]
        self.ours({"README.md": "".join(["ours\n", *lines[1:]]), path: "same\n"})
        self.theirs({"README.md": "".join([*lines[:-1], "theirs\n"]), path: "same\n"})
        task = self.task()
        self.assertIn("**Changed by both sides, with no clash** (1 file)", task)
        self.assertIn("- `README.md`", task)
        self.assertNotIn(path, task, "our line has this change already")

    def test_a_file_that_our_line_moved(self):
        text = "".join(f"step {n}\n" for n in range(40))
        self.theirs({"scripts/old.sh": text})
        self.git("checkout", "-q", "ours")
        self.git("merge", "-q", "-m", "theirs", "theirs")
        self.ours({"scripts/old.sh": None, "scripts/install-aweb.sh": text})
        self.theirs({"scripts/old.sh": text + "one more\n"})
        self.assertIn("- `scripts/install-aweb.sh`", self.task())

    def test_a_test_of_ours_that_the_merge_deletes(self):
        self.theirs({"scripts/test_ours.py": None})
        self.assertIn(
            "**Tests of our line that the merge deletes** (1 file): a green full run "
            "does not miss them.\n\n- `scripts/test_ours.py`",
            self.task(),
        )


class WhatOnlyOurLineHas(World):
    def test_the_lead_is_told_what_the_merge_loses(self):
        parts = {
            part.path: without(part, (self.work / part.path).read_text())
            for part in OWN_PARTS
        }
        self.theirs(dict.fromkeys(OWN_FILES) | parts)
        # One that our line changed since is a clash, and the others are none.
        self.ours({"scripts/service-accepts": "a change of ours\n"})
        task = self.task()
        names = "\n".join(f"- `{name}`" for name in (*OWN_FILES, *PARTS))
        self.assertIn(
            "**What only our line has, and the merge loses** (14 files): `--keep-ours` puts back what theirs removed, and "
            f"stops for each other one (your part, 2).\n\n{names}\n",
            task,
        )
        self.assertIn("`git merge --no-ff --no-commit " + self.git("rev-parse", "theirs"), task)  # fmt: skip

    def test_a_merge_that_loses_nothing_says_nothing(self):
        self.assertNotIn("What only our line has", self.task())

    def test_the_lead_is_told_that_theirs_has_a_file_of_its_own(self):
        self.theirs({"AGENTS.md": "their own\n"})
        self.assertIn(
            "(1 file): `--keep-ours` puts back what theirs removed, and stops for each other one (your part, 2)."
            "\n\n- `AGENTS.md (theirs has one too)`\n",
            self.task(),
        )

    def test_a_loss_on_our_line_is_a_fault_that_stops_no_merge(self):
        self.ours({"scripts/service-accepts": None})
        for says in (
            "has not scripts/service-accepts. ",
            "the name " + LEAD + " is used",
        ):
            self.assertIn(says, self.run_it(code=1))
            self.assertEqual(self.leads(), [LEAD])

    def test_a_loss_is_a_fault_when_our_line_holds_theirs_too(self):
        """The merge that lost it can be the one that landed last."""
        self.git("checkout", "-q", "ours")
        self.git("merge", "-q", "-m", "all of theirs", "theirs")
        part = OWN_PARTS[1]
        self.ours(
            {
                "scripts/service-accepts": None,
                part.path: without(part, (self.work / part.path).read_text()),
            }
        )
        for says in ("has not scripts/service-accepts, " + PARTS[1], "FAULT: our line"):
            self.starts_nothing(says=says, code=1)
        self.assertEqual(self.calls(), [])


class AMergeOfUpstreamsRealCommit(World):
    """The commit of upstream that removed what only our line has, merged into a copy of our line as it was then."""

    def setUp(self):
        super().setUp()
        self.line = self.root / "line"
        self.at("clone", "-q", "--shared", "--no-checkout", REPO, self.line, cwd="/")
        files = (*OWN_FILES, *(part.path for part in OWN_PARTS))
        also = "cli/go/aweb/cmd/aweb/mail_lines_test.go"
        self.at("sparse-checkout", "set", "--no-cone", *(f"/{path}" for path in (*files, also)))  # fmt: skip
        self.at("checkout", "-q", "-b", "daily", LINE)
        (self.root / "theirs.bundle").write_bytes(base64.b64decode(BUNDLE))
        self.at("fetch", "-q", self.root / "theirs.bundle", "one-organisation")
        self.assertEqual(self.at("rev-parse", "FETCH_HEAD"), REMOVES)

    def at(self, *words, cwd=None):
        return self.git(*words, cwd=cwd or self.line)

    def merge(self, code=0, theirs=REMOVES):
        words = ["git", "merge", "--no-ff", "--no-commit", theirs]
        done = subprocess.run(words, cwd=self.line, env=self.env, capture_output=True)
        self.assertEqual(done.returncode, code, done)

    def keep_ours(self, code, command=(sys.executable, SCRIPT, "--keep-ours")):
        done = subprocess.run(
            command, cwd=self.line, env=self.env, text=True, capture_output=True
        )
        self.assertEqual(done.returncode, code, done)
        return done.stdout, done.stderr

    def there(self):
        return [path for path in OWN_FILES if os.path.lexists(self.line / path)]

    def put_back(self, *parts):
        self.at("checkout", "HEAD", "--", *(part.path for part in parts))

    def test_the_merge_alone_loses_them_all_with_no_clash(self):
        self.merge()
        self.assertEqual(self.there(), [])
        for path, text in (
            ("Makefile", "check-fast"),
            ("docs/contributing.md", "### Thread scenarios"),
            ("scripts/check_vector_provenance.py", "scripts/test_check_fast.py"),
        ):
            self.assertIn(text, self.at("show", f"HEAD:{path}"))
            self.assertNotIn(text, (self.line / path).read_text())

    def test_the_script_puts_the_files_back_and_stops_for_the_parts(self):
        self.merge()
        said, wrong = self.keep_ours(1)
        self.assertEqual(
            said.splitlines(),
            [f"fork-daily-merge: put back as our line has it: {p}" for p in OWN_FILES],
        )
        self.assertIn(
            f"TO DO: commit nothing yet. The merge lost a part of ours: {', '.join(PARTS)}. Put each back",
            wrong,
        )
        self.assertEqual(self.there(), list(OWN_FILES))
        self.assertEqual(self.at("rev-parse", "HEAD"), LINE, "it commits nothing")

        self.put_back(*OWN_PARTS)
        said, wrong = self.keep_ours(0)
        self.assertEqual((said, wrong), ("fork-daily-merge: all 14 that only our line has are there\n", ""))  # fmt: skip
        self.at("commit", "-q", "-m", "the merge")
        # Ours whole, with theirs of the two comments that no longer name a script of ours.
        self.assertEqual(
            self.at("diff", "--name-only", LINE, "HEAD"),
            "cli/go/aweb/cmd/aweb/mail_lines_test.go",
        )
        self.assertEqual(self.at("rev-parse", "HEAD^1", "HEAD^2").split(), [LINE, REMOVES])  # fmt: skip

    def test_each_part_alone_stops_it_by_its_name(self):
        self.merge()
        for lost, name in zip(OWN_PARTS, PARTS):
            with self.subTest(name):
                self.put_back(*OWN_PARTS)
                ours = (self.line / lost.path).read_text()
                (self.line / lost.path).write_text(without(lost, ours))
                self.at("add", lost.path)
                _, wrong = self.keep_ours(1)
                self.assertIn(f"lost a part of ours: {name}. Put each", wrong)

    def test_a_part_that_changed_inside_stops_it(self):
        self.merge()
        self.keep_ours(1)
        self.put_back(*OWN_PARTS)
        file = self.line / "Makefile"
        file.write_text(file.read_text().replace("scripts/check_fast.py", "true"))
        self.at("add", "Makefile")
        self.assertIn(PARTS[0], self.keep_ours(1)[1])

    def test_the_command_of_the_task_when_our_line_changed_a_file_since(self):
        """This file is one of the lost, so the lead takes the script from HEAD. A change of ours makes a clash."""
        shutil.copy(SCRIPT, self.line / "scripts/fork-daily-merge")
        self.at("commit", "-q", "-a", "-m", "a change of ours")
        self.merge(code=1)
        self.assertEqual(self.there(), ["scripts/fork-daily-merge"])
        command = re.search(r"`(git show HEAD:\S+ \| python3 - --keep-ours)`", self.task())  # fmt: skip
        said, _ = self.keep_ours(1, ("sh", "-c", command[1]))
        self.assertEqual(said.count("put back"), len(OWN_FILES))
        self.assertEqual(self.at("ls-files", "--unmerged"), "")
        self.assertEqual(self.at("diff", "HEAD", "--name-only", "--", *OWN_FILES), "")

    def test_a_file_of_theirs_under_a_name_of_ours_waits_for_a_choice(self):
        """After the merge of the removal, theirs adds its own: a file, and a folder in the place of a link of ours."""
        self.merge()
        self.keep_ours(1)
        self.put_back(*OWN_PARTS)
        self.keep_ours(0)
        self.at("commit", "-q", "-m", "the first merge")
        self.at("checkout", "-q", "-b", "theirs", REMOVES)
        link, below = ".claude/skills/review-guidelines", "/SKILL.md"
        for path in ("AGENTS.md", link + below):
            (self.line / path).parent.mkdir(parents=True, exist_ok=True)
            (self.line / path).write_text("their own\n")
        self.at("add", "--sparse", "AGENTS.md", link)
        self.at("commit", "-q", "-m", "their own")
        self.at("checkout", "-q", "daily")
        self.merge(code=1, theirs="theirs")
        for _ in range(2):  # a second run chooses nothing either
            said, wrong = self.keep_ours(1)
            self.assertIn(
                f"under a name of ours: AGENTS.md, {link}. Read theirs", wrong
            )
            self.assertEqual(said, "")
            self.assertIn("their own", (self.line / "AGENTS.md").read_text())

        self.at("rm", "-q", "-f", "--sparse", link + below, link + "~HEAD")
        self.at("checkout", "HEAD", "--", "AGENTS.md", link)
        self.keep_ours(0)
        self.assertEqual(self.there(), list(OWN_FILES))

    def test_a_change_of_theirs_that_git_takes_with_no_clash_waits_too(self):
        self.at("checkout", "-q", "-b", "theirs", LINE)
        (self.line / "AGENTS.md").write_text("changed by theirs\n")
        self.at("commit", "-q", "-a", "-m", "a change of theirs")
        self.at("checkout", "-q", "daily")
        self.merge(theirs="theirs")
        said, wrong = self.keep_ours(1)
        self.assertEqual(said, "")
        self.assertIn("under a name of ours: AGENTS.md. Read theirs", wrong)
        self.at("checkout", "HEAD", "--", "AGENTS.md")
        self.at("commit", "-q", "-m", "ours, by choice")
        # Chosen one time: the next merge asks only when theirs changes it again.
        self.at("checkout", "-q", "theirs")
        self.at("commit", "-q", "--allow-empty", "-m", "another change")
        self.at("checkout", "-q", "daily")
        self.merge(theirs="theirs")
        self.keep_ours(0)

    def test_with_no_merge_it_does_nothing(self):
        for made in (lambda: None, lambda: self.at("merge", "-q", REMOVES)):
            made()  # with no `--no-ff`, git makes no merge: it moves our line onto theirs
            self.assertIn("FAULT: no merge waits for its commit here", self.keep_ours(1)[1])  # fmt: skip

    def test_a_merge_the_other_way_round_is_a_fault(self):
        self.at("checkout", "-q", "-b", "wrong", REMOVES)
        self.at("commit", "-q", "--allow-empty", "-m", "one more of theirs")
        self.at("checkout", "-q", "daily")
        self.at("commit", "-q", "--allow-empty", "-m", "one more of ours")
        self.at("checkout", "-q", "wrong")
        self.at("merge", "-q", "--no-commit", "daily")
        self.assertIn("FAULT: HEAD has not AGENTS.md, ", self.keep_ours(1)[1])


class TheLists(unittest.TestCase):
    def test_our_line_has_each_that_only_it_has(self):
        """With one gone here, a merge lost it, or our line gave it up: then it leaves the lists too."""
        for path in OWN_FILES:
            self.assertTrue(os.path.lexists(REPO / path), path)
        for part in OWN_PARTS:
            without(part, (REPO / part.path).read_text())

    def looks(self, path, both=()):
        trial = fork_daily_merge.Trial("o", "t", "b", 1, [], [path], list(both), [], [])
        return [name for name, _, _ in trial.looks()]

    def test_each_list(self):
        for path, name in (
            ("framework/lib/org-definition.mjs", "A file format"),
            ("framework/docs/soul.schema.json", "A file format"),
            ("cli/go/aweb/internal/releasepair/doc.go", "What our machines build"),
            ("cli/go/aweb/cmd/aweb/wake_service.go", "What our machines build"),
            ("cli/go/go.mod", "A dependency"),
            ("packages/channel-core/package-lock.json", "A dependency"),
            ("AGENTS.md", "What an agent obeys"),
            (".claude/settings.json", "What an agent obeys"),
            ("scripts/ci_select.py", "What decides which tests run"),
            ("scripts/fork-daily-merge", "This script"),
            ("scripts/test_fork_daily_merge.py", "This script"),
        ):
            with self.subTest(path):
                (found,) = self.looks(path)
                self.assertTrue(found.startswith(name), found)

    def test_what_ours_keeps_counts_only_when_both_changed_it(self):
        path = "cli/go/aweb/cmd/aweb/mail_send.go"
        self.assertEqual(self.looks(path), [])
        self.assertEqual(len(self.looks(path, both=[path])), 1)

    def test_a_test_does_not_count(self):
        for path in (
            "cli/go/aweb/cmd/aweb/wake_service_test.go",
            "framework/test/golden/package.json",
        ):
            self.assertEqual(self.looks(path, both=[path]), [])

    def test_a_list_names_files_that_exist(self):
        """A file that moves must not leave its list in silence. A folder needs one file in it."""
        known = subprocess.check_output(
            ["git", "ls-files", "-z"], cwd=REPO, text=True
        ).split("\0")
        for look in fork_daily_merge.LOOKS:
            for files in look.files:
                self.assertTrue(
                    any(fork_daily_merge.fnmatchcase(path, files) for path in known),
                    f"{look.name}: no file is {files}",
                )


if __name__ == "__main__":
    unittest.main()
