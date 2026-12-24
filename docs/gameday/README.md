# Game days

`scripts/gameday.sh` injects OOMKill, CrashLoopBackOff, ImagePullBackOff and a
stuck rollout into throwaway Deployments in the `gameday` namespace (outside
Argo CD, under a dry-run policy) and measures the time NeuroOps takes to
detect each one. Each run writes `report-<date>.md` here.

```bash
make up && make gameday && make down
```
