"""Faulty share 0.30 at the run length and number of seeds of the other columns.  Usage: python run_beta30.py OUT.csv"""
import sys, time, pandas as pd
from concurrent.futures import ThreadPoolExecutor
from run_load_beta import bc, one
J = [("beta", m, .3, 0, {**c, "Blocks": {"audited": 250, "single": 100}.get(m, 60), "Seed": 1000 + s})
     for N in (500, 1000, 2000) for m in ("certified", "audited") for c in [bc(m, N, .3)] if c for s in range(3)]
if __name__ == "__main__":
    t = time.time(); D = []
    with ThreadPoolExecutor(2) as ex:
        for o in ex.map(one, J):
            D.append(o); pd.DataFrame(D).to_csv(sys.argv[1], index=False)
            print(o["mode"], o["N"], o["Seed"], round(o["tps"], 1), o["secs"], "s; total", round(time.time() - t), flush=True)
    print("done")
