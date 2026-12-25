# ADR 0005: EKS, not ECS

- Status: accepted
- Date: 2026-12-25

## Context

NeuroOps needs a place to run on AWS, with a budget of 60 USD of credits. ECS is
simpler and its control plane is free. EKS costs 0.10 USD/h for the control plane,
which is about two thirds of what the demo cluster costs per hour.

## Options

| | EKS | ECS on Fargate | k3s on one EC2 instance |
| --- | --- | --- | --- |
| Runs a Kubernetes operator | Yes | No | Yes |
| Control plane | 0.10 USD/h | Free | Free |
| Who runs the control plane | AWS | AWS | Us |
| IAM for each workload | Pod Identity | Task roles | To build |
| Same tools as locally (kind, Helm, Argo CD) | Yes | No | Yes |

## Decision

**EKS**. NeuroOps *is* a Kubernetes controller: it watches pods, reads custom resources
and writes events. On ECS the product would have to be rewritten.

The cost is handled by the lifecycle, not by the platform: the cluster exists only during
a session (`make up`, `make down`), and a nightly job deletes it if someone forgets.

## Consequences

- About 0.10 USD/h is paid before the first pod runs.
- One Kubernetes version to upgrade every year or so. The cluster refuses extended
  support (`upgrade_policy = STANDARD`), which would cost 0.60 USD/h.
- The rest of the stack (Argo CD, Kyverno, External Secrets, Prometheus) installs from
  public Helm charts, and the same charts run on kind for free.

## When this choice would be wrong

A team with a few stateless services and no Kubernetes experience should take ECS on
Fargate: less to learn, less to upgrade, no idle control plane to pay.
