"""Test of the frozen formula (plan_formula.py) on random settings that were not used to build it.
Usage: go build -o sim . && python run_holdout.py OUT.csv"""
import json, os, random, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pandas as pd
from run_fixes import B, HERE
from sizing import fit
from plan_formula import limits
R = random.Random(20261224); J = []
while len(J) < 30:
    m = ("certified", "certified", "audited", "strict", "audited")[len(J) % 5]
    N = R.randrange(400, 3001, 50); b = R.choice((.08, .12, .17, .18, .22, .23, .27)); G, l, g = fit(N, b, m)
    if not G or (m == "strict" and l > 300): continue
    c = {**B, "N": N, "G": min(G, 6) if m == "audited" else G, "K": l, "KG": g, "Audit": m == "audited", "LQ": "third" if m == "strict" else "half",
         "Retry": 1.0 if m == "audited" else .2, "BW": R.choice((4e7, 7e7, 1.5e8, 2e8, 4e8)), "Txs": R.choice((800, 1500, 2500, 3000)), "Fan": R.choice((3, 4, 5, 6)),
         "Delay": R.choice((.02, .035, .08, .12)), "Pipe": R.choice((6, 8, 12)), "Seed": 5000 + len(J), "Blocks": 60}
    if m == "audited": c.update(ATree=True, Blocks=400)
    J.append((m, b, c))
def one(j):
    m, b, c = j; r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(c), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(tps=float("nan"), err=r.stderr[:200])
    L = limits(m, c["N"], c["G"], c["K"], c["KG"], M=c["Txs"], BW=c["BW"], Fan=c["Fan"], Delay=c["Delay"], Pipe=c["Pipe"]); q = min(L, key=L.get)
    return dict(mode=m, beta=b, **{k: c[k] for k in ("N", "G", "K", "KG", "BW", "Txs", "Fan", "Delay", "Pipe", "Seed")}, tps=o["tps"], lat=o.get("lat"), formula=L[q], limit=q, diff_pct=100 * (o["tps"] / L[q] - 1))
if __name__ == "__main__":
    t = time.time(); D = []
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for o in ex.map(one, J): D.append(o); pd.DataFrame(D).to_csv(sys.argv[1] + ".part", index=False); print(len(D), o["mode"], round(o["diff_pct"], 1), round(time.time() - t), "s", flush=True)
    os.replace(sys.argv[1] + ".part", sys.argv[1])
