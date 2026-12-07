#!/usr/bin/env python3
import math, random, statistics as st, sys

def logit(p):
    return math.log(p / (1 - p))

def expit(x):
    return 1 / (1 + math.exp(-x))

def calibrate(mu, sd, target, rng, k=4000):
    lo, hi = -6.0, 6.0
    draws = [rng.gauss(0, 1) for _ in range(k)]
    base = [expit(mu + sd * z) for z in draws]
    b = st.mean(base)
    for _ in range(50):
        mid = (lo + hi) / 2
        m = st.mean(expit(mu + sd * z + mid) for z in draws)
        if m - b < target:
            lo = mid
        else:
            hi = mid
    return (lo + hi) / 2

def signflip_p(d, rng, B=2000):
    obs = abs(sum(d))
    if obs == 0:
        return 1.0
    hits = 0
    for _ in range(B):
        if abs(sum(x if rng.random() < 0.5 else -x for x in d)) >= obs - 1e-12:
            hits += 1
    return (hits + 1) / (B + 1)

def power(n, delta, base, sd_task, sd_eff, runs, alpha, sims, seed):
    rng = random.Random(seed)
    mu = logit(base)
    shift = calibrate(mu, sd_task, delta, rng)
    hit = 0
    for _ in range(sims):
        d = []
        for _ in range(n):
            z = rng.gauss(0, 1)
            pa = expit(mu + sd_task * z)
            pb = expit(mu + sd_task * z + shift + rng.gauss(0, sd_eff))
            a = sum(rng.random() < pa for _ in range(runs)) / runs
            b = sum(rng.random() < pb for _ in range(runs)) / runs
            d.append(b - a)
        if signflip_p(d, rng) < alpha:
            hit += 1
    return hit / sims

if __name__ == "__main__":
    for delta in (0.10, 0.15, 0.20):
        for n in (30, 40, 50, 60, 80):
            p = power(n, delta, 0.45, 1.5, 0.75, 3, 0.025, 300, 20261207)
            p1 = power(n, delta, 0.45, 1.5, 0.75, 1, 0.025, 300, 20261207)
            print(f"delta={delta:.2f} n={n} power(3 runs)={p:.2f} power(1 run)={p1:.2f}", flush=True)
