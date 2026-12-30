"""Time fresh CLI processes and same-package editor changes on a fixed workload."""
import argparse
import json
import os
from pathlib import Path
import statistics
import subprocess
import tempfile
import time

from editor import receive, send


def measure(binary, count, files, functions, cache_mode='auto'):
    def report(name, samples):
        print(f"{name:20} median={statistics.median(samples):.2f} ms "
              f"p95={sorted(samples)[(len(samples)*95-1)//100]:.2f} ms", flush=True)

    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp).resolve()
        project = root / "suite"
        project.mkdir()
        (project / "go.mod").write_text("module example.org/perf\n\ngo 1.23\n")
        docs = []
        for i in range(files):
            path = project / f"part{i}.gofa"
            src = "package suite\n" + "".join(
                f"fn calc{i}_{j}(x: int) -> int {{ let y = x + 1000 return y * y + x }}\n"
                for j in range(functions))
            path.write_text(src)
            docs.append(dict(uri=path.as_uri(), version=1, text=src))

        def edited(i):
            return docs[0]["text"].replace("1000", str(1001+i), 1)

        env = dict(os.environ, GOFA_CACHE_DIR=str(root / "cache"),
                   GOFA_FUNCTION_CACHE=cache_mode, GOWORK="off")
        for case in ("cold", "warm", "one edit"):
            samples = []
            for i in range(count+1):
                if case == "one edit":
                    (project / "part0.gofa").write_text(edited(i))
                cache = root / f"cold{i}" if case == "cold" else root / "cache"
                start = time.perf_counter_ns()
                subprocess.run([binary, "check", "."], cwd=project, check=True,
                               env=dict(env, GOFA_CACHE_DIR=str(cache)))
                samples.append((time.perf_counter_ns()-start)/1e6)
            report("CLI "+case, samples[1:])

        with subprocess.Popen([binary, "lsp"], cwd=project, env=env,
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            def diagnostics(n):
                for _ in range(n):
                    msg = receive(proc.stdout)
                    if msg["method"] != "textDocument/publishDiagnostics" or msg["params"]["diagnostics"]:
                        raise RuntimeError(msg)
            try:
                for i, doc in enumerate(docs):
                    send(proc.stdin, "textDocument/didOpen", textDocument=doc)
                    diagnostics(i+1)
                samples = []
                for i in range(count+1):
                    start = time.perf_counter_ns()
                    send(proc.stdin, "textDocument/didChange",
                         textDocument=dict(uri=docs[0]["uri"], version=i+2),
                         contentChanges=[dict(text=edited(i))])
                    diagnostics(len(docs))
                    samples.append((time.perf_counter_ns()-start)/1e6)
                report("LSP one edit", samples[1:])
                send(proc.stdin, "exit")
                if proc.wait(timeout=10):
                    raise RuntimeError("LSP exited abnormally")
            finally:
                if proc.poll() is None:
                    proc.kill()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--count", type=int, default=15)
    parser.add_argument("--files", type=int, default=8)
    parser.add_argument("--functions", type=int, default=16)
    parser.add_argument("--cache", choices=("auto", "on", "off"), default="auto")
    args = parser.parse_args()
    if min(args.count, args.files, args.functions) < 1:
        parser.error("counts must be positive")
    measure(str(args.binary.resolve()), args.count, args.files, args.functions, args.cache)
