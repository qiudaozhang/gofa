#!/usr/bin/env python3
"""Build and install local Gofa preview toolchain packages with checksums.

The package is intentionally local-only: it copies the compiler/LSP binary,
the embedded standard library (inside the binary), version metadata and the
VS Code extension. Installing, upgrading, rolling back and uninstalling only
touch the selected prefix and never download anything.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import platform
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FIXED_ZIP_TIME = (1980, 1, 1, 0, 0, 0)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def fail(message: str) -> None:
    raise SystemExit(f"error: {message}")


def check_version(version: str) -> None:
    if not isinstance(version, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+-]*", version) or version.endswith("."):
        fail(f"invalid toolchain version: {version!r}")


def read_version(compiler: Path) -> dict:
    proc = subprocess.run([str(compiler), "version", "--json"], capture_output=True, text=True)
    if proc.returncode != 0:
        fail(f"cannot query compiler version: {proc.stderr.strip() or proc.stdout.strip()}")
    info = json.loads(proc.stdout)
    if not info.get("compiler"):
        fail("compiler version metadata has no compiler version")
    return info


def command_package(args: argparse.Namespace) -> None:
    compiler = Path(args.compiler).resolve()
    if not compiler.is_file():
        fail(f"compiler not found: {compiler}")
    if args.version_json:
        try:
            info = json.loads(Path(args.version_json).read_text())
        except (OSError, json.JSONDecodeError) as exc:
            fail(f"read version metadata: {exc}")
        if not isinstance(info, dict) or not info.get("compiler"):
            fail("compiler version metadata has no compiler version")
    else:
        info = read_version(compiler)
    version = info["compiler"]
    extension_version = info.get("vscodeExtension", version)
    check_version(version)
    check_version(extension_version)
    output = Path(args.output).resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="gofa-package-") as tmp_s:
        tmp = Path(tmp_s)
        top = tmp / f"gofa-toolchain-{version}"
        bindir = top / "bin"
        sharedir = top / "share" / "gofa"
        extdir = top / "extension"
        for d in (bindir, sharedir, extdir):
            d.mkdir(parents=True, exist_ok=True)
        bin_name = "gofa.exe" if compiler.suffix.lower() == ".exe" else "gofa"
        shutil.copy2(compiler, bindir / bin_name)
        os.chmod(bindir / bin_name, 0o755)
        (sharedir / "version.json").write_text(json.dumps(info, indent=2) + "\n")
        if args.vsix:
            vsix = Path(args.vsix).resolve()
            if not vsix.is_file():
                fail(f"VSIX not found: {vsix}")
            ext_name = f"gofa-language-{extension_version}.vsix"
            shutil.copy2(vsix, extdir / ext_name)
        else:
            ext_name = f"gofa-language-{extension_version}.vsix"
            ext_path = extdir / ext_name
            proc = subprocess.run(
                [sys.executable, str(ROOT / "editors" / "vscode" / "package.py"), str(ext_path), extension_version],
                capture_output=True, text=True,
            )
            if proc.returncode != 0:
                fail(f"build VSIX: {proc.stderr.strip() or proc.stdout.strip()}")
        (top / "README.txt").write_text(
            "Local Gofa preview toolchain package.\n"
            f"Version: {version}\n"
            "Verify files with SHA256SUMS before installing.\n"
        )
        files = sorted(p for p in top.rglob("*") if p.is_file())
        sums = "".join(f"{sha256_file(p)}  {p.relative_to(top).as_posix()}\n" for p in files)
        (top / "SHA256SUMS").write_text(sums)
        entries = sorted([top / "SHA256SUMS", *files], key=lambda p: p.relative_to(top).as_posix())
        if output.exists():
            output.unlink()
        with zipfile.ZipFile(output, "w", zipfile.ZIP_DEFLATED) as zf:
            for p in entries:
                rel = p.relative_to(tmp).as_posix()
                data = p.read_bytes()
                zi = zipfile.ZipInfo(rel, date_time=FIXED_ZIP_TIME)
                zi.compress_type = zipfile.ZIP_DEFLATED
                mode = 0o755 if rel.endswith("/" + bin_name) else 0o644
                zi.external_attr = (stat.S_IFREG | mode) << 16
                zf.writestr(zi, data)
        digest = sha256_file(output)
        output.with_suffix(output.suffix + ".sha256").write_text(f"{digest}  {output.name}\n")
    print(f"packaged {output}")
    print(f"sha256 {digest}")


def safe_extract(archive: Path, dest: Path) -> Path:
    try:
        zf = zipfile.ZipFile(archive)
    except zipfile.BadZipFile:
        fail(f"not a valid package archive: {archive}")
    with zf:
        names = zf.namelist()
        if len(names) != len(set(names)):
            fail("duplicate package entry")
        tops = {name.split("/", 1)[0] for name in names}
        if len(tops) != 1:
            fail("package must contain one top-level directory")
        top = next(iter(tops))
        if not top.startswith("gofa-toolchain-"):
            fail("unexpected package top-level directory")
        for name in names:
            p = Path(name)
            if "\\" in name or ":" in name or ".." in p.parts or p.as_posix() != name.removesuffix("/") or not name.startswith(top + "/"):
                fail(f"unsafe package path: {name}")
            target = dest / p
            if name.endswith("/"):
                target.mkdir(parents=True, exist_ok=True)
                continue
            target.parent.mkdir(parents=True, exist_ok=True)
            with zf.open(name) as src, target.open("xb") as out:
                shutil.copyfileobj(src, out)
            if name.endswith("/bin/gofa") or name.endswith("/bin/gofa.exe"):
                target.chmod(0o755)
    root = dest / top
    if not root.is_dir():
        fail("package top-level directory missing")
    return root


def verify_package_tree(root: Path, *, installed_version: str | None = None) -> dict:
    if installed_version is not None:
        for entry in root.rglob("*"):
            if entry.is_symlink() or entry.resolve() != entry:
                fail(f"linked file in installed version: {entry}")
    sums_path = root / "SHA256SUMS"
    if not sums_path.is_file():
        fail("package is missing SHA256SUMS")
    listed = {}
    for line in sums_path.read_text().splitlines():
        if not line.strip():
            continue
        digest, sep, rel = line.partition("  ")
        if not sep or len(digest) != 64:
            fail(f"invalid SHA256SUMS line: {line}")
        p = Path(rel)
        if p.is_absolute() or ".." in p.parts or rel == "SHA256SUMS":
            fail(f"unsafe checksum path: {rel}")
        if rel in listed:
            fail(f"duplicate checksum path: {rel}")
        listed[rel] = digest
    actual = {
        p.relative_to(root).as_posix()
        for p in root.rglob("*")
        if p.is_file() and p != sums_path
    }
    if set(listed) != actual:
        missing = sorted(set(listed) - actual)
        extra = sorted(actual - set(listed))
        fail(f"package file set mismatch (missing={missing}, extra={extra})")
    for rel, digest in sorted(listed.items()):
        got = sha256_file(root / rel)
        if got != digest:
            fail(f"checksum mismatch for {rel}")
    version_file = root / "share" / "gofa" / "version.json"
    if not version_file.is_file():
        fail("package is missing share/gofa/version.json")
    info = json.loads(version_file.read_text())
    version = info.get("compiler")
    check_version(version)
    if installed_version is not None:
        if version != installed_version:
            fail("installed version metadata does not match requested version")
    elif root.name != f"gofa-toolchain-{version}":
        fail("package version metadata does not match package directory")
    bin_name = "gofa.exe" if (root / "bin" / "gofa.exe").is_file() else "gofa"
    if not (root / "bin" / bin_name).is_file():
        fail("package is missing bin/gofa")
    return info


def check_prefix(prefix: Path, fresh: bool = False) -> None:
    for name in ("bin", "versions", "state.json", "current.json", "version.json", "bin/gofa", "bin/gofa.exe"):
        path = prefix / name
        if path.is_symlink() or (path.exists() and path.resolve() != path):
            fail(f"linked installation path: {path}")
        if name in ("bin", "versions"):
            if path.exists() and not path.is_dir():
                fail(f"expected directory: {path}")
        elif path.exists() and (fresh or not path.is_file()):
            fail(f"refusing to overwrite {path}")


def load_state(prefix: Path) -> dict:
    check_prefix(prefix)
    state_file = prefix / "state.json"
    if not state_file.is_file():
        fail(f"no local installation found at {prefix}")
    state = json.loads(state_file.read_text())
    if not isinstance(state, dict) or not isinstance(state.get("history"), list):
        fail("invalid installation state")
    # Older installations tracked only the active version and rollback history.
    known = [state.get("current"), *state["history"]]
    installed = state.setdefault("installed", known)
    if not isinstance(installed, list):
        fail("invalid installed versions")
    for version in installed + known:
        check_version(version)
        path = prefix / "versions" / version
        if version not in installed or path.is_symlink() or path.resolve() != path:
            fail(f"invalid installed version: {version}")
    return state


def activate(prefix: Path, state: dict) -> None:
    version = state["current"]
    src_dir = prefix / "versions" / version
    bin_name = "gofa.exe" if (src_dir / "bin" / "gofa.exe").is_file() else "gofa"
    (prefix / "bin").mkdir(parents=True, exist_ok=True)
    current = {"version": version, "packageDir": f"versions/{version}"}
    # Stage every file before switching versions. Publish state last.
    with tempfile.TemporaryDirectory(prefix=".activate-", dir=prefix) as tmp:
        stage = Path(tmp)
        shutil.copy2(src_dir / "bin" / bin_name, stage / bin_name)
        os.chmod(stage / bin_name, 0o755)
        shutil.copy2(src_dir / "share" / "gofa" / "version.json", stage / "version.json")
        for name, data in (("current.json", current), ("state.json", state)):
            (stage / name).write_text(json.dumps(data, indent=2) + "\n")
        changed = []
        try:
            for name in ("bin/" + bin_name, "version.json", "current.json", "state.json"):
                dest = prefix / name
                backup = stage / ("old-" + dest.name)
                if dest.exists():
                    shutil.copy2(dest, backup)
                os.replace(stage / dest.name, dest)
                changed.append((dest, backup))
        except OSError:
            for dest, backup in reversed(changed):
                if backup.exists():
                    os.replace(backup, dest)
                else:
                    dest.unlink()
            raise


def install_archive(archive: Path, prefix: Path, upgrade: bool) -> dict:
    prefix = prefix.resolve()
    state_file = prefix / "state.json"
    if upgrade:
        state = load_state(prefix)
    else:
        if state_file.exists():
            fail(f"{prefix} already has an installation; use upgrade")
        check_prefix(prefix, fresh=True)
        state = {"current": "", "history": [], "installed": []}
    prefix.mkdir(parents=True, exist_ok=True)
    tmp = Path(tempfile.mkdtemp(prefix=".install-", dir=prefix))
    try:
        root = safe_extract(archive, tmp)
        info = verify_package_tree(root)
        version = info["compiler"]
        if upgrade and version == state.get("current"):
            fail(f"version {version} is already installed")
        version_dir = prefix / "versions" / version
        reuse = version in state["installed"]
        if reuse:
            if version in state["history"]:
                fail(f"version {version} is in rollback history; use rollback")
            verify_package_tree(version_dir, installed_version=version)
            if (root / "SHA256SUMS").read_bytes() != (version_dir / "SHA256SUMS").read_bytes():
                fail(f"installed version {version} differs from this archive")
        else:
            if version_dir.is_symlink() or version_dir.exists():
                fail(f"version directory already exists: {version}")
            (prefix / "versions").mkdir(parents=True, exist_ok=True)
            os.replace(root, version_dir)
            state["installed"].append(version)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    if upgrade and state.get("current"):
        history = state.setdefault("history", [])
        if state["current"] not in history:
            history.append(state["current"])
    state["current"] = version
    try:
        activate(prefix, state)
    except OSError:
        if not reuse:
            shutil.rmtree(version_dir)
        raise
    return state


def command_install(args: argparse.Namespace) -> None:
    archive = Path(args.archive).resolve()
    if not archive.is_file():
        fail(f"package not found: {archive}")
    state = install_archive(archive, Path(args.prefix), False)
    print(f"installed {state['current']} into {Path(args.prefix).resolve()}")


def command_upgrade(args: argparse.Namespace) -> None:
    archive = Path(args.archive).resolve()
    if not archive.is_file():
        fail(f"package not found: {archive}")
    state = install_archive(archive, Path(args.prefix), True)
    print(f"upgraded to {state['current']} in {Path(args.prefix).resolve()}")


def command_rollback(args: argparse.Namespace) -> None:
    prefix = Path(args.prefix).resolve()
    state = load_state(prefix)
    history = state.get("history", [])
    if not history:
        fail("no previous version is available to roll back to")
    target = history.pop()
    if not (prefix / "versions" / target).is_dir():
        fail(f"previous version {target} is missing")
    verify_package_tree(prefix / "versions" / target, installed_version=target)
    state["current"] = target
    activate(prefix, state)
    print(f"rolled back to {target} in {prefix}")


def command_uninstall(args: argparse.Namespace) -> None:
    prefix = Path(args.prefix).resolve()
    state = load_state(prefix)
    version = state.get("current", "")
    for installed in state["installed"]:
        path = prefix / "versions" / installed
        if path.exists():
            shutil.rmtree(path)
    for name in ("state.json", "current.json", "version.json", "bin/gofa", "bin/gofa.exe"):
        p = prefix / name
        if p.is_file() or p.is_symlink():
            p.unlink()
    for d in (prefix / "bin", prefix / "versions", prefix):
        try:
            d.rmdir()
        except OSError:
            pass
    print(f"uninstalled {version} from {prefix}")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    pkg = sub.add_parser("package", help="build a local toolchain archive")
    pkg.add_argument("--compiler", required=True)
    pkg.add_argument("--output", required=True)
    pkg.add_argument("--vsix")
    pkg.add_argument("--version-json", help="read version metadata JSON from a file instead of executing the compiler")
    pkg.set_defaults(func=command_package)

    for name, func, helptext in (
        ("install", command_install, "install a fresh prefix"),
        ("upgrade", command_upgrade, "upgrade an existing prefix"),
    ):
        p = sub.add_parser(name, help=helptext)
        p.add_argument("archive")
        p.add_argument("--prefix", required=True)
        p.set_defaults(func=func)

    rb = sub.add_parser("rollback", help="switch back to the previous installed version")
    rb.add_argument("--prefix", required=True)
    rb.set_defaults(func=command_rollback)

    un = sub.add_parser("uninstall", help="remove all files managed by this installer")
    un.add_argument("--prefix", required=True)
    un.set_defaults(func=command_uninstall)

    args = parser.parse_args()
    try:
        args.func(args)
    except (OSError, ValueError, zipfile.BadZipFile) as exc:
        fail(str(exc))


if __name__ == "__main__":
    main()
