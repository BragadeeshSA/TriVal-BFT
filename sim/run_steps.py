"""From a base design that follows MBFT to TriVal-BFT, one change at a time, at the same risk (1e-6 per draw) and a faulty share of 20%.
1 base:      groups below 1/3 faulty, leaders send mini-blocks directly to all members, one mini-block and one large block at a time,
             whole mini-blocks go to the global group and are checked there
2 tree:      as 1, mini-blocks travel along relay trees with fan-out 4 (locally and in the global group)
3 headers:   as 2, only headers and certificates go to the global group
4 strict:    as 3, eight mini-blocks and four large blocks in flight, acknowledgements collected for 50 ms (strict mode)
5 certified: as 4, local majority quorum and the larger number of groups that it allows (certified mode)
Availability certificates and the relay order are the same in all five steps. Full speed, no active faults.
Usage: go build -o sim . && python run_steps.py OUT.csv"""
import json, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pandas as pd
from run_fixes import B, HERE, cfg
def steps(N):
    s, c = {**B, **cfg("strict", N)}, {**B, **cfg("certified", N)}
    one = dict(Pipe=1, GPipe=1, AckT=0.0)
    return dict(
        base={**s, **one, "Audit": True, "ATree": False, "Fan": N, "Retry": 1e4, "Timeout": 1e5, "Blocks": 16},
        tree={**s, **one, "Audit": True, "ATree": True, "Retry": 1.0, "Blocks": 24},
        headers={**s, **one, "Blocks": 30},
        strict={**s, "Blocks": 60},
        certified={**c, "Blocks": 100 if N <= 2000 else 60})
def one(j):
    k, c = j; t = time.time()
    r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(c), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(err=r.stderr[:300])
    o.pop("series", None)
    return dict(step=k, **{x: c.get(x, 0) for x in ("N", "G", "K", "KG", "Fan", "Pipe", "GPipe", "AckT", "Audit", "LQ", "Blocks", "Seed")}, secs=round(time.time() - t), **o)
if __name__ == "__main__":
    J = [(k, {**c, "Seed": 1000 + s}) for N in (500, 1000, 2000, 5000) for k, c in steps(N).items() for s in range(3)]
    D = []
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for o in ex.map(one, J):
            D.append(o); pd.DataFrame(D).to_csv(sys.argv[1], index=False)
            print(o["N"], o["step"], o["Seed"], o.get("tps"), o.get("lat"), o["secs"], "s", o.get("err", ""), flush=True)
