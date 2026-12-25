# Prototype of TriVal-BFT

A working program for one validator, written in Go with the standard library only. One process runs per validator.

- `wire.go`: message format, blocks, transactions and Ed25519 signatures.
- `net.go`: TCP connections on one machine. The link rate and the delay are imposed on every message, because all processes share one computer.
- `core.go`: consensus of one group (used for local groups and for the global group), relay tree, replacement of a leader.
- `node.go`: the three modes, acknowledgements, large blocks, proofs of finality, non-voting validators and the faulty behaviours.
- `proto.py`: starts all processes, collects their logs, checks that all honest validators hold the same final blocks, and runs the simulator with the same settings.
- `cases.py`, `run_proto.py`: the settings and the complete series of runs.
- `results/runs.jsonl`: one line per run (75 runs). The six runs "global leader leaves out a group" use the present code. The other 69 were made before the rule against leaving out a group (`leftOut` in `node.go`) was added.
- `results/repeated_with_new_rule.jsonl`: one run of each of the 21 other cases, repeated with the present code. `compare_rule.py` compares them with the first runs.

Run: `go build -o node . && (cd ../sim && go build -o sim .) && python3 run_proto.py results`. It takes about 120 minutes on two cores.

## What it covers
Strict, certified and audited mode; several blocks in flight; relay trees; non-voting validators; acknowledgements and availability certificates; requests for missing items; replacement of local and global leaders; conflicting blocks of a faulty leader; settlement by the global group; an unsafe local group.

## What it does not cover
- Transactions between two groups, and a check of account balances. A transaction is valid if its signature is correct and its account belongs to the group.
- Members that withhold data, false reports and refused transfers. These are covered by the simulator.
- Combined (BLS) signatures. Certificates are lists of Ed25519 signatures. Votes and acknowledgements are padded to the sizes that the simulator uses.
- A real network between machines, and storage on disk.
- Groups large enough for the risk target of the paper. The groups are small so that all processes fit on one machine.
