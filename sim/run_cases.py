"""Leader failure, refused transfers, false reports, uneven load, audited mode. Eight blocks in flight.
Usage: go build -o sim . && python run_cases.py OUT.csv [FIRST_JOB]"""
import json, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pandas as pd
from run_fixes import B, HERE, cfg
J = []
def add(tag, mode, N, reps, b=.2, **c): J.extend((tag, mode, b, {**B, **cfg(mode, N, b), **c, "Seed": 1000 + s}) for s in range(reps))
F = dict(Horizon=40, LFailAt=20, LTime=2.0)
add("leader", "certified", 2000, 3, LFail=3, **F); add("leader", "certified", 2000, 3, GLFail=True, **F)
for q in (.1, .2, .5): add("refuse", "certified", 2000, 3, Cross=.5, Refuse=q)
for v in (.1, .2): add("falserep", "certified", 2000, 3, NoRelay=v, FalseRep=True)
for z in (0, .25, .5, 1.0): add("skew", "certified", 2000, 2, Rate=84000, Zipf=z, Horizon=40)
A = dict(ATree=True, Blocks=250)
for N, b in ((500, .2), (500, .25), (1000, .2), (1000, .3), (2000, .2), (2000, .25), (2000, .3)):
    g = cfg("audited", N, b)["G"]
    big = (N, b) == (2000, .3)  # 1,348 global members: one setting, shorter runs, for time
    for G in ([6] if big else sorted({min(g, 3), min(g, 4), min(g, 6)})): add("audited", "audited", N, 2, b, G=G, **{**A, **(dict(Blocks=120) if big else {})})
    if N < 2000 or b > .2: add("compare", "certified", N, 2, b, Blocks=60)
add("audited", "audited", 2000, 2, G=6, Silent=.2, **A); add("audited", "audited", 2000, 2, G=6, Withhold=.2, **A); add("audited", "audited", 2000, 2, G=6, Cross=.5, **A)
def one(j):
    r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(j[3]), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(err=r.stderr[:300]); c = j[3]
    o["series"] = json.dumps(o.get("series", ""))
    return dict(tag=j[0], mode=j[1], beta=j[2], **{k: c.get(k, 0) for k in ("N", "G", "K", "KG", "Cross", "Refuse", "Silent", "Withhold", "NoRelay", "FalseRep", "LFail", "GLFail", "Zipf", "Rate", "Seed")}, **o)
if __name__ == "__main__":
    J = J[int(sys.argv[2]):] if len(sys.argv) > 2 else J
    t = time.time(); D = []
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for i, o in enumerate(ex.map(one, J)):
            D.append(o); pd.DataFrame(D).to_csv(sys.argv[1] + ".part", index=False)
            if i % 10 == 9: print(i + 1, "of", len(J), round(time.time() - t), "s", flush=True)
    os.replace(sys.argv[1] + ".part", sys.argv[1]); print("done", len(J), round(time.time() - t), "s")
