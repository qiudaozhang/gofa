"""Check a local rental pilot without committing its source or credentials."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("project", type=Path)
    parser.add_argument("--compiler", default="gofa")
    parser.add_argument("--isolated-integration", action="store_true",
                        help="Run all tests, including writes and cleanup in dedicated MySQL/Redis fixtures")
    args = parser.parse_args()
    exe = str(Path(args.compiler).resolve()) if os.path.dirname(args.compiler) else args.compiler
    root = args.project.resolve(strict=True)
    if not (root / "domain/settlement_test.gofa").is_file():
        parser.error("expected a rental pilot with domain/settlement_test.gofa")

    with tempfile.TemporaryDirectory(prefix="gofa-regression-") as cache:
        env = dict(os.environ, GOFA_CACHE_DIR=cache)

        def run(*flags):
            start = time.monotonic()
            result = subprocess.run([exe, *flags], cwd=root, env=env, text=True,
                                    stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
            print(f"{' '.join(flags)} ({time.monotonic()-start:.2f}s)")
            if result.returncode:
                print(result.stdout)
                raise SystemExit(result.returncode)
            return result.stdout

        print(run("version").strip())
        selected = run("test", "-run", "^分账比例计算", "./domain")
        names = re.findall(r"^=== RUN\s+TestGofa/(.+)$", selected, re.M)
        if len(names) != 1 or not names[0].startswith("分账比例计算"):
            raise SystemExit(f"unexpected selected tests: {names}")

        def fingerprint():
            return {p: hashlib.sha256(p.read_bytes()).digest()
                    for p in (root / "domain").rglob("*") if p.is_file()}

        before = fingerprint()
        cold = run("test", "./domain")
        warm = run("test", "./domain")
        if before != fingerprint():
            raise SystemExit("domain inputs changed during the cache comparison")
        if not list(Path(cache).rglob("*.test")) or cold != warm:
            raise SystemExit("cached test output differs from the initial run")
        coverage = run("test", "--no-cache", "-cover", "./domain")
        for file in ("billing", "settlement"):
            if f"domain/{file}.gofa:" not in coverage:
                raise SystemExit(f"missing coverage for {file}")
        print(coverage)
        run("check", "--tests", "./...")
        if args.isolated_integration:
            print(run("test", "--no-cache", "-cover", "./..."))


if __name__ == "__main__":
    main()
