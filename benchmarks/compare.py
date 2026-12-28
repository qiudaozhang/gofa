"""Compare two built compilers on the same tree with the same warm Go cache."""
from pathlib import Path
import subprocess, tempfile, time, sys, statistics

root=Path(__file__).resolve().parents[1]
tools=[Path(x).resolve() for x in sys.argv[1:]]
if len(tools)!=2:
    raise SystemExit("compare.py OLD_BINARY NEW_BINARY")
with tempfile.TemporaryDirectory() as tmp:
    for src in ["examples/hello.gofa","examples/api","examples/expressions"]:
        for action in ["check","build"]:
            results=[[],[]]
            for i in range(6):
                for j in (i%2,1-i%2):
                    args=[tools[j],action]
                    if action=="build":args.extend(["-o",Path(tmp)/f"{i}-{j}"])
                    start=time.perf_counter()
                    subprocess.run([*args,src],check=True,cwd=root)
                    duration=(time.perf_counter()-start)*1000
                    if i:results[j].append(duration)
                    if action=="build":args[-1].unlink()
            a,b=[statistics.median(x) for x in results]
            print(src,action,round(a),round(b),f"{(b/a-1)*100:+.1f}%",flush=True)
