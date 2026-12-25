"""Transfers between groups, faulty relays and the top-layer limit. Eight blocks in flight.
Usage: go build -o sim . && python run_fixes.py OUT.csv     (about 40 minutes on two cores)"""
import json, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
import pandas as pd
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from sizing import fit
HERE = os.path.dirname(os.path.abspath(__file__))
B = dict(Txs=2000, TxB=500, BW=1e8, Delay=.05, Jit=.1, Fan=4, Cores=4, Ver=45e-6, Sign=23e-6, Pair=1.02e-3, BlsSign=.46e-3, Timeout=5.0,
         Trig=.75, LeafOnly=True, Proto="hier", Hash=7.6e-10, Avail=True, Pipe=8, GPipe=4, Win=24, Blocks=100, CredB=500, ProofB=424, AckT=.05, Reorder=True)
def cfg(m, N, b=.2):
    G, l, g = fit(N, b, m)
    return dict(N=N, G=G, K=l, KG=g, Audit=m == "audited", LQ="third" if m == "strict" else "half", Retry=1.0 if m == "audited" else .2)
J = []
def add(tag, mode, N, reps, **c): J.extend((tag, mode, {**B, **cfg(mode, N), **c, "Seed": 1000 + s}) for s in range(reps))
for x in (0, .1, .25, .5, .75, 1.0): add("cross", "certified", 2000, 3, Cross=x)
for x in (0, .5, 1.0): add("cross", "strict", 2000, 2, Cross=x, Blocks=60)
for N in (500, 1000): add("cross", "certified", N, 3, Cross=1.0)
for f in ("Silent", "NoRelay"):
    for v in (.1, .2):
        for o in (False, True): add("fault", "certified", 2000, 3, Reorder=o, **{f: v})
for o in (False, True): add("fault", "strict", 2000, 2, Reorder=o, Silent=.2, Blocks=60)
add("fault+cross", "certified", 2000, 3, Silent=.2, Cross=.5)
for a in (0, .05): add("top", "certified", 5000, 2, AckT=a, Blocks=60)
add("top", "certified", 10000, 1, AckT=0, Blocks=50); add("top", "certified", 10000, 1, Blocks=50)
def one(j):
    r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(j[2]), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(err=r.stderr[:300]); c = j[2]
    return dict(tag=j[0], mode=j[1], **{k: c.get(k, 0) for k in ("N", "G", "K", "KG", "Cross", "Silent", "NoRelay", "Reorder", "AckT", "Txs", "Blocks", "Seed")}, **o)
if __name__ == "__main__":
    t = time.time(); D = []
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for i, o in enumerate(ex.map(one, J)):
            D.append(o); pd.DataFrame(D).to_csv(sys.argv[1] + ".part", index=False)
            if i % 10 == 9: print(i + 1, "of", len(J), round(time.time() - t), "s", flush=True)
    os.replace(sys.argv[1] + ".part", sys.argv[1]); print("done", round(time.time() - t), "s")
