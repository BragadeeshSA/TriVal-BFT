"""Group plans from exact hypergeometric probabilities (Section 5 of the paper).
Usage: python sizing.py     prints Tables 4, 5 and 6"""
from scipy.stats import hypergeom

EPS, EPSL = 1e-6, 1e-3
third, half = (lambda n: (n - 1) // 3), (lambda n: (n - 1) // 2)

def small(N, F, eps, tol, step):
    return next((n for n in range(4 if step == 3 else 5, N + 1, step) if hypergeom.sf(tol(n), N, F, n) <= eps), None)

def fit(N, beta, mode):
    """largest number of groups G with local size nL and global size nG"""
    F = int(beta * N + 1e-9)
    if mode == "audited":
        g, l = small(N, F, EPS, third, 3), small(N, F, EPSL, half, 2)
        return ((N - g) // l, l, g) if g and l and N - g >= l else (0, l, g)
    best, G = (0, None, None), 1
    while True:
        e = EPS / (G + 1); g = small(N, F, e, third, 3)
        l = g if mode == "strict" else small(N, F, e, half, 2)
        if g is None or l is None or G * l + g > N: return best
        best = (G, l, g); G += 1

if __name__ == "__main__":
    from plan_formula import limits
    M = ("strict", "certified", "audited")
    print("Tables 4 and 5: plans G x n / m (0: no plan)")
    for N, beta in [(n, .2) for n in (500, 1000, 2000, 5000, 10000)] + [(n, b) for n in (500, 1000, 2000) for b in (.1, .25, .3)]:
        print(N, beta, *("%s %d x %s / %s" % (m, *fit(N, beta, m)) for m in M), sep=" | ")
    print("Table 6: limits for 2,000 validators")
    for m in M:
        G, l, g = fit(2000, .2, m); G = min(G, 6) if m == "audited" else G
        print(m, {k: round(v) for k, v in limits(m, 2000, G, l, g).items()})
