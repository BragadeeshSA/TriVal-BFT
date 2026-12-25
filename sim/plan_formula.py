"""Throughput formula of the paper: transactions/s at full speed, no faults, no transfers between groups.
Four limits: links of the local groups, blocks in flight, link of the global leader, processors of the global members (audited)."""
import math
def limits(mode, N, G, K, KG, M=2000, TxB=500, BW=1e8, Fan=4, Delay=.05, Jit=.1, Pipe=8, Trig=.75, h=2604, Ver=45e-6, Cores=4):
    block = M * TxB + 300; tb = 8 * block / BW; copies = Fan
    if mode == "audited":  # a leaf sends each block once to the global group and to its share of the other validators
        leaves = K - math.ceil((K - 1) / Fan); others = max(0, N - G * K - KG) / G
        copies = max(Fan, 1 + min(Fan, math.ceil(others / leaves)))
    d, n = 0, 1
    while n < K: d += 1; n += Fan ** d       # depth of the relay tree
    one = Delay * (1 + Jit)
    D = d * (one + Fan * tb + M * Ver / Cores) + 2 * one   # one block: relay hops with checking, then two vote steps
    L = dict(local=G * M / (tb * copies), flight=G * Pipe * M / D)
    if mode != "audited": L["top"] = M * BW / (8 * (130 * KG + h)); return L
    m = math.ceil(Trig * G)                   # mini-blocks per large block, at least
    L["top"] = M * BW / (8 * (block + h + KG * (130 + 164 + 400 / m)))  # body, certificate, acknowledgement in its message, votes
    L["cpu"] = Cores / Ver
    return L
def rate(mode, N, G, K, KG, **k): return min(limits(mode, N, G, K, KG, **k).values())
