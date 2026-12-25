# Game days

`scripts/gameday.sh` injects OOMKill, CrashLoopBackOff, ImagePullBackOff and a
stuck rollout into throwaway Deployments in the `gameday` namespace (outside
Argo CD, under a dry-run policy) and measures the time NeuroOps takes to
detect each one. Each run writes `report-<date>.md` here.

```bash
make up && make gameday && make down
```

## Measuring the repair time

The game day measures detection. `scripts/mttr.sh` measures the whole repair on staging, with and without NeuroOps:

```bash
make mttr-manual      # staging breaks, you find the cause and fix it on main. NeuroOps is muted
make mttr-neuroops    # staging breaks the same way, NeuroOps opens the pull request, you merge it
```

- The failure is a surprise: a bad image tag, or a readiness probe on a path that does not exist.
- The clock runs from the moment the bad version is live to the moment staging is healthy again.
- A client in the cluster sends 5 requests per second: the availability is what it saw.
- Each run adds a line to `docs/results/mttr-runs.csv`.
- Wait until CI on `main` is finished between two runs, because it also deploys to staging.

**Limits.** The person who fixes staging also wrote the script, so the manual times are optimistic. A few runs are examples, not
statistics.
