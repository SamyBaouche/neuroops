# ADR 0006: open a pull request, do not patch the cluster

- Status: accepted
- Date: 2026-12-25

## Context

NeuroOps knows how to fix some failures. It could apply the fix itself in a second. But the
cluster is managed by Argo CD with self-heal: Git is the source of truth, and a change made
in the cluster is undone at the next sync.

## Options

| | Patch the cluster | Commit to `main` | Open a pull request |
| --- | --- | --- | --- |
| Time to fix | Seconds | Minutes | Minutes, plus the human |
| Survives Argo CD self-heal | No | Yes | Yes |
| Reviewed before it runs | No | No | Yes |
| Can be reverted with Git | No | Yes | Yes |
| Rights NeuroOps needs in the cluster | Write on Deployments | Read | Read |

## Decision

**A pull request, always merged by a human.** Two modes exist: `dry-run` (default: events,
Slack, nothing else) and `pr`.

The guardrails run before the pull request: memory and replica caps, three pull requests per hour,
excluded namespaces, no second pull request for the same incident.

The API also accepts `mode: auto`, with an explicit `allowAuto: true`. It is **not
implemented**: it behaves like `dry-run`. It will need its own RBAC and its own decision.

## Consequences

- The operator is read-only on workloads. A bug or a stolen token of its service account
  cannot change a Deployment.
- Recovery waits for a person. At 3 AM, that is the longest part of the incident.
- The GitHub token becomes the most sensitive secret of the system. See the
  [threat model](../threat-model.md).

## When this choice would be wrong

For a failure that costs money every second, with a fix that is always the same (restart,
scale out), automation without a human is better. Kubernetes already covers these two:
liveness probes and the HPA.
