# Runbooks

One page per failure NeuroOps detects. Each one follows the same order:
confirm, mitigate, verify, follow up. Start with `kubectl neuroops explain`.

| Failure | Runbook | NeuroOps fix |
| --- | --- | --- |
| OOMKilled | [oomkill.md](oomkill.md) | Memory limit +50%, capped |
| CrashLoopBackOff | [crashloop.md](crashloop.md) | Previous image |
| ImagePullBackOff | [imagepull.md](imagepull.md) | Closest previous tag, else diagnosis |
| Stuck rollout | [stuck-rollout.md](stuck-rollout.md) | Previous image and resources |

Practice them with the game day: `scripts/gameday.sh` (reports in [../gameday](../gameday/)).
