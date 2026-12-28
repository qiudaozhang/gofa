"""Replay 2,000 edits against one fresh Gofa language server (macOS/Linux)."""
import json
from pathlib import Path
import platform
import resource
import statistics
import subprocess
import sys
import tempfile
import time


def send(stream, method, **params):
    body = json.dumps(dict(jsonrpc="2.0", method=method, params=params)).encode()
    stream.write(f"Content-Length: {len(body)}\r\n\r\n".encode() + body)
    stream.flush()


def receive(stream):
    header = stream.readline()
    if not header.startswith(b"Content-Length:") or stream.readline() != b"\r\n":
        raise ValueError(f"invalid LSP frame {header!r}")
    return json.loads(stream.read(int(header.split(b":")[1])))


def measure(binary):
    with tempfile.TemporaryDirectory() as root:
        source = Path(root).resolve() / "main.gofa"
        source.write_text("fn main() {}")
        uri = source.as_uri()
        samples = []
        with subprocess.Popen([binary, "lsp"], stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE) as proc:
            try:
                send(proc.stdin, "textDocument/didOpen",
                     textDocument=dict(uri=uri, version=1, text=source.read_text()))
                receive(proc.stdout)
                for i in range(2000):
                    expr = str(i) if i % 2 == 0 else f"missing{i}"
                    code = f"fn value() -> int => {expr}\nfn main() {{}}"
                    start = time.perf_counter_ns()
                    send(proc.stdin, "textDocument/didChange",
                         textDocument=dict(uri=uri, version=i+2),
                         contentChanges=[dict(text=code)])
                    reply = receive(proc.stdout)["params"]
                    samples.append((time.perf_counter_ns() - start) / 1e6)
                    if reply["version"] != i+2 or bool(reply["diagnostics"]) != bool(i % 2):
                        raise RuntimeError(f"unexpected diagnostic at edit {i}: {reply}")
                send(proc.stdin, "exit")
                if proc.wait(timeout=5):
                    raise RuntimeError("language server failed")
            finally:
                if proc.poll() is None:
                    proc.kill()
    # Run one executable per script invocation so other children cannot
    # contribute to the process-wide high water mark.
    rss = resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss
    mib = rss / (1048576 if sys.platform == "darwin" else 1024)
    print(f"{sys.platform} {platform.machine()} edits={len(samples)} "
          f"p50={statistics.median(samples):.3f}ms "
          f"p95={sorted(samples)[1899]:.3f}ms peak={mib:.2f}MiB")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: python3 benchmarks/editor.py GOFA_BINARY")
    measure(str(Path(sys.argv[1]).resolve()))
