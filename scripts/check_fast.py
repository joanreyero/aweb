#!/usr/bin/env python3
"""The fast check: a developer tests only what a change touches, in one to two minutes (`make check-fast`).

It takes the change of this branch, committed or not, since its merge base with the line, maps each changed path to a
part of the repository, and runs that part's build and type checks and the tests that bear on the change. It needs no
PostgreSQL, no Redis, no Docker and no hosted service: a test that needs one is left to the full run, and the last line
says so. A path that the map cannot follow is never passed over: the last line then says that the change needs the full
gate, and the exit code is 6.

    python3 scripts/check_fast.py [--slow] [<base ref>]

Exit codes: 0 green; 1 red; 2 no merge base with the base ref; 5 not started, the machine is too busy; 6 green, but the
change needs the full gate.
"""

import json
import os
import re
import subprocess
import sys
import tempfile
import time
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from dataclasses import dataclass, field
from pathlib import Path, PurePosixPath

ROOT = Path(__file__).resolve().parent.parent
LINE = "origin/agents/elderwand-aweb-defaults-stream"

GREEN, RED, NO_BASE, TOO_BUSY, NEEDS_THE_FULL_GATE = 0, 1, 2, 5, 6

# The native client's Go code. What lies beside it in cli/go is the frozen aw, which this line does not change.
CLIENT = "cli/go/aweb"
# These two hold most of the client's test time, so their tests run in several processes at once.
SPLIT = ("aweb/cmd/aweb", "aweb/internal/wake")
# Tests that take from 24 s to 137 s each, most of it waiting (TestChannelStdio: 66 s together). Each runs only when the
# change touches one of the paths that it names, or with --slow; else it is left to the full run, by number.
SLOW = {
    "TestTheEverydayVerbsReachTheFramework": ("cmd/aweb/spawn", "cmd/aweb/framework"),
    "TestAwebJSONBeforeSpawnIsTheFrameworksToo": (
        "cmd/aweb/spawn",
        "cmd/aweb/framework",
    ),
    "TestChannelStdio": ("cmd/aweb/channel", "internal/channelstdio"),
    "TestRefusedMessageReturnsFromFreshSnapshot": ("internal/wake/refused_snapshot",),
    "TestPersistentRefusalBacksOffAndResumeRecovers": (
        "internal/wake/refusal_backoff",
    ),
    "TestBrokerCursorPersistentRefusalBacksOff": ("internal/wake/cursor",),
}
# The native client's real stack starts the server and awid on PostgreSQL. Such a test fails with this text when there is
# no PostgreSQL (stack_test.go, stack_unix_test.go), and the fast check gives it none.
NEEDS_POSTGRESQL = "PGHOST must name the host PostgreSQL"
REAL_STACK = "TestRealStack"
# What scripts/test-egress/native.py prints when a test called a public host, or when it failed itself.
GUARD_REFUSED = ("TEST EGRESS DENIED", "TEST EGRESS GUARD ERROR")

# The Node packages with tests. The other four build channel-core in, and their builds write channel-core's dist, so
# they run one after the other.
CORE = "channel-core"
BUILD_CORE_IN = ("channel", "channel-standing", "pi-extension", "pi-standing")
# The desktop and the other packages in the framework, its images, and what many of its tests share.
FRAMEWORK_NOT_FOLLOWED = (
    "framework/packages",
    "framework/container",
    "framework/tests",
    "framework/test/helpers",
    "framework/test/fixtures",
    "framework/test/golden",
)
PYTHON_PARTS = ("server", "awid", "key-holder", "mailbox-verifier")
# Its tests need no database and no service, and take 2 s. The other parts have no mark for such a test.
RUNS_WITH_NO_SERVICE = "mailbox-verifier"

# A change to these changes what every test of their part runs on.
MANIFESTS = {
    "package.json",
    "package-lock.json",
    "pyproject.toml",
    "uv.lock",
    "go.mod",
    "go.sum",
}


@dataclass
class Plan:
    """What a change selects."""

    go: list[str] = field(default_factory=list)  # changed paths of the client
    packages: set[str] = field(default_factory=set)
    framework: bool = False
    framework_tests: set[str] = field(default_factory=set)
    python: dict[str, list[str]] = field(default_factory=dict)
    scripts: set[str] = field(default_factory=set)
    documents: bool = False
    named: set[str] = field(
        default_factory=set
    )  # files that a test of the client can read by name
    left: set[str] = field(default_factory=set)
    unfollowed: list[str] = field(default_factory=list)
    with_slow: bool = False


def under(path: str, *trees: str) -> bool:
    return any(path == tree or path.startswith(tree + "/") for tree in trees)


def workers_at(load: float) -> int:
    """How many things run at once on a machine with this load. 0: do not start."""
    return 4 if load <= 8 else 2 if load <= 24 else 0


def exit_of(green: bool, unfollowed: list[str]) -> int:
    return RED if not green else NEEDS_THE_FULL_GATE if unfollowed else GREEN


def framework_tests_of(path: str, exists) -> set[str]:
    """The framework test files that carry the name of a changed file, of its capability, or of both.

    `lib/hook-env.mjs` has `hook-env.test.mjs`; `capabilities/aweb-messaging/lib/stream-bridge.mjs` has
    `aweb-messaging-stream-bridge.test.mjs`; `capabilities/aweb-memory/lib/memory.mjs` has `aweb-memory.test.mjs`.
    """
    if path.startswith("framework/test/") and path.endswith(".test.mjs"):
        return {path} if exists(path) else set()
    stem = PurePosixPath(path).name.split(".")[0]
    names = {stem}
    if capability := re.search(r"/capabilities/([^/]+)/", path):
        names |= {capability[1], f"{capability[1]}-{stem}"}
    return {test for name in names if exists(test := f"framework/test/{name}.test.mjs")}


def plan_of(changed: list[str], exists) -> Plan:
    """The map from a changed path to what the fast check runs for it."""
    plan = Plan()
    for path in changed:
        name = PurePosixPath(path).name
        part = path.split("/")[0]
        if under(path, CLIENT):
            plan.go.append(path)
        elif under(path, "changelog", "knowledge") or (
            path.endswith(".md") and part not in PYTHON_PARTS
        ):
            plan.documents = True
            if part == "framework":
                plan.framework = True
                plan.left.add("the framework's other tests")
            if part in ("docs", "awid"):
                plan.left.add("the server's tests that read the documents")
        elif name in MANIFESTS or not exists(path):
            plan.unfollowed.append(path)
        elif under(path, "docs", "test-vectors"):
            plan.documents = True
            plan.named.add(path)
            plan.left.add("the server's tests that read the documents")
        elif part == "framework" and not under(path, *FRAMEWORK_NOT_FOLLOWED):
            plan.framework = True
            plan.framework_tests |= framework_tests_of(path, exists)
            plan.named.add(path)
            plan.left.add("the framework's other tests")
        elif part == "packages" and path.split("/")[1] in (CORE, *BUILD_CORE_IN):
            package = path.split("/")[1]
            plan.packages |= {CORE, *BUILD_CORE_IN} if package == CORE else {package}
        elif part in PYTHON_PARTS and path.endswith(".py"):
            plan.python.setdefault(part, []).append(path)
            if part != RUNS_WITH_NO_SERVICE:
                plan.left.add(f"{part}'s tests")
        elif re.fullmatch(r"scripts/\w+\.py", path) and exists(
            test := f"scripts/test_{name.removeprefix('test_')}"
        ):
            plan.scripts.add(test)
        else:
            plan.unfollowed.append(path)
    return plan


def left_as_slow(tests: list[str], changed: list[str]) -> set[str]:
    """Which of these tests are slow, and not of what changed."""
    return {
        test
        for test in tests
        for name, paths in SLOW.items()
        if test.startswith(name)
        and not any(c.startswith(f"{CLIENT}/{p}") for c in changed for p in paths)
    }


def package_of(path: str, folders: set[str]) -> str | None:
    """The Go package that a file is in: the nearest folder upward that is one, so testdata and embedded files count."""
    return next(
        (str(p) for p in PurePosixPath(path).parents if str(p) in folders), None
    )


def go_packages_of(
    changed: list[str], reads_a_named_file: set[str], listed: list[dict]
) -> list[str]:
    """The Go packages whose tests bear on the change: each changed package, and each package that imports one.

    `listed` is `go list -json` of the client, with each `Dir` relative to the repository. Nothing imports a test, so a
    package of which only tests changed brings no other package with it.
    """
    by_folder = {p["Dir"]: p["ImportPath"] for p in listed}
    chosen = {
        by_folder[package]
        for f in reads_a_named_file
        if (package := package_of(f, set(by_folder)))
    }
    code = set()
    for path in changed:
        if package := package_of(path, set(by_folder)):
            chosen.add(by_folder[package])
            if not path.endswith("_test.go"):
                code.add(by_folder[package])
    deps = {p["ImportPath"]: {p["ImportPath"], *p.get("Deps", [])} for p in listed}
    for p in listed:
        used = set(deps[p["ImportPath"]])
        for imported in (*p.get("TestImports", []), *p.get("XTestImports", [])):
            used |= deps.get(imported, set())
        if used & code:
            chosen.add(p["ImportPath"])
    return sorted(chosen)


@dataclass
class GoResult:
    red: dict[str, str]  # a test, and what it printed
    left: int  # tests that need PostgreSQL
    passed: int


def read_go_events(asked: list[str], events: list[dict]) -> GoResult:
    """Reads one test process. A failed test is red, unless it says that it needs PostgreSQL.

    Only the innermost failed subtest speaks for its parents. A test that was asked for and never ended is red too: the
    process died before it.
    """
    output: dict[str, list[str]] = {}
    ended: dict[str, str] = {}
    for event in events:
        if test := event.get("Test"):
            if event["Action"] == "output":
                output.setdefault(test, []).append(event["Output"])
            elif event["Action"] in ("pass", "fail", "skip"):
                ended[test] = event["Action"]
    failed = [t for t, how in ended.items() if how == "fail"]
    innermost = [
        t for t in failed if not any(other.startswith(t + "/") for other in failed)
    ]
    text = {t: "".join(output.get(t, [])) for t in innermost}
    red = {t: said for t, said in text.items() if NEEDS_POSTGRESQL not in said}
    red |= {
        t: "it did not end\n" + "".join(output.get(t, []))
        for t in asked
        if t not in ended
    }
    left = {t.split("/")[0] for t in innermost if t not in red}
    return GoResult(
        red,
        len(left),
        sum(1 for t, how in ended.items() if how == "pass" and "/" not in t),
    )


# From here on: the running.


@dataclass
class Result:
    ok: bool
    said: str = ""  # shown when it is red
    left: int = 0
    tests: int = 0
    more: list = field(default_factory=list)  # jobs that this one made ready


def git(*args: str, cwd: Path = ROOT) -> str:
    return subprocess.run(
        ["git", *args], cwd=cwd, check=True, capture_output=True, text=True
    ).stdout


def changed_since(base: str, cwd: Path = ROOT) -> list[str] | None:
    """Every path that differs from the merge base with `base`: committed, not committed, new and deleted."""
    found = subprocess.run(
        ["git", "merge-base", "HEAD", base], cwd=cwd, capture_output=True, text=True
    )
    if found.returncode != 0:
        return None
    differs = git(
        "diff", "--name-only", "--no-renames", "-z", found.stdout.strip(), cwd=cwd
    )
    new = git("ls-files", "--others", "--exclude-standard", "-z", cwd=cwd)
    return sorted({p for p in (differs + new).split("\0") if p})


def environment() -> dict[str, str]:
    """This environment with no PostgreSQL in it, and with the Go that go.mod names."""
    env = {
        k: v
        for k, v in os.environ.items()
        if k not in ("PGHOST", "DATABASE_URL", "REDIS_URL")
    }
    module = ROOT / "cli/go"
    if (
        subprocess.run(
            ["go", "version"], cwd=module, env=env, capture_output=True
        ).returncode
        != 0
    ):
        # Where mise holds several versions and names none for this folder, its `go` only fails.
        version = re.search(r"^go (\S+)", (module / "go.mod").read_text(), re.M)[1]
        where = subprocess.run(
            ["mise", "where", f"go@{version}"], capture_output=True, text=True
        )
        if where.returncode == 0:
            env["PATH"] = f"{where.stdout.strip()}/bin:{env['PATH']}"
    return env


def run(commands: list[list[str]], cwd: str, env: dict[str, str]) -> Result:
    """Runs the commands one after the other, and stops at the first that fails."""
    for command in commands:
        done = subprocess.run(
            command,
            cwd=ROOT / cwd,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )
        if done.returncode != 0:
            return Result(False, f"$ {' '.join(command)}\n{done.stdout}")
    return Result(True)


def command(cwd: str, env: dict[str, str], *commands: list[str]):
    return lambda: run(list(commands), cwd, env)


def tests_that_name(paths: set[str]) -> set[str]:
    """The client's test files that name one of these files."""
    if not paths:
        return set()
    names = "|".join(re.escape(PurePosixPath(p).name) for p in paths)
    found = subprocess.run(
        ["git", "grep", "-lE", f'["`/]({names})["`]', "--", f"{CLIENT}/**_test.go"],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    return set(found.stdout.split())


def go_test(binary: Path, folder: str, tests: list[str], env: dict[str, str]):
    def job() -> Result:
        asked = [t for t in tests if not t.startswith(REAL_STACK)]
        if not asked:
            return Result(True, left=len(tests))
        guard = [sys.executable, str(ROOT / "scripts/test-egress/native.py"), "--"]
        flags = [
            "-test.v=test2json",
            "-test.timeout=5m",
            "-test.paniconexit0",
            "-test.run",
            f"^({'|'.join(asked)})$",
        ]
        ran = subprocess.run(
            [*guard, str(binary), *flags],
            cwd=ROOT / folder,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
        )
        # After the run, not around it: a test that test2json starts itself ignores an interrupt.
        read = subprocess.run(
            ["go", "tool", "test2json"],
            cwd=ROOT / "cli/go",
            env=env,
            input=ran.stdout,
            capture_output=True,
            check=True,
        )
        events, noise = [], []
        for event in map(json.loads, read.stdout.decode(errors="replace").splitlines()):
            events.append(event)
            if event["Action"] == "output" and not event.get("Test"):
                noise.append(event["Output"].rstrip())
        result = read_go_events(asked, events)
        said = "\n".join(
            [*(f"{test}\n{text}" for test, text in result.red.items()), *noise]
        )
        # The process fails for a test that needs PostgreSQL too. The guard's own words say that a test called a public host.
        failed = (
            ran.returncode != 0
            and not result.left
            or any(line.startswith(GUARD_REFUSED) for line in noise)
        )
        return Result(
            not result.red and not failed,
            said,
            result.left + len(tests) - len(asked),
            result.passed,
        )

    return job


def go_job(plan: Plan, workers: int, env: dict[str, str], scratch: Path):
    """Builds and vets the whole client, builds the chosen tests, and gives back their runs."""

    def job() -> Result:
        module = ROOT / "cli/go"
        fields = "-json=ImportPath,Dir,Deps,TestImports,XTestImports,TestGoFiles,XTestGoFiles"
        out = subprocess.run(
            ["go", "list", fields, "./aweb/..."],
            cwd=module,
            env=env,
            capture_output=True,
            text=True,
        )
        if out.returncode != 0:
            return Result(False, out.stderr)
        listed, at, text = [], 0, out.stdout
        while at < len(text.rstrip()):
            package, at = json.JSONDecoder().raw_decode(text, at)
            at += len(text[at:]) - len(text[at:].lstrip())
            listed.append(
                package | {"Dir": str(Path(package["Dir"]).relative_to(ROOT))}
            )
        chosen = set(go_packages_of(plan.go, tests_that_name(plan.named), listed))
        tested = [
            p
            for p in listed
            if p["ImportPath"] in chosen
            and (p.get("TestGoFiles") or p.get("XTestGoFiles"))
        ]
        changed = [
            str(ROOT / p) for p in plan.go if p.endswith(".go") and (ROOT / p).exists()
        ]
        if changed:
            unformatted = subprocess.run(
                ["gofmt", "-l", *changed],
                cwd=module,
                env=env,
                capture_output=True,
                text=True,
            )
            if unformatted.stdout or unformatted.returncode:
                return Result(
                    False, f"gofmt -w {unformatted.stdout}{unformatted.stderr}"
                )
        built = run([["go", "vet", "-p", str(workers), "./aweb/..."]], "cli/go", env)
        if built.ok and tested:
            names = [p["ImportPath"] for p in tested]
            built = run(
                [["go", "test", "-c", "-p", str(workers), "-o", f"{scratch}/", *names]],
                "cli/go",
                env,
            )
        if not built.ok:
            return built
        slow_left = 0
        for p in tested:
            name = p["ImportPath"].removeprefix("github.com/awebai/aw/")
            binary = scratch / f"{PurePosixPath(name).name}.test"
            lists = subprocess.run(
                [binary, "-test.list", "."],
                cwd=ROOT / p["Dir"],
                env=env,
                capture_output=True,
                text=True,
            )
            tests = [
                t
                for t in lists.stdout.split()
                if t.startswith(("Test", "Example", "Fuzz"))
            ]
            slow = set() if plan.with_slow else left_as_slow(tests, plan.go)
            slow_left += len(slow)
            tests = [t for t in tests if t not in slow]
            # More parts than workers, so that one long test does not hold a worker while the others stand idle.
            shards = 2 * workers if name in SPLIT else 1
            for i in range(shards):
                label = name + (f" ({i + 1} of {shards})" if shards > 1 else "")
                built.more.append(
                    (label, go_test(binary, p["Dir"], tests[i::shards], env))
                )
        if slow_left:
            plan.left.add(f"{slow_left} slow tests of the client (--slow runs them)")
        built.more.sort(key=lambda job: not job[0].startswith(SPLIT))
        return built

    return job


def packages_job(packages: set[str], workers: int, env: dict[str, str]):
    order = [p for p in (CORE, *BUILD_CORE_IN) if p in packages]
    commands = []
    for package in order:
        vitest = (
            ["--", f"--maxWorkers={workers}"] if not package.startswith("pi-") else []
        )
        commands.append(["npm", "--prefix", f"packages/{package}", "test", *vitest])
    if CORE in packages:
        check = "scripts/check-aweb-channel-stdio-bundle.sh"
        commands += [[check], [check, "--artifact", "wake-runner"]]
    return command(".", env, *commands)


# Reads each file as Python, and imports each one that is a module of the part's `src`.
IMPORTS = """
import importlib, pathlib, sys
for file in map(pathlib.Path, sys.argv[1:]):
    compile(file.read_bytes(), str(file), "exec")
    if file.parts[0] == "src":
        importlib.import_module(".".join(file.with_suffix("").parts[1:]).removesuffix(".__init__"))
"""


def installs_of(plan: Plan) -> list[list[str]]:
    """What a fresh work tree has to install first."""
    installs = []
    if plan.packages and not (ROOT / "packages/pi-standing/node_modules").is_dir():
        installs.append(["make", "test-node-deps"])
    # The client's tests run the framework from this tree.
    if (plan.framework or plan.go or plan.named) and not (
        ROOT / "framework/node_modules"
    ).is_dir():
        installs.append(
            [
                "npm",
                "--prefix",
                "framework",
                "ci",
                "--ignore-scripts",
                "--no-audit",
                "--no-fund",
            ]
        )
    return installs


def jobs_of(plan: Plan, workers: int, env: dict[str, str], scratch: Path) -> list:
    jobs = []
    if plan.go or tests_that_name(plan.named):
        jobs.append(("the client's build and vet", go_job(plan, workers, env, scratch)))
    if plan.framework:
        for test in sorted(plan.framework_tests):
            jobs.append(
                (
                    test,
                    command(
                        "framework",
                        env,
                        ["node", "--test", test.removeprefix("framework/")],
                    ),
                )
            )
        jobs.append(
            (
                "the framework's validate and check",
                command(
                    "framework",
                    env,
                    ["npm", "run", "validate"],
                    ["npm", "run", "check"],
                ),
            )
        )
    if plan.packages:
        jobs.append(
            (
                f"packages: {', '.join(sorted(plan.packages))}",
                packages_job(plan.packages, workers, env),
            )
        )
    for part, files in plan.python.items():
        inside = [f.removeprefix(part + "/") for f in files]
        tests = (
            [["uv", "run", "--frozen", "pytest", "-q"]]
            if part == RUNS_WITH_NO_SERVICE
            else []
        )
        imports = ["uv", "run", "--frozen", "python", "-c", IMPORTS, *inside]
        jobs.append(
            (
                f"{part}: syntax and import{', tests' if tests else ''}",
                command(part, env, imports, *tests),
            )
        )
    for test in sorted(plan.scripts):
        jobs.append(
            (
                test,
                command(
                    "scripts",
                    env,
                    [sys.executable, "-m", "unittest", PurePosixPath(test).stem],
                ),
            )
        )
    if plan.documents:
        checks = [
            ["bash", "scripts/check-doc-paths.sh"],
            [sys.executable, "scripts/check-doc-links.py"],
            ["make", "test-changelog-entries"],
        ]
        jobs.append(
            (
                "the documents' paths and links, the changelog",
                command(".", env, *checks),
            )
        )
    return jobs


def run_all(jobs: list, workers: int) -> tuple[int, int, list[str]]:
    """Runs every job, `workers` at a time. Gives the tests that passed, those left, and what was red."""
    tests, left, red = 0, 0, []
    with ThreadPoolExecutor(workers) as pool:
        running = {}

        def start(more):
            for label, job in more:
                running[
                    pool.submit(
                        lambda job=job: (time.monotonic(), job(), time.monotonic())
                    )
                ] = label

        start(jobs)
        while running:
            for done in wait(running, return_when=FIRST_COMPLETED).done:
                label = running.pop(done)
                began, result, ended = done.result()
                print(
                    f"  {'ok ' if result.ok else 'RED'} {ended - began:5.0f} s  {label}",
                    flush=True,
                )
                if not result.ok:
                    red.append(label)
                    print(result.said.rstrip()[-6000:], flush=True)
                tests, left = tests + result.tests, left + result.left
                start(result.more)
    return tests, left, red


def main(argv: list[str]) -> int:
    refs = [arg for arg in argv[1:] if arg != "--slow"]
    base = refs[0] if refs else os.environ.get("FAST_CHECK_BASE", LINE)
    began, load = time.monotonic(), os.getloadavg()[0]
    workers = workers_at(load) or (
        2 if os.environ.get("FAST_CHECK_ANY_LOAD") == "1" else 0
    )
    if not workers:
        print(
            f"check-fast: not started. The load is {load:.0f}, and above 24 its answer comes late and can be wrong. Wait, or set FAST_CHECK_ANY_LOAD=1."
        )
        return TOO_BUSY
    changed = changed_since(base)
    if changed is None:
        print(
            f"check-fast: this branch has no merge base with {base}. Run: git fetch origin"
        )
        return NO_BASE
    plan = plan_of(changed, lambda path: (ROOT / path).exists())
    plan.with_slow = "--slow" in argv
    print(
        f"check-fast: {len(changed)} changed files since the merge base with {base}, {workers} at once, load {load:.0f}",
        flush=True,
    )
    with tempfile.TemporaryDirectory(prefix="check-fast-") as scratch:
        env = environment()
        installs = installs_of(plan)
        tests, left, red = run_all(
            [("install what is missing", command(".", env, *installs))]
            if installs
            else [],
            workers,
        )
        if not red:
            tests, left, red = run_all(
                jobs_of(plan, workers, env, Path(scratch)), workers
            )
    if left:
        plan.left.add(f"{left} tests of the client that need PostgreSQL")
    for path in plan.unfollowed:
        print(f"  not followed: {path}")
    load_now = os.getloadavg()[0]
    said = [
        f"check-fast: {'RED' if red else 'green'} in {time.monotonic() - began:.0f} s"
    ]
    if red:
        said.append(f"red: {', '.join(red)}")
        if load_now > 16:
            said.append(
                f"the load is {load_now:.0f}, so run a red test alone before you read it as a fault"
            )
    if tests:
        said.append(f"{tests} tests of the client passed")
    if plan.left:
        said.append(f"left to the full run: {', '.join(sorted(plan.left))}")
    if plan.unfollowed:
        said.append("this change needs the full gate")
    print("; ".join(said) + ".")
    return exit_of(not red, plan.unfollowed)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
