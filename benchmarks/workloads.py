"""Measure the M21 fixed Gofa project against M11 and handwritten Go.

Usage:
    python3 benchmarks/workloads.py --m11 /tmp/gofa-m11-bin \
        --candidate bin/gofa [--samples 7]

Requires macOS or Linux (for /usr/bin/time peak RSS). All caches and output
benchmarks are isolated under a temporary directory; the repository fixtures
are copied before the single-file-change measurement.
"""
from __future__ import annotations

import argparse
import json
import math
import os
from pathlib import Path
import re
import shutil
import statistics
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
FIXTURE = ROOT / "benchmarks" / "fixture"
BENCH_TEST = """package main

import "testing"

var sink int

func BenchmarkWorkload(b *testing.B) {
\tfor i := 0; i < b.N; i++ {
\t\tsink = RunWorkload(1200)
\t}
}
"""


def run_measured(cmd, cwd, env):
    """Run cmd and return (elapsed_ms, peak_rss_bytes), including children."""
    start = time.perf_counter()
    if sys.platform.startswith("linux"):
        time_cmd = ["/usr/bin/time", "-v", *cmd]
    else:
        time_cmd = ["/usr/bin/time", "-l", *cmd]
    proc = subprocess.run(time_cmd, cwd=cwd, env=env, stdout=subprocess.DEVNULL,
                          stderr=subprocess.PIPE, text=True)
    elapsed = (time.perf_counter() - start) * 1000
    if proc.returncode != 0:
        raise RuntimeError(f"command failed ({proc.returncode}): {' '.join(cmd)}\n{proc.stderr}")
    if sys.platform.startswith("linux"):
        match = re.search(r"Maximum resident set size \(kbytes\):\s*(\d+)", proc.stderr)
        rss = int(match.group(1)) * 1024 if match else 0
    else:
        match = re.search(r"(\d+)\s+maximum resident set size", proc.stderr)
        rss = int(match.group(1)) if match else 0
    return elapsed, rss


def summarize(values):
    ordered = sorted(values)
    p95 = ordered[max(0, math.ceil(0.95 * len(ordered)) - 1)]
    return {
        "samples": len(values),
        "median": round(statistics.median(values), 2),
        "p95": round(p95, 2),
    }


def base_env(cache_dir, gofa_cache):
    env = os.environ.copy()
    env.update({
        "GOCACHE": str(cache_dir),
        "GOFA_CACHE_DIR": str(gofa_cache),
        "GOWORK": "off",
        "GOFLAGS": "",
        "GOTOOLCHAIN": "local",
        "GOPROXY": "off",
        "GOSUMDB": "off",
    })
    return env


class Target:
    def __init__(self, name, binary, kind, temp):
        self.name = name
        self.binary = str(Path(binary).resolve()) if binary else None
        self.kind = kind  # gofa or go
        self.temp = temp

    def copy_fixture(self, scenario):
        dest = self.temp / f"src-{self.name}-{scenario}"
        source = FIXTURE / ("go" if self.kind == "go" else "gofa")
        shutil.copytree(source, dest)
        return dest

    def command(self, workdir, output, no_cache=False):
        if self.kind == "go":
            return ["go", "build", "-o", str(output), "."]
        args = [self.binary, "build"]
        if no_cache:
            args.append("-no-cache")
        args.extend(["-o", str(output), str(workdir)])
        return args


def build_metrics(target, samples):
    results = {}
    out_root = target.temp / f"out-{target.name}"
    out_root.mkdir()

    # Full cold build: fresh Go and Gofa caches for every sample.
    cold_source = target.copy_fixture("cold")
    times, rss = [], []
    for sample in range(samples):
        cache = target.temp / f"gocache-cold-{target.name}-{sample}"
        gofa_cache = target.temp / f"gofacache-cold-{target.name}-{sample}"
        env = base_env(cache, gofa_cache)
        out = out_root / f"cold-{sample}"
        elapsed, peak = run_measured(target.command(cold_source, out), cold_source, env)
        times.append(elapsed)
        rss.append(peak)
    results["cold"] = {**summarize(times), "peak_mib": round(max(rss) / 1048576, 2)}

    # Warm rebuild: shared caches were populated by one setup build.
    warm_source = target.copy_fixture("warm")
    warm_cache = target.temp / f"gocache-warm-{target.name}"
    warm_gofa = target.temp / f"gofacache-warm-{target.name}"
    warm_env = base_env(warm_cache, warm_gofa)
    setup_out = out_root / "warm-setup"
    subprocess.run(target.command(warm_source, setup_out), cwd=warm_source,
                   env=warm_env, check=True, stdout=subprocess.DEVNULL)
    article_out = out_root / "warm-artifact"
    shutil.copy2(setup_out, article_out)
    times, rss = [], []
    for sample in range(samples):
        out = out_root / f"warm-{sample}"
        if out.exists():
            out.unlink()
        elapsed, peak = run_measured(target.command(warm_source, out), warm_source, warm_env)
        times.append(elapsed)
        rss.append(peak)
    results["warm"] = {**summarize(times), "peak_mib": round(max(rss) / 1048576, 2)}

    # Single-file change: edit only the main source file with a warm cache.
    change_source = target.copy_fixture("change")
    change_cache = target.temp / f"gocache-change-{target.name}"
    change_gofa = target.temp / f"gofacache-change-{target.name}"
    change_env = base_env(change_cache, change_gofa)
    subprocess.run(target.command(change_source, out_root / "change-setup"),
                   cwd=change_source, env=change_env, check=True,
                   stdout=subprocess.DEVNULL)
    main_file = change_source / ("main.go" if target.kind == "go" else "main.gofa")
    times, rss = [], []
    for sample in range(samples):
        with main_file.open("a", encoding="utf-8") as stream:
            if target.kind == "go":
                stream.write(f"\nfunc workloadSample{sample}() int {{ return {sample} }}\n")
            else:
                stream.write(f"\nfn workloadSample{sample}() -> int {{ return {sample} }}\n")
        out = out_root / f"change-{sample}"
        if out.exists():
            out.unlink()
        elapsed, peak = run_measured(target.command(change_source, out), change_source, change_env)
        times.append(elapsed)
        rss.append(peak)
    results["single_file"] = {**summarize(times), "peak_mib": round(max(rss) / 1048576, 2)}

    # No outer build cache: Gofa -no-cache; warm Go cache for both targets.
    nocache_source = target.copy_fixture("nocache")
    nocache_cache = target.temp / f"gocache-nocache-{target.name}"
    nocache_gofa = target.temp / f"gofacache-nocache-{target.name}"
    nocache_env = base_env(nocache_cache, nocache_gofa)
    subprocess.run(target.command(nocache_source, out_root / "nocache-setup", no_cache=True),
                   cwd=nocache_source, env=nocache_env, check=True,
                   stdout=subprocess.DEVNULL)
    times, rss = [], []
    for sample in range(samples):
        out = out_root / f"nocache-{sample}"
        if out.exists():
            out.unlink()
        elapsed, peak = run_measured(target.command(nocache_source, out, no_cache=True),
                                     nocache_source, nocache_env)
        times.append(elapsed)
        rss.append(peak)
    results["no_cache"] = {**summarize(times), "peak_mib": round(max(rss) / 1048576, 2)}
    results["artifact_bytes"] = article_out.stat().st_size
    return results


def runtime_metrics(target):
    work = target.temp / f"runtime-{target.name}"
    work.mkdir()
    if target.kind == "go":
        shutil.copy2(FIXTURE / "runtime.go", work / "main.go")
    else:
        emitted = subprocess.run([target.binary, "emit", str(FIXTURE / "runtime.gofa")],
                                 stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True)
        (work / "main.go").write_bytes(emitted.stdout)
    (work / "go.mod").write_text("module benchmark.local/runtime\n\ngo 1.23\n")
    (work / "bench_test.go").write_text(BENCH_TEST)
    env = os.environ.copy()
    env.update({"GOWORK": "off", "GOFLAGS": "", "GOTOOLCHAIN": "local", "GOPROXY": "off"})
    proc = subprocess.run(["go", "test", "-run=^$", "-bench=^BenchmarkWorkload$", "-benchmem",
                           "-benchtime=500ms", "-count=5", "."],
                          cwd=work, env=env, capture_output=True, text=True, check=True)
    samples = []
    for line in proc.stdout.splitlines():
        match = re.search(r"BenchmarkWorkload-\d+\s+\d+\s+([0-9.]+) ns/op\s+([0-9.]+) B/op\s+([0-9.]+) allocs/op", line)
        if match:
            samples.append(tuple(float(x) for x in match.groups()))
    if not samples:
        raise RuntimeError(f"no benchmark rows for {target.name}:\n{proc.stdout}\n{proc.stderr}")
    return {
        "samples": len(samples),
        "ns_op_median": round(statistics.median(row[0] for row in samples), 1),
        "bytes_op_median": round(statistics.median(row[1] for row in samples), 1),
        "allocs_op_median": round(statistics.median(row[2] for row in samples), 1),
    }


def diagnostics(binary):
    proc = subprocess.run([sys.executable, str(ROOT / "benchmarks" / "editor.py"), str(Path(binary).resolve())],
                          capture_output=True, text=True, check=True)
    match = re.search(r"edits=(\d+) p50=([0-9.]+)ms p95=([0-9.]+)ms peak=([0-9.]+)MiB", proc.stdout)
    if not match:
        raise RuntimeError(f"unexpected editor output: {proc.stdout}\n{proc.stderr}")
    edits, p50, p95, peak = match.groups()
    return {"edits": int(edits), "p50_ms": float(p50), "p95_ms": float(p95), "peak_mib": float(peak)}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--m11", required=True, help="compiler binary built from commit 6aafe33")
    parser.add_argument("--candidate", required=True, help="current compiler binary")
    parser.add_argument("--samples", type=int, default=7)
    args = parser.parse_args()
    go_version = subprocess.run(["go", "version"], capture_output=True, text=True, check=True).stdout.strip()
    with tempfile.TemporaryDirectory(prefix="gofa-m21-bench-") as tmp:
        temp = Path(tmp)
        targets = [
            Target("m11", args.m11, "gofa", temp),
            Target("candidate", args.candidate, "gofa", temp),
            Target("go", None, "go", temp),
        ]
        report = {"go_version": go_version, "platform": sys.platform, "build": {}, "runtime": {}}
        for target in targets:
            report["build"][target.name] = build_metrics(target, args.samples)
            report["runtime"][target.name] = runtime_metrics(target)
        report["diagnostics"] = {
            "m11": diagnostics(args.m11),
            "candidate": diagnostics(args.candidate),
        }
    print(json.dumps(report, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
