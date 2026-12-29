#!/usr/bin/env python3
"""Build cross-platform Gofa beta toolchain archives for GitHub Releases."""
from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import local_toolchain as lt

ROOT = Path(__file__).resolve().parent.parent
DEFAULT_TARGETS = (
    "linux/amd64",
    "linux/arm64",
    "darwin/amd64",
    "darwin/arm64",
    "windows/amd64",
)


def fail(message: str) -> None:
    raise SystemExit(f"error: {message}")


def parse_targets(raw: str) -> list[str]:
    targets: list[str] = []
    for item in raw.split(","):
        item = item.strip()
        if not item:
            continue
        parts = item.split("/")
        if len(parts) != 2 or not all(re.fullmatch(r"[a-z0-9]+", part) for part in parts):
            fail(f"invalid target {item!r}; expected GOOS/GOARCH")
        if item not in targets:
            targets.append(item)
    if not targets:
        fail("no release targets selected")
    return targets


def build_host_binary(work: Path) -> dict:
    host = work / ("gofa.exe" if os.name == "nt" else "gofa")
    proc = subprocess.run(
        ["go", "build", "-trimpath", "-o", str(host), "./cmd/gofa"],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        fail(f"build host compiler: {proc.stderr.strip() or proc.stdout.strip()}")
    return lt.read_version(host)


def build_target(work: Path, goos: str, goarch: str) -> Path:
    ext = ".exe" if goos == "windows" else ""
    binary = work / f"gofa-{goos}-{goarch}{ext}"
    env = os.environ.copy()
    env.update({"GOOS": goos, "GOARCH": goarch, "CGO_ENABLED": "0"})
    proc = subprocess.run(
        ["go", "build", "-trimpath", "-o", str(binary), "./cmd/gofa"],
        cwd=ROOT,
        env=env,
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        fail(f"build {goos}/{goarch}: {proc.stderr.strip() or proc.stdout.strip()}")
    return binary


def verify_archive(archive: Path, goos: str, goarch: str, version: str) -> None:
    with tempfile.TemporaryDirectory(prefix="gofa-release-verify-") as tmp_s:
        root = lt.safe_extract(archive, Path(tmp_s))
        info = lt.verify_package_tree(root)
        if info.get("compiler") != version:
            fail(f"{archive.name}: version mismatch")
        if info.get("platform") != goos or info.get("architecture") != goarch:
            fail(f"{archive.name}: target metadata mismatch")
        binary = "gofa.exe" if goos == "windows" else "gofa"
        if not (root / "bin" / binary).is_file():
            fail(f"{archive.name}: missing bin/{binary}")


def publish_files(out: Path, files: list[Path]) -> None:
    """Replace only this build's outputs, committing the checksum list last."""
    backup = Path(tempfile.mkdtemp(prefix=".gofa-backup-", dir=out))
    changed = []
    keep_backup = False
    try:
        for src in files:
            dst = out / src.name
            old = backup / src.name
            if dst.is_symlink() or (dst.exists() and not dst.is_file()):
                fail(f"refusing to replace non-regular output: {dst}")
            if dst.exists():
                shutil.copy2(dst, old)
            os.replace(src, dst)
            changed.append((dst, old))
    except BaseException:
        try:
            for dst, old in reversed(changed):
                if old.exists():
                    os.replace(old, dst)
                else:
                    dst.unlink()
        except OSError as exc:
            keep_backup = True
            fail(f"release rollback failed; retained backups in {backup}: {exc}")
        raise
    finally:
        # Never remove backups if rollback itself failed.
        if not keep_backup:
            shutil.rmtree(backup, ignore_errors=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output-dir", default="dist")
    parser.add_argument("--targets", default=",".join(DEFAULT_TARGETS))
    parser.add_argument("--expected-version")
    args = parser.parse_args()

    targets = parse_targets(args.targets)
    out = Path(args.output_dir).resolve()
    out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".gofa-release-", dir=out) as tmp_s:
        work = Path(tmp_s)
        base_info = build_host_binary(work)
        version = base_info.get("compiler")
        lt.check_version(version)
        if args.expected_version and version != args.expected_version:
            fail(f"binary version {version!r} does not match expected {args.expected_version!r}")

        archives: list[Path] = []
        for target in targets:
            goos, goarch = target.split("/", 1)
            binary = build_target(work, goos, goarch)
            info = dict(base_info)
            info["platform"] = goos
            info["architecture"] = goarch
            meta = work / f"version-{goos}-{goarch}.json"
            meta.write_text(json.dumps(info, indent=2) + "\n")
            archive = work / f"gofa-toolchain-{version}-{goos}-{goarch}.zip"
            proc = subprocess.run(
                [
                    sys.executable,
                    str(ROOT / "scripts" / "local_toolchain.py"),
                    "package",
                    "--compiler",
                    str(binary),
                    "--version-json",
                    str(meta),
                    "--output",
                    str(archive),
                ],
                cwd=ROOT,
                capture_output=True,
                text=True,
            )
            if proc.returncode != 0:
                fail(f"package {target}: {proc.stderr.strip() or proc.stdout.strip()}")
            sidecar = Path(str(archive) + ".sha256")
            if sidecar.exists():
                sidecar.unlink()
            verify_archive(archive, goos, goarch, version)
            archives.append(archive)
            print(f"packaged {archive.name}")

        sums = "".join(f"{lt.sha256_file(p)}  {p.name}\n" for p in sorted(archives))
        manifest = work / "SHA256SUMS"
        manifest.write_text(sums)
        publish_files(out, [*archives, manifest])
        print(f"version {version}")
        print(f"checksums {out / 'SHA256SUMS'}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, json.JSONDecodeError) as exc:
        fail(str(exc))
