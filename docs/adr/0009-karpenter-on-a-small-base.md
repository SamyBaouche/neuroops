# ADR 0009: Karpenter on top of a small fixed node group

- Status: accepted
- Date: 2026-12-25

## Context

The cluster ran on a fixed number of nodes. The HPA could ask for pods that fit nowhere, and the only
answer was to pay for a larger group all the time.

## Options

| | Karpenter | Cluster Autoscaler | EKS Auto Mode |
| --- | --- | --- | --- |
| Picks the instance type for the pods | Yes, in a list we give | No, one group per type | Yes |
| Removes and replaces nodes to save money | Yes | Only removes empty ones | Yes |
| Who runs it | Us | Us | AWS |
| Extra price | None | None | A fee on each instance |

## Decision

**Karpenter for the peaks, and the managed group of two nodes as a base.** Karpenter runs on the base, so it can
never delete the node it needs. The issue asked to replace the managed group completely: that needs Fargate or
Auto Mode to host Karpenter, for a gain of a few cents per session.

Limits: small ARM Spot instances only, 6 vCPU in total, nodes renewed every day.

## Consequences

- **Terraform does not know these nodes.** `make down` removes them first, and the kill switch finds them by tag.
  Without this, they would keep costing money after the cluster is gone.
- The IAM policy of the controller is large. It is the official one, limited to instances tagged for this
  cluster, without the right to create instance profiles.
- A Spot interruption is announced two minutes ahead through SQS, and Karpenter starts the replacement. This covers the
  nodes it launched, not the managed group, which EKS handles.

## When this choice would be wrong

With a constant load: a fixed group with a Savings Plan is cheaper and simpler.
