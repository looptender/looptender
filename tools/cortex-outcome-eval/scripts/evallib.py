"""Shared helpers for the Stage 1 outcome evaluation: repos, test running, parsing."""
import json, os, subprocess, xml.etree.ElementTree as ET
from pathlib import Path

E = Path(os.environ["EVAL_ROOT"])
GOCACHE = os.environ["EVAL_GOCACHE"]
GOMODCACHE = str(E / "gomod")

REPOS = {
    # slug: (github, clone dir, language, python source root or None)
    "click": ("pallets/click", "pallets_click", "py", "src"),
    "werkzeug": ("pallets/werkzeug", "pallets_werkzeug", "py", "src"),
    "packaging": ("pypa/packaging", "pypa_packaging", "py", "src"),
    "more-itertools": ("more-itertools/more-itertools", "more-itertools_more-itertools", "py", "."),
    "urfave-cli": ("urfave/cli", "urfave_cli", "go", None),
    "chi": ("go-chi/chi", "go-chi_chi", "go", None),
    "validator": ("go-playground/validator", "go-playground_validator", "go", None),
}

def sh(cmd, cwd=None, env=None, timeout=900, check=True):
    r = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True, timeout=timeout)
    if check and r.returncode != 0:
        raise RuntimeError(f"{cmd!r} failed: {r.stderr[-2000:]}")
    return r

def is_test(path):
    p = path.lower()
    return (p.startswith("tests/") or "/tests/" in p or p.startswith("test_") or "/test_" in p
            or p.endswith("_test.go") or "conftest" in p or "/testdata/" in p or p.startswith("testdata/"))

def changed_files(repo_dir, a, b):
    out = sh(["git", "diff", "--name-status", "--no-renames", a, b], cwd=repo_dir).stdout
    res = []
    for line in out.splitlines():
        st, path = line.split("\t", 1)
        res.append((st, path))
    return res

def env_for(slug, work):
    gh, _, lang, root = REPOS[slug]
    env = dict(os.environ)
    if lang == "py":
        venv = E / "venv" / slug
        env["VIRTUAL_ENV"] = str(venv)
        env["PATH"] = f"{venv}/bin:" + env["PATH"]
        env["PYTHONPATH"] = str(Path(work) / root)
        env["PYTHONDONTWRITEBYTECODE"] = "1"
    else:
        env["GOCACHE"] = GOCACHE
        env["GOMODCACHE"] = GOMODCACHE
        env["GOFLAGS"] = "-mod=mod"
        env["GOTOOLCHAIN"] = "local"
    return env

def run_tests(slug, work, test_files, out_prefix, timeout=900):
    """Run the tests in test_files (Python files or Go package dirs). Return {test_id: 'pass'|'fail'|'skip'}."""
    lang = REPOS[slug][2]
    env = env_for(slug, work)
    results = {}
    if lang == "py":
        files = [f for f in test_files if f.endswith(".py") and "conftest" not in f and Path(work, f).exists()]
        if not files:
            return results
        xml = f"{out_prefix}.xml"
        r = sh(["python", "-m", "pytest", "-p", "no:cacheprovider", "-q", "-x" if False else "-q",
                "--junitxml", xml, "-o", "junit_family=xunit2", *files],
               cwd=work, env=env, timeout=timeout, check=False)
        Path(f"{out_prefix}.log").write_text(r.stdout[-20000:] + r.stderr[-5000:])
        if not Path(xml).exists():
            return results
        for tc in ET.parse(xml).getroot().iter("testcase"):
            tid = f"{tc.get('classname')}::{tc.get('name')}"
            st = "pass"
            for child in tc:
                if child.tag in ("failure", "error"):
                    st = "fail"
                elif child.tag == "skipped":
                    st = "skip"
            # a teardown error after a pass also counts as fail
            if results.get(tid) == "fail":
                st = "fail"
            results[tid] = st
    else:
        pkgs = sorted({"./" + str(Path(f).parent) if str(Path(f).parent) != "." else "." for f in test_files
                       if f.endswith("_test.go")})
        pkgs = [p for p in pkgs if Path(work, p).exists()]
        if not pkgs:
            return results
        r = sh(["go", "test", "-json", "-count=1", *pkgs], cwd=work, env=env, timeout=timeout, check=False)
        Path(f"{out_prefix}.log").write_text(r.stdout[-200000:] + r.stderr[-5000:])
        build_failed = set()
        for line in r.stdout.splitlines():
            try:
                ev = json.loads(line)
            except ValueError:
                continue
            if ev.get("Test") and ev.get("Action") in ("pass", "fail", "skip"):
                tid = f"{ev.get('Package')}::{ev['Test']}"
                results[tid] = ev["Action"]
            elif not ev.get("Test") and ev.get("Action") == "fail":
                build_failed.add(ev.get("Package"))
        for pkg in build_failed:
            results[f"{pkg}::<package>"] = "fail"
    return results
