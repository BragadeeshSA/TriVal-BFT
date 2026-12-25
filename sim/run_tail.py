"""Median, 99th percentile and longest time to finality at half load, 2,000 validators, normal operation and faults, five seeds.
Usage: go build -o sim . && python run_tail.py OUT.csv      (needs results/network_size_summary.csv)"""
import json, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pandas as pd
from run_fixes import HERE
from run_scale import conf
S = pd.read_csv(os.path.join(HERE, "results", "network_size_summary.csv")).set_index(["mode", "N"])
F = dict(LFailAt=20, LTime=2.0)
CASES = [("single", "none", .5, {}), ("hotstuff", "none", .5, {}), ("strict", "none", .5, {}), ("certified", "none", .5, {}), ("audited", "none", .5, {}), ("certified", "none", .9, {}),
         ("strict", "20% silent", .5, dict(Silent=.2)), ("certified", "20% silent", .5, dict(Silent=.2)), ("audited", "20% silent", .5, dict(Silent=.2)),
         ("certified", "20% do not relay", .5, dict(NoRelay=.2)), ("audited", "20% withhold data", .5, dict(Withhold=.2)),
         ("certified", "three group leaders fail", .5, dict(LFail=3, **F)), ("certified", "global leader fails", .5, dict(GLFail=True, **F))]
LONG = ("strict", "20% silent")   # queue of the first seconds: also run with twice the length
J = [(m, f, q, {**conf(m, 2000), "Rate": float(S.tps[m, 2000]) * q, "MinB": 1000, "Horizon": 60, "Blocks": 100000, **k, "Seed": 1000 + s}) for m, f, q, k in CASES for s in range(5)]
J += [(m, f, q, {**c, "Horizon": 120}) for m, f, q, c in J if (m, f) == LONG]
def one(j):
    t = time.time(); r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(j[3]), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(err=r.stderr[:300]); o.pop("series", 0)
    return dict(mode=j[0], fault=j[1], load=j[2], **{k: j[3].get(k, 0) for k in ("N", "G", "K", "KG", "Rate", "Horizon", "Seed")}, secs=round(time.time() - t), **o)
if __name__ == "__main__":
    t = time.time(); D = []
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for i, o in enumerate(ex.map(one, J)):
            D.append(o); pd.DataFrame(D).to_csv(sys.argv[1] + ".part", index=False)
            print(i + 1, "of", len(J), o["mode"], o["fault"], o["load"], o["secs"], "s", {k: round(o.get(k, -1), 2) for k in ("otps", "olat", "p50", "p99", "pmax")}, o.get("err", ""), round(time.time() - t), flush=True)
    os.replace(sys.argv[1] + ".part", sys.argv[1]); print("done")
