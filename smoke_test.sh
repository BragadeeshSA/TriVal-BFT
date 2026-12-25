#!/bin/bash
# Quick test: builds both programs, prints the plans, repeats one saved simulation and runs a small prototype network.
set -e
cd "$(dirname "$0")"
(cd sim && go build -o sim .)
(cd prototype && go build -o node .)
(cd sim && python3 sizing.py)
(cd sim && python3 - <<'P'
import pandas as pd
from run_scale import conf, one
S = pd.read_csv("results/scale_runs.csv"); S = S[(S.stage == "full") & (S["mode"] == "certified") & (S.N == 1000) & (S.Seed == 1000)].iloc[0]
o = one(("full", "certified", {**conf("certified", 1000), "Seed": 1000}))
print("simulation repeated: tx/s %.3f, saved value %.3f" % (o["tps"], S.tps)); assert abs(o["tps"] / S.tps - 1) < 1e-9
P
)
(cd prototype && python3 - <<'P'
import proto
from cases import *
c, L = proto.run(base(A, "certified", 1, Dur=30)); o = proto.analyse(c, L)
print("prototype: final blocks", o["checked"], "conflicts", o["conflicts"], "tx/s %.0f" % o["tps"])
assert o["conflicts"] == 0
P
)
echo "Test passed"
