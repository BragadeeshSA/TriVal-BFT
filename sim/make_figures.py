"""Draws the four figures of the generic paper from the saved results. Usage: python make_new_figures.py [OUT_FOLDER]   (default: figures/)"""
import os, sys
import pandas as pd, matplotlib; matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib.lines import Line2D
from matplotlib.ticker import FixedLocator, FuncFormatter, NullLocator
HERE = os.path.dirname(os.path.abspath(__file__)); OUT = sys.argv[1] if len(sys.argv) > 1 else os.path.join(HERE, "figures")
rd = lambda f: pd.read_csv(os.path.join(HERE, "results", f))
plt.rcParams.update({"font.family": "sans-serif", "font.sans-serif": ["Arial", "Liberation Sans", "DejaVu Sans"], "font.size": 9, "axes.labelsize": 9, "axes.titlesize": 9,
    "legend.fontsize": 8, "xtick.labelsize": 8, "ytick.labelsize": 8, "axes.spines.top": False, "axes.spines.right": False, "legend.frameon": False, "savefig.dpi": 400, "savefig.bbox": "tight"})
ST = {"certified": ("Certified", "#0072B2", "o", "-", 2.2), "strict": ("Strict", "#009E73", "s", "-", 1.4), "audited": ("Audited", "#D55E00", "^", "-", 1.4),
      "single": ("Single committee", "#555555", "D", "--", 1.2), "hotstuff": ("HotStuff, all validators", "#8A8A8A", "v", ":", 1.4)}
big = FuncFormatter(lambda v, _: f"{v/1e6:g}M" if v >= 1e6 else f"{v/1000:g}k" if v >= 1000 else f"{v:g}"); plain = FuncFormatter(lambda v, _: f"{v:g}")
def line(a, m, x, y, lab=True):
    n, c, k, l, w = ST[m]; a.plot(x, y, marker=k, ls=l, c=c, lw=w, ms=4.5, label=n if lab else None)
def ticks(ax, t, f): ax.set_major_locator(FixedLocator(t)); ax.set_minor_locator(NullLocator()); ax.set_major_formatter(f)
def finish(fig, axes, name, low=.09, **k):
    for a, x in zip(axes, "abcd"): a.text(k.get("px", -.16), 1.03, x, transform=a.transAxes, fontweight="bold", fontsize=10); a.set_axisbelow(True)
    fig.tight_layout(rect=(0, low, 1, 1), w_pad=1.6, h_pad=1.5)
    fig.legend(*(k.get("h") or axes[0].get_legend_handles_labels()), loc="lower center", ncol=5, columnspacing=1.2, handlelength=k.get("hl", 2.4)); fig.savefig(os.path.join(OUT, name)); plt.close(fig)
# 1 network size
S = rd("network_size_summary.csv"); fig, ax = plt.subplots(1, 2, figsize=(7, 3.1))
for m in ST: s = S[S["mode"] == m]; line(ax[0], m, s.N, s.tps); line(ax[1], m, s.N, s.hlat)
for a in ax: a.set_xscale("log"); ticks(a.xaxis, [500, 1000, 2000, 5000, 10000], big); a.set_xlabel("Validators"); a.grid(axis="y", c="#E6E6E6", lw=.5)
ax[0].set_yscale("log"); ticks(ax[0].yaxis, [2e3, 5e3, 1e4, 2e4, 5e4, 1e5, 2e5, 5e5], big); ax[0].set_ylabel("Transactions per second, full speed")
ax[1].set_ylim(0, 3); ax[1].set_ylabel("Time to finality at half load (s)"); finish(fig, ax, "network_size.png")
# 2 load and faulty share
L = rd("load_summary.csv"); Q = rd("faulty_share_summary.csv"); fig, ax = plt.subplots(1, 3, figsize=(7.05, 2.9))
for m in ST:
    s = L[L["mode"] == m]; line(ax[0], m, s.load * 100, s.delay)
    if m != "hotstuff":
        for a, N in ((ax[1], 500), (ax[2], 2000)): s = Q[(Q.tag == "beta") & (Q["mode"] == m) & (Q.N == N)]; line(a, m, s.beta * 100, s.tps)
ax[0].set_ylim(0, 4); ax[0].set_xticks([25, 50, 75, 95]); ax[0].set_xlabel("Load (% of own full speed)"); ax[0].set_ylabel("Time to finality (s)"); ax[0].set_title("2,000 validators", loc="left")
for a, t in ((ax[1], "500 validators"), (ax[2], "2,000 validators")):
    a.set_yscale("log"); a.set_ylim(4000, 6e5); ticks(a.yaxis, [5e3, 1e4, 2e4, 5e4, 1e5, 2e5, 5e5], big); a.set_xticks([10, 15, 20, 25, 30]); a.set_xlabel("Faulty share sized for (%)"); a.set_title(t, loc="left")
ax[1].set_ylabel("Transactions per second"); [a.grid(axis="y", c="#E6E6E6", lw=.5) for a in ax]; finish(fig, ax, "load_and_faulty_share.png", px=-.26)
# 3 sensitivity
Y = rd("sensitivity_summary.csv"); fig, ax = plt.subplots(2, 2, figsize=(7, 5.4)); ax = ax.ravel()
for a, (q, u, xl, y, t) in zip(ax, [("BW", 1e6, "Link speed (Mbit/s)", "tps", [25, 50, 100, 250, 1000]), ("Fan", 1, "Relay fan-out", "tps", [2, 4, 8]),
                                    ("Txs", 1, "Transactions per block", "delay", [500, 1000, 2000, 4000]), ("Delay", .001, "One-way network delay (ms)", "delay", [10, 50, 100, 200])]):
    for m in ST: s = Y[(Y["mode"] == m) & Y.factor.isin(["base", q])].sort_values(q); line(a, m, s[q] / u, s[y])
    a.set_xscale("log"); ticks(a.xaxis, t, plain); a.set_xlabel(xl); a.set_yscale("log"); a.grid(axis="y", c="#E6E6E6", lw=.5)
    if y == "tps": ticks(a.yaxis, [1e3, 1e4, 1e5, 1e6] if q == "BW" else [2e3, 5e3, 1e4, 2e4, 5e4, 1e5, 2e5, 5e5], big); a.set_ylabel("Transactions per second")
    else: ticks(a.yaxis, [.5, 1, 2, 3, 5, 10, 20], plain); a.set_ylabel("Time to finality at full speed (s)")
finish(fig, ax, "sensitivity.png", .05)
# 4 formula check: open marks built the formula, filled marks are new random settings
V, H = rd("formula_check.csv"), rd("holdout_runs.csv"); fig, ax = plt.subplots(1, 2, figsize=(7, 3.3), gridspec_kw=dict(width_ratios=[1, 1.15])); M = ("certified", "strict", "audited")
for m in M:
    _, c, k, _, _ = ST[m]
    for Z, fc in ((V[V["mode"] == m], "none"), (H[H["mode"] == m], c)):
        for a, y in ((ax[0], "tps"), (ax[1], "diff_pct")): a.scatter(Z.formula, Z[y], marker=k, s=20, facecolor=fc, edgecolor=c, lw=.9, zorder=3)
ax[0].plot([4e3, 3e6], [4e3, 3e6], c="k", lw=.8); ax[0].set_yscale("log"); ax[0].set_ylim(4e3, 3e6); ticks(ax[0].yaxis, [1e4, 1e5, 1e6], big); ax[0].set_ylabel("Simulated transactions per second")
ax[1].axhspan(-10, 10, color="#EFEFEF", zorder=0); ax[1].axhline(0, c="k", lw=.8); ax[1].set_ylim(-32, 22); ax[1].set_ylabel("Simulation minus formula (%)")
for a in ax: a.set_xscale("log"); a.set_xlim(4e3, 3e6); ticks(a.xaxis, [1e4, 1e5, 1e6], big); a.set_xlabel("Formula, transactions per second")
h = [Line2D([], [], marker=ST[m][2], ls="", mfc=ST[m][1], mec=ST[m][1], ms=5) for m in M] + [Line2D([], [], marker="o", ls="", mfc=f, mec="#444444", ms=5) for f in ("none", "#444444")]
finish(fig, ax, "formula_check.png", h=(h, [ST[m][0] for m in M] + ["Used to build the formula", "New random settings"]), hl=1)
