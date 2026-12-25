# How TriVal-BFT works: a guide to the project and its code

This guide explains the idea, the steps of the protocol, what each program does and how the results of the paper were made. It is written for a reader who knows basic networking and programming but is new to consensus protocols.

**Contents:** [1 The idea](#1-the-idea) · [2 The project at a glance](#2-the-project-at-a-glance) · [3 The path of a transaction](#3-the-path-of-a-transaction) · [4 The three modes](#4-the-three-modes) · [5 Group plans](#5-step-1-group-plans) · [6 Formula](#6-step-2-throughput-formula) · [7 Simulator](#7-step-3-the-simulator) · [8 Prototype](#8-step-4-the-prototype) · [9 When something fails](#9-when-something-fails) · [10 Experiments](#10-how-the-experiments-were-made) · [11 Try it](#11-try-it-yourself) · [12 Limits](#12-what-the-code-does-not-do)

## 1 The idea

In many blockchains every validator checks every transaction. More validators then add safety but no speed.

TriVal-BFT divides the validators into **local groups** that work in parallel. One **global group** collects their results and makes them final. Small groups give more parallel work, but a small group may by chance contain too many faulty members. The project therefore answers three questions:

1. How small can the groups be if the risk of an unsafe draw must stay below one in a million?
2. Which way of checking the groups is best for a given network?
3. How many transactions per second can the network process?

| Word | Meaning |
|---|---|
| Validator | A computer that checks and orders transactions |
| Mini-block | A block of transactions made by one local group |
| Large block | A block of the global group. It lists mini-blocks |
| Certificate | A collection of signed votes that proves a decision |
| Final | The transaction can no longer be changed |
| Faulty share (β) | The largest share of faulty validators that the network is planned for |

## 2 The project at a glance

```mermaid
flowchart TD
    A["Network: validators, faulty share, links"] --> B["Group plans<br/>sim/sizing.py"]
    B --> C["Throughput formula<br/>sim/plan_formula.py"]
    B --> D["Simulator<br/>sim/main.go"]
    B2["Small test groups"] --> E["Prototype<br/>prototype/*.go"]
    C --> F["Compare formula and simulation"]
    D --> F
    D --> G["Compare simulation and prototype"]
    E --> G
    F --> H["Tables and figures of the paper"]
    G --> H
```

Each part checks another one. The formula is compared with the simulator, and the simulator is compared with a program that really runs.

## 3 The path of a transaction

```mermaid
sequenceDiagram
    participant C as Client
    participant L as Local leader
    participant M as Local members
    participant G as Global members
    participant K as Global leader
    C->>L: transaction
    L->>M: mini-block through the relay tree
    M->>M: check, then two rounds of votes
    Note over M: enough votes form the local certificate
    M->>G: header and certificate (audited: whole mini-block)
    G->>K: signed acknowledgements, sent every 50 ms
    K->>G: large block that lists the next mini-blocks
    G->>G: check, then two rounds of votes
    Note over G: the listed mini-blocks are now final
    G->>L: proof that the mini-block is final
    L->>M: proof through the relay tree
```

1. **Collect.** The leader of a local group fills a mini-block with transactions and links it to the previous one by a hash.
2. **Spread.** The mini-block travels along a tree. Each member serves at most four others, so the leader does not have to send it to everybody. A member passes the mini-block on first and checks the transactions afterwards.
3. **Vote locally.** Two rounds of signed votes follow. Enough votes of the second round form a certificate.
4. **Report.** The certificate goes to the global group. Its members acknowledge that they hold the data.
5. **Order globally.** The global leader lists mini-blocks that enough members have acknowledged. It proposes a large block when at least three quarters of the groups have something new, or after a time limit.
6. **Finish.** When the global group has voted twice, all listed mini-blocks are final. The proof goes back to the local groups.

Several mini-blocks and large blocks are in progress at the same time. A group does not wait for the end of step 6 before it starts the next mini-block.

## 4 The three modes

| | Strict | Certified | Audited |
|---|---|---|---|
| A local group may contain | fewer than 1/3 faulty members | fewer than 1/2 | fewer than 1/2 |
| Sent to the global group | header and certificate | header and certificate | whole mini-block |
| The global group | orders headers | orders headers and picks one block per position | also checks every transaction again |
| Must be safe | all groups | all groups | only the global group |
| Best for | comparison with conventional sharding | most networks | small networks with many faulty validators |

```mermaid
flowchart TD
    A["Compute the largest safe plan of each mode"] --> B["Predict the speed of each plan with the formula"]
    B --> C{"Does certified mode have more than two groups?"}
    C -- yes --> D["Certified mode was the fastest"]
    C -- no --> E["Audited mode was the fastest"]
```

The simple rule at the end holds for the 17 cases studied in the paper. In general, the predictions of the formula decide.

## 5 Step 1: group plans

File: `sim/sizing.py`

The groups are drawn at random. The chance that a group contains too many faulty members follows the hypergeometric distribution, the same rule that describes drawing red and white balls from a bag without putting them back.

```mermaid
flowchart TD
    A["Start with G = 1 local group"] --> B["Share the risk: 0.000001 / (G + 1) for each group"]
    B --> C["Find the smallest safe local group and global group"]
    C --> D{"Do G local groups and the global group fit into the network?"}
    D -- yes --> E["Store this plan and set G = G + 1"]
    E --> B
    D -- no --> F["Use the last stored plan"]
```

- `small()` finds the smallest group size for a given risk.
- `fit()` runs the search above for strict and certified mode. In audited mode a local group cannot make a wrong result final, so it only has to meet a weaker target of 0.001 for the risk that it stalls.

Example: 2,000 validators with up to 20% faulty ones give 27 local groups of 63 members and a global group of 253 in certified mode, but only 7 local groups of 235 in strict mode.

## 6 Step 2: throughput formula

File: `sim/plan_formula.py`

The speed of the network is set by its narrowest point. `limits()` computes four limits, and `rate()` returns the smallest one:

| Limit | Question |
|---|---|
| `local` | How fast can the members of a local group pass on their mini-blocks? |
| `flight` | How many unfinished mini-blocks may a group have, and how long does one take? |
| `top` | How much can the link of the global leader receive? |
| `cpu` | How many signatures can a global member check? (audited mode only) |

The formula was built with 98 simulated settings. It was then frozen and tested on 30 new random settings (`run_holdout.py`). In 27 of them it was within 10% of the simulation.

## 7 Step 3: the simulator

File: `sim/main.go`. It extends the simulator of [EDR-BFT](https://github.com/BragadeeshSA/EDR-BFT) with local groups, a global group, the three modes, transfers between groups and more faults.

A real test with 10,000 computers is hardly possible. The simulator therefore keeps a list of events, such as "message arrives" or "processor is ready", and always handles the earliest one. No real time passes between events.

```mermaid
flowchart TD
    A["Settings as JSON"] --> B["Draw the groups at random"]
    B --> C["Take the earliest event"]
    C --> D["Receiving link: wait in the queue"]
    D --> E["Processor: check signatures"]
    E --> F["Apply the rule of the protocol"]
    F --> G["Send new messages: link queue, delay, jitter"]
    G --> C
    F --> H["Results as JSON"]
```

**What is modelled for every validator:** a queue for sending, a queue for receiving and a processor with four cores. Every message takes time according to its size, the link rate and the network delay. The time to check a signature was measured on a real processor.

**Where the steps of Section 3 are found in the code**

| Function | Task |
|---|---|
| `main` | Reads the settings, draws the groups, starts the run and prints the results |
| `run` | The event loop: link, processor, then the rule for each type of message |
| `send` | Puts a message into the sending queue and adds the network delay |
| `nextMini`, `propose`, `forward` | Fill a mini-block and send it along the relay tree |
| `order` | Moves silent or reported members to the end of the tree |
| `accept`, `check`, `commit` | The two rounds of votes |
| `groupCommit` | Hands the certified mini-block to the global group |
| `ack`, `tryGlobal`, `globalCommit` | Acknowledgements, large blocks, final decision |
| `fetch` | Requests a missing mini-block |
| `viewChange`, `newView` | Replace a leader that has failed |
| `settle`, `bundle` | Transfers between groups: debit, credit, refund |
| `tail` | Median, 99th percentile and longest time to finality |

**Important settings:** `N` validators, `G` local groups of size `K`, global group of size `KG`, `LQ` local rule (`third` or `half`), `Audit` checks everything again, `BW` link rate in bits per second, `Delay` in seconds, `Fan` fan-out of the tree, `Pipe` mini-blocks in flight, `Txs` transactions per mini-block, `Silent`, `NoRelay`, `Withhold` shares of faulty members, `Seed` start value of the random numbers. All settings are explained in the type `Cfg`.

**Important results:** `tps` final transactions per second, `lat` mean time to finality in seconds at full speed, `otps` and `olat` the same for a given load, `p50`, `p99`, `pmax` the spread of the delay.

## 8 Step 4: the prototype

Folder: `prototype/`. This is a working network. Every validator is a separate program, the messages travel over real TCP connections, and every vote and transaction carries a real Ed25519 signature.

```mermaid
flowchart TD
    A["proto.py writes the settings"] --> B["starts one process for each validator"]
    B --> C["validators work for 60 to 160 seconds"]
    C --> D["each writes its final blocks to a log"]
    D --> E["proto.py compares the logs of all honest validators"]
    E --> F{"Is any final block different?"}
    F -- "no (all 75 runs)" --> G["Compute speed and delay"]
    F -- yes --> H["Count a conflict"]
    G --> I["Run the simulator with the same settings and compare"]
```

| File | Task |
|---|---|
| `wire.go` | Format of the 11 message types, blocks, transactions and signatures |
| `net.go` | TCP connections. All processes share one computer, so the link rate and the delay are imposed on every message |
| `core.go` | Consensus of one group. The same code serves the local groups and the global group |
| `node.go` | One validator: the modes, acknowledgements, large blocks, proofs, missing data, faulty behaviour |
| `cases.py` | The group plans and the faults |
| `run_proto.py` | The complete series of runs |
| `proto.py` | Starts a run, checks it and compares it with the simulator |

**Inside one validator** (`run` in `node.go`): one loop handles messages, timers and a check every 50 ms. The most important rules are:

- `onProp` in `core.go`: check the hash and the signature of the leader, pass the block on, check the content, then vote.
- `checkLarge` in `node.go`: vote for a large block only if it continues every group without gaps and every listed item has enough acknowledgements.
- `localDecide` and `globalDecide`: what happens after a local or a global decision.
- `leftOut`: watches that no group is left out by the global leader.

**Faults that were tried:** silent members, a local or global leader that stops, a leader that signs two different blocks for the same position, a local group with too many faulty members, and a global leader that ignores one group.

## 9 When something fails

```mermaid
flowchart TD
    A["Something is missing or late"] --> B{"What happened?"}
    B -- "A member lacks a mini-block" --> C["It asks a member that has it"]
    B -- "A member is silent or does not relay" --> D["It moves to the end of the tree and keeps its vote"]
    B -- "A leader has stopped" --> E["Members send their state to the next leader, which continues"]
    B -- "A leader signs two blocks" --> F["The global group makes at most one of them final"]
    B -- "The global leader ignores a group" --> G["Members announce the mini-block, then ask for a new leader"]
```

If a local group has more faulty members than its bound, the modes differ. In audited mode the invalid block is rejected and only this group stalls. In strict and certified mode the group must be safe, which is why the plans of Section 5 cover the risk of every group. The prototype shows both cases for certified and audited mode.

## 10 How the experiments were made

1. The simulator was extended step by step: several blocks in flight, relay trees, acknowledgements in batches, transfers between groups, handling of faulty relays, replacement of leaders.
2. The main experiments were run for up to 10,000 validators, with two or three random seeds for most settings.
3. The formula was built with these results, frozen, and tested on 30 new settings.
4. The prototype was written and compared with the simulator. It led to additional rules, for example for a missing predecessor.
5. A last review showed that a faulty global leader could leave out one group for good. A rule against this was added to the paper and to the prototype (`leftOut`), and 21 earlier runs were repeated with it.
6. Two more series were added: the slowest transactions (`run_tail.py`) and the step from a base design that follows MBFT to TriVal-BFT (`run_steps.py`).

The saved results hold 948 simulation runs and 96 prototype runs. The [README](../README.md) lists which script belongs to which table or figure.

**How the results are kept checkable:** the random seeds are fixed, so a simulation gives the same numbers again. The settings of a run are stored with its result or in its script. The prototype measures real time, so its numbers vary slightly from run to run.

## 11 Try it yourself

You need Go 1.22 or later and Python 3.8 or later.

```bash
pip install -r requirements.txt
bash smoke_test.sh          # quick test of everything
```

One simulation, step by step:

```bash
cd sim
go build -o sim .
python3 sizing.py           # prints the group plans
python3 -c "
import json, subprocess
from run_scale import conf
c = {**conf('certified', 500), 'Seed': 1000}     # 500 validators, certified mode
print('plan:', c['G'], 'x', c['K'], '/', c['KG'])
o = json.loads(subprocess.run(['./sim'], input=json.dumps(c), capture_output=True, text=True).stdout)
print('transactions per second: %.0f, time to finality: %.2f s' % (o['tps'], o['lat']))"
```

Expected output of the last command:

```text
plan: 6 x 51 / 166
transactions per second: 37572, time to finality: 3.23 s
```

To try something else, change a setting before the run, for example `c['BW'] = 5e7` for links of 50 Mbit/s or `c['Silent'] = 0.2` for 20% silent members.

## 12 What the code does not do

- The prototype has been tested on one computer only. The addresses in `net.go` point to the same machine.
- Transactions are checked by their signature. They are not executed as in a complete blockchain platform, and nothing is stored in a database.
- Members do not download the state of a group when the groups are drawn again.
- Transactions over more than two groups are not covered.
- The prototype does not include transfers between groups, withheld data and false reports. These are simulated.
- The keys of the prototype are made from the seed. They are for tests only and must not be used in a real network.
