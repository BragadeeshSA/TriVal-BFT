"""Settings and faults used by run_proto.py."""
import proto
A, B, C, D = dict(N=40, G=4, K=7, KG=10), dict(N=60, G=6, K=7, KG=13), dict(N=60, G=3, K=13, KG=16), dict(N=100, G=10, K=7, KG=19)
LT = dict(strict=4.0, certified=4.0, audited=12.0)
def base(S, mode, seed, **k): return {**S, "Mode": mode, "Seed": seed, "LTime": LT[mode], "Retry": 1.0 if mode == "audited" else .2, "Win": 8 if mode == "audited" else 24, **k}
def quorum(mode, K): f = (K - 1) // 3 if mode == "strict" else (K - 1) // 2; return f, (K - f if mode == "strict" else f + 1)
def silent(c, share=.2):
    g, _ = proto.layout(c); import random; r = random.Random(c["Seed"]); b = {}
    for m in g:
        for i in r.sample(m[1:], round(share * len(m))): b[str(i)] = "silent"
    return {**c, "Byz": b}
def crash(c, which, t):
    g, _ = proto.layout(c); return {**c, "Byz": {str(g[x][0]): "crash" for x in which}, "FailAt": t}
def equiv(c, n, h=8):
    """n groups with a leader that signs two blocks for one height; f-1 members help it, the largest number that the group tolerates"""
    g, _ = proto.layout(c); f, q = quorum(c["Mode"], c["K"]); b = {}
    for x in range(n):
        b[str(g[x][0])] = "equiv"
        for i in g[x][c["K"] - f + 1:]: b[str(i)] = "collude"
    return {**c, "Byz": b, "EqH": h, "Attack": "equiv"}
def corrupt(c, h=8):
    """one local group with q faulty members: more than it tolerates"""
    g, _ = proto.layout(c); f, q = quorum(c["Mode"], c["K"]); b = {str(g[0][0]): "badtx"}
    for i in g[0][c["K"] - q + 1:]: b[str(i)] = "collude"
    return {**c, "Byz": b, "EqH": h, "Attack": "badtx"}
def starve(c, h=8):
    """the global leader never lists group 0 after height h"""
    g, _ = proto.layout(c); return {**c, "Byz": {str(g[-1][0]): "starve"}, "EqH": h, "Attack": "starve"}
