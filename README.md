# TriVal-BFT

Code and results for the paper "TriVal-BFT: A Two-Layer Consensus Protocol with Exact Group Sizing and Mode Selection for Scalable Consortium Blockchains".

TriVal-BFT divides the validators of a consortium blockchain into local groups that work in parallel and one global group that makes their blocks final. It has three validation modes: strict, certified and audited.

| Folder | Content |
|---|---|
| `sim/` | Discrete-event simulator in Go (`main.go`), group plans (`sizing.py`), throughput formula (`plan_formula.py`), experiment scripts, results and figures |
| `docs/` | [How it works](docs/HOW_IT_WORKS.md): a guide with diagrams to the protocol, the code and the experiments |
| `prototype/` | Working prototype in Go with one process per validator, TCP and Ed25519 signatures. It has its own README |

## Requirements
Go 1.22 or later, Python 3.8 or later, `pip install -r requirements.txt`. Quick test, under two minutes: `bash smoke_test.sh`.

## Where the results of the paper come from
Run the scripts in `sim/` after `go build -o sim .`; each takes the name of an output file.

| Paper | Script | Saved results in `sim/results/` |
|---|---|---|
| Tables 4, 5, 6 | `sizing.py` | printed |
| Table 8, Fig. 2 | `run_scale.py` | `scale_runs.csv`, `network_size_summary.csv` |
| Fig. 3a, Table 9 | `run_load_beta.py`, `run_beta30.py` | `load_beta_runs.csv`, `beta30_runs.csv`, `load_summary.csv`, `faulty_share_summary.csv` |
| Table 10, Table 11 | `run_fixes.py`, `run_cases.py` | `fixes_runs.csv`, `cases_runs.csv` |
| Fig. 4 | `run_sens.py` | `sens_runs.csv`, `audited_long_runs.csv`, `sensitivity_summary.csv` |
| Table 12, Fig. 5 | `run_holdout.py` | `holdout_runs.csv`, `formula_check.csv` |
| Tables 13, 14 | `prototype/run_proto.py` | `prototype/results/` |
| Table 15 | `run_tail.py` | `tail_runs.csv`, `tail_summary.csv` |
| Table 16 | `run_steps.py` | `steps_runs.csv` |

`make_figures.py` draws Figs. 2 to 5 from the saved results, and `make_protocol_figure.py` draws Fig. 1. All settings of a run are stored with its result or in its script, and the random seeds are fixed. The full set of simulations takes several hours on two processor cores.

The simulator extends that of EDR-BFT (https://github.com/BragadeeshSA/EDR-BFT).

## Use of AI tools
The code was written with the help of a large language model (Claude, Anthropic).

## Licence
MIT, see `LICENSE`.
