"""Exercise an unpublished module ZIP from a fresh external consumer."""

import argparse
import hashlib
import json
import os
import re
import shlex
import shutil
import subprocess
import tempfile
from pathlib import Path
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]
FIXTURES = ROOT / "acceptance" / "testdata"
MODULE = "github.com/zanelyn/go-foundation"
DEFAULT_VERSION = "v0.0.0-ci"
VERSION_RE = re.compile(
    r"^v(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$"
)
PRODUCT = "consumer.example/product"
ASSETS = {
    ".editorconfig", ".gitattributes", ".golangci.yml",
    ".vscode/extensions.json", ".vscode/settings.json", "AGENTS.md",
    "docs/AGENTS.md", "docs/development/git.md", "docs/development/structure.md",
    "docs/development/verification.md", "engineering/tasks.yaml",
}
LOCK = "engineering/foundation.lock"
GOOD_GO = b"package product\n\nfunc Answer() int { return 42 }\n"
BAD_GO = b"package product\nfunc Answer()int{return 42}\n"


def report(message):
    print(message, flush=True)


def verify(condition, message):
    if not condition:
        raise ValueError(message)
    report(f"PASS {message}")


def run(cwd, env, *args, stdin=None, reject=None):
    args = [str(arg) for arg in args]
    index = env.get("GIT_INDEX_FILE")
    prefix = f"GIT_INDEX_FILE={shlex.quote(index)} " if index else ""
    report(f"[{cwd}] {prefix}{shlex.join(args)}")
    proc = subprocess.run(args, cwd=cwd, env=env, input=stdin, capture_output=True)
    stdout = proc.stdout.decode("utf-8", errors="replace")
    stderr = proc.stderr.decode("utf-8", errors="replace")
    if reject is not None:
        if proc.returncode == 0 or reject not in stdout + stderr:
            raise ValueError(f"expected failure containing {reject!r} (exit {proc.returncode})\n{stdout}{stderr}")
        report(f"PASS rejected (exit {proc.returncode}): {(stdout + stderr).strip()}")
    elif proc.returncode:
        raise ValueError(f"{args[0]} exited {proc.returncode}\n{stdout}{stderr}")
    return stdout


def sha(data):
    return hashlib.sha256(data).hexdigest()


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)


def escape_version(version):
    # Match golang.org/x/mod/module.EscapeVersion for case-insensitive proxies.
    return re.sub(r"[A-Z]", lambda m: "!" + m.group(0).lower(), version)


def candidate(work, env, version):
    # Import Git-visible worktree files into an isolated object store. A tree
    # works with git archive on an unborn branch without creating a commit.
    repo = work / "snapshot"
    run(work, env, "git", "init", "--quiet", "--template=", repo)
    names = run(ROOT, env, "git", "ls-files", "-z", "--cached", "--others",
                "--exclude-standard", "--deduplicate").split("\0")
    paths = [s for s in names if s and os.path.lexists(ROOT / s)]
    pathspec = work / "pathspec"
    pathspec.write_bytes(b"".join(s.encode("utf-8") + b"\0" for s in paths))
    run(ROOT, env, "git", "--literal-pathspecs", f"--git-dir={repo / '.git'}",
        f"--work-tree={ROOT}", "add", "--force", "--pathspec-file-nul",
        f"--pathspec-from-file={pathspec}")
    tree = run(repo, env, "git", "write-tree").strip()
    report(f"Candidate worktree snapshot {tree}")

    helper = work / "builder"
    helper.mkdir()
    shutil.copyfile(FIXTURES / "candidate/main.go", helper / "main.go")
    write(helper / "go.mod", b"module acceptance.example/zip\n\ngo 1.26.0\n\nrequire golang.org/x/mod v0.43.0\n")
    write(helper / "go.sum", (
        b"golang.org/x/mod v0.43.0 h1:MFuq5J6s35W9D3IjkwyWc9vHh0nENOrt5K8Iof4ofmg=\n"
        b"golang.org/x/mod v0.43.0/go.mod h1:4ec1JnuyBz5+FIVhg86UsA39YG8BpnrZdJYSNHmGzHY=\n"
    ))
    versions = work / "proxy" / MODULE / "@v"
    versions.mkdir(parents=True)
    escaped = escape_version(version)
    archive = versions / f"{escaped}.zip"
    run(helper, env, "go", "run", "-mod=readonly", ".", MODULE, version, repo, tree, archive)
    with ZipFile(archive) as module:
        prefix = f"{MODULE}@{version}/"
        manifest = module.read(prefix + "go.mod")
        write(versions / f"{escaped}.mod", manifest)
        assets = {name: module.read(prefix + name) for name in ASSETS}
        sums = module.read(prefix + "go.sum")
    # Populate a read-only fallback proxy for the consumer's public dependencies.
    # Queries for nonexistent nested module paths during go get stay local.
    deps = work / "dependencies"
    write(deps / "go.mod", manifest)
    write(deps / "go.sum", sums)
    run(deps, env, "go", "mod", "download")
    write(versions / "list", (version + "\n").encode())
    write(versions / f"{escaped}.info", json.dumps({
        "Version": version, "Time": "2000-01-01T00:00:00Z",
    }).encode())
    return archive, assets, sums


def manifest(files):
    return "".join(f"{name}  {sha(data)}\n" for name, data in sorted(files.items())).encode()


def foundation_checks(repo, env, assets):
    def foundation(action, **options):
        run(repo, env, "go", "-C", "engineering", "tool", "foundation",
            action, "-root", repo, **options)

    def check_snapshot():
        foundation("check")
        verify((repo / LOCK).read_bytes() == manifest(assets) and
               all((repo / k).read_bytes() == v for k, v in assets.items()),
               "all eleven consumer files and the lock match the candidate ZIP")

    file = repo / ".editorconfig"
    file.write_bytes(b"# existing product settings\n")
    foundation("init", reject=".editorconfig has local changes")
    verify(not (repo / LOCK).exists() and file.read_bytes() == b"# existing product settings\n",
           "init preserves a conflicting product file without publishing a lock")
    file.write_bytes(assets[".editorconfig"])
    foundation("init")
    check_snapshot()
    file.write_bytes(b"# private edit\n")
    foundation("check", reject=".editorconfig differs from embedded asset")
    foundation("sync", reject=".editorconfig has local changes")
    verify(file.read_bytes() == b"# private edit\n" and
           (repo / LOCK).read_bytes() == manifest(assets), "private edit and old lock preserved")
    file.write_bytes(assets[".editorconfig"])

    old = dict(assets)
    old[".editorconfig"] = b"# earlier editor settings\n"
    old["AGENTS.md"] = b"# earlier rules\n"
    sentinel = repo / "engineering/local.txt"
    write(sentinel, b"product-owned\n")
    lock = repo / LOCK
    lock.unlink()
    foundation("sync", reject=LOCK)
    verify(not lock.exists(), "sync refuses a missing lock")
    corrupt = dict(old)
    del corrupt["engineering/tasks.yaml"]
    corrupt["engineering/local.txt"] = sentinel.read_bytes()
    lock.write_bytes(manifest(corrupt))
    foundation("sync", reject='unknown or malformed foundation lock path "engineering/local.txt"')
    verify(lock.read_bytes() == manifest(corrupt) and sentinel.read_bytes() == b"product-owned\n",
           "a valid digest in a corrupt lock cannot overwrite or remove a project file")
    for interrupted in (False, True):
        report("Simulating partial publication with the previous lock" if interrupted
               else "Simulating an upgrade from an earlier release")
        write(repo / LOCK, manifest(old))
        write(file, old[".editorconfig"])
        write(repo / "AGENTS.md", old["AGENTS.md"])
        if interrupted:
            # The publisher writes updated files before updating the lock last.
            write(file, assets[".editorconfig"])
        foundation("sync")
        check_snapshot()
        verify(sentinel.read_bytes() == b"product-owned\n",
               "upgrade completed and adjacent product file preserved")
    foundation("sync")
    check_snapshot()


def format_and_hooks(repo, env):
    source = repo / "answer.go"
    nested = repo / "docs"
    source.write_bytes(BAD_GO)
    run(repo, env, "go", "-C", "engineering", "tool", "format", "check", source, reject="source needs Go formatting")
    source.write_bytes(GOOD_GO)
    run(nested, env, "task", "fmt:check")
    formatted = run(nested, env, "task", "fmt:stdin", stdin=BAD_GO)
    verify(formatted.encode() == GOOD_GO, "fmt:stdin from a subdirectory returns the expected Go bytes")
    run(repo, env, "git", "add", "--", ".golangci.yml", "go.mod", "answer.go")
    run(repo, env, "go", "-C", "engineering", "tool", "format", "staged")
    run(nested, env, "task", "hooks:install")
    run(repo, env, "go", "-C", "engineering", "tool", "hooks")
    run(repo, env, "git", "hook", "run", "pre-commit")
    index = repo / ".git/index"
    from_nested = {**env, "GIT_INDEX_FILE": ".acceptance-index"}
    # Ask Git how this installation resolves a relative index from a subdirectory.
    alternate = Path(run(nested, from_nested, "git", "rev-parse", "--path-format=absolute",
                         "--git-path", "index").strip())
    shutil.copyfile(index, alternate)
    default_index = index.read_bytes()
    from_root = {**env, "GIT_INDEX_FILE": alternate.relative_to(repo).as_posix()}
    source.write_bytes(BAD_GO)
    run(nested, from_nested, "git", "add", "--", "../answer.go")
    source.write_bytes(GOOD_GO)
    alternate_index = alternate.read_bytes()
    staged_error = 'staged "answer.go": needs Go formatting'
    run(nested, from_nested, "task", "check:staged", reject=staged_error)
    run(repo, from_root, "git", "hook", "run", "pre-commit", reject=staged_error)
    run(nested, env, "task", "check:staged")
    verify(default_index == index.read_bytes() and alternate_index == alternate.read_bytes()
           and source.read_bytes() == GOOD_GO, "staged checks and hook preserve both indexes and worktree")
    hook = repo / ".git/hooks/pre-commit"
    hook.write_bytes(b"#!/bin/sh\nexit 47\n")
    run(repo, env, "go", "-C", "engineering", "tool", "hooks", reject="already exists")
    verify(hook.read_bytes() == b"#!/bin/sh\nexit 47\n", "existing custom hook preserved")


def consumer(work, env, version, archive, assets, sums):
    repo = work / "external-consumer"
    run(work, env, "git", "init", "--quiet", "--template=", repo)
    engineering = repo / "engineering"
    engineering.mkdir()
    run(repo, env, "go", "mod", "init", PRODUCT)
    run(engineering, env, "go", "mod", "init", PRODUCT + "/engineering")
    # Supply known public dependency checksums from the candidate, including
    # when using an offline dependency proxy. Go computes the candidate's h1.
    write(engineering / "go.sum", sums)
    download = json.loads(run(engineering, env, "go", "mod", "download", "-json", f"{MODULE}@{version}"))
    h1 = download["Sum"]
    verify(download["Version"] == version and Path(download["Zip"]).is_relative_to(env["GOMODCACHE"])
           and Path(download["Zip"]).read_bytes() == archive.read_bytes() and h1.startswith("h1:"),
           "Go downloaded the exact candidate ZIP into the fresh module cache")
    run(engineering, env, "go", "get", "-tool", *(f"{MODULE}/cmd/{cmd}@{version}" for cmd in ("format", "foundation", "hooks")))
    shutil.copyfile(FIXTURES / "probe/main.go", engineering / "main.go")
    write(repo / "answer.go", GOOD_GO)
    write(repo / "Taskfile.yaml", (
        b'version: "3"\nincludes:\n  foundation:\n'
        b'    taskfile: ./engineering/tasks.yaml\n    flatten: true\n'
    ))
    resolved = json.loads(run(engineering, env, "go", "list", "-mod=readonly", "-m", "-json", MODULE))
    verify(resolved["Version"] == version and resolved["Dir"] == download["Dir"]
           and resolved["Sum"] == h1 and not resolved.get("Replace"), "resolved version, directory and h1 agree")
    for directory in (repo, engineering):
        declared = json.loads(run(directory, env, "go", "mod", "edit", "-json"))
        verify(not declared.get("Replace"), f"{declared['Module']['Path']} has no replacements")
    embedded = json.loads(run(engineering, env, "go", "list", "-json=EmbedFiles", MODULE))["EmbedFiles"]
    hashes = json.loads(run(engineering, env, "go", "run", ".", "assets"))
    verify(sorted(ASSETS) == sorted(embedded) and hashes == {k: sha(v) for k, v in assets.items()},
           "go:embed and Assets() expose exactly eleven matching ZIP files: " + ", ".join(sorted(ASSETS)))
    foundation_checks(repo, env, assets)
    run(repo / "docs", env, "task", "check:foundation")
    format_and_hooks(repo, env)
    coverage = run(engineering, env, "go", "run", ".", "architecture")
    target = "/".join(run(engineering, env, "go", "env", "GOOS", "GOARCH").splitlines())
    verify(set(coverage.splitlines()) == {
        f"{PRODUCT}: checked source in 1 package", f"{PRODUCT}: checked {target}",
        f"{PRODUCT}/engineering: checked source in 1 package",
    }, coverage.strip())
    write(repo / "unregistered/bad.go", b"package unregistered\n")
    run(engineering, env, "go", "run", ".", "architecture", reject="unregistered package")
    report(run(engineering, env, "go", "mod", "verify").strip())
    return h1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", default=DEFAULT_VERSION,
                        help=f"module version label for the packaged archive (default: {DEFAULT_VERSION})")
    parser.add_argument("--artifacts", type=Path, help="external output directory for the validated module ZIP")
    args = parser.parse_args()
    version = args.version
    if not VERSION_RE.fullmatch(version):
        parser.error(f"invalid canonical module version: {version!r}")
    out = None
    if args.artifacts:
        dest = args.artifacts.resolve()
        if dest.is_relative_to(ROOT):
            parser.error("--artifacts must be outside the candidate checkout")
        dest.mkdir(parents=True, exist_ok=True)
        out = dest / f"{escape_version(version)}.zip"
        if out.exists():
            parser.error(f"output already exists: {out}")
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith("GIT_")}
    env.update(GOFLAGS="-modcacherw", GOWORK="off", GOTOOLCHAIN="local",
               GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ATTR_NOSYSTEM="1")
    settings = json.loads(run(ROOT, env, "go", "env", "-json", "GOMODCACHE", "GOPROXY"))
    deps = Path(settings["GOMODCACHE"]) / "cache/download"
    fallback = settings["GOPROXY"]
    if deps.is_dir():
        fallback = deps.resolve().as_uri() + "," + fallback
    with tempfile.TemporaryDirectory(prefix="foundation-consumer-") as temporary:
        work = Path(temporary).resolve()
        verify(not work.is_relative_to(ROOT), "consumer work directory is outside the candidate checkout")
        env.update(GOMODCACHE=str(work / "builder-cache"), GONOPROXY="none", GOPROXY=fallback)
        archive, assets, sums = candidate(work, env, version)
        cache = work / "consumer-cache"
        cache.mkdir()
        dependencies = work / "builder-cache/cache/download"
        env.update(GOMODCACHE=str(cache), GOPROXY=(work / "proxy").as_uri() + "," + dependencies.as_uri(),
                   GONOSUMDB=MODULE)
        verify(not any(cache.iterdir()), f"starting consumer with empty GOMODCACHE={cache}, GOWORK=off")
        h1 = consumer(work, env, version, archive, assets, sums)
        archive_bytes = archive.read_bytes()
        if out is not None:
            with out.open("xb") as result:
                result.write(archive_bytes)
    lines = [f"PASS {MODULE}@{version}"]
    if out is not None:
        lines.append(f"ZIP {out}")
    lines.extend([f"SHA-256 {sha(archive_bytes)}", f"Go sum {h1}"])
    report("\n".join(lines))


if __name__ == "__main__":
    main()
