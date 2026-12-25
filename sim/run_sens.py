"""Piece 3: link speed, block size, relay fan-out, network delay and blocks in flight. 2,000 validators, 20% faulty bound, full speed.
Usage: go build -o sim . && python run_sens.py OUT.csv"""
import json, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pandas as pd
from run_fixes import HERE
from run_scale import conf
F = [("base", {})] + [("BW", dict(BW=x)) for x in (2.5e7, 5e7, 2.5e8, 1e9)] + [("BW32", dict(BW=x, Pipe=32, Win=96, GPipe=16)) for x in (2.5e8, 1e9)] \
  + [("Txs", dict(Txs=x)) for x in (500, 1000, 4000)] + [("Fan", dict(Fan=x)) for x in (2, 8)] + [("Delay", dict(Delay=x)) for x in (.01, .1, .2)]
J = []
for f, c in F:
    for m in ("hotstuff", "single", "certified", "audited", "strict"):
        b = {**conf(m, 2000), **c}
        if "Pipe" in c: b["Blocks"] = max(b["Blocks"], 200) if m != "strict" else 120
        for s in range(2 if m == "strict" else 3): J.append((f, m, {**b, "Seed": 1000 + s}))
def one(j):
    t = time.time(); c = j[2]
    r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(c), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(err=r.stderr[:300]); o["series"] = ""
    return dict(factor=j[0], mode=j[1], **{k: c.get(k, 0) for k in ("N", "G", "K", "KG", "BW", "Txs", "Fan", "Delay", "Pipe", "Win", "Blocks", "Seed")}, secs=round(time.time() - t), **o)
if __name__ == "__main__":
    t = time.time(); D = []; print(len(J), "runs", flush=True)
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for o in ex.map(one, J):
            D.append(o); pd.DataFrame(D).to_csv(sys.argv[1] + ".part", index=False)
            print(o["factor"], o["mode"], o["BW"], o["Txs"], o["Fan"], o["Delay"], o["Seed"], o["secs"], "s; total", round(time.time() - t), flush=True)
    os.replace(sys.argv[1] + ".part", sys.argv[1]); print("done", len(D), round(time.time() - t), "s")
