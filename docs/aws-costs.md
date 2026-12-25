# AWS costs

Budget: **60 USD of credits**. Rule: the guardrail exists before any resource.

## Guardrails

- AWS Budget `neuroops-monthly`: 60 USD, email at 5, 15 and 25 USD actual
  spend, and when the forecast passes 60 USD. Credits are **excluded** from
  the budget on purpose: with them included, spend would show about 0 USD
  while the credits burn.
- **Kill switch** at 35 USD actual spend: the budget publishes to SNS, which
  runs the `neuroops-killswitch` Lambda. It deletes every EKS cluster tagged
  `Lifecycle=ephemeral` (node groups first, then the cluster) and any EC2
  instance left with that tag. It fires well below 60 USD because AWS billing
  data lags by up to about a day: by the time the budget sees 35 USD, more
  may already be spent.
- **Nightly reaper**: the same Lambda runs every night at 03:00 (Toronto), so
  a forgotten `make down` costs at most one evening (about 1 USD).
- `make panic` runs the kill switch right away, even without Terraform.
- Every resource is tagged `Project=neuroops` (`default_tags`), so Cost
  Explorer can filter by project. Demo resources also carry
  `Lifecycle=ephemeral` for the nightly reaper (v0.9).
- ECR keeps the 100 most recent images (about 25 builds).
- EKS refuses extended support (`upgrade_policy = STANDARD`): an old version
  would cost 0.60 USD/h for the control plane instead of 0.10 USD/h.
- The demo cluster is destroyed after each session: `make down`.

## Demo cluster, per hour (us-east-1, estimate)

| Item | USD/h |
| --- | --- |
| EKS control plane (standard support) | 0.100 |
| 2 x t4g.large Spot (about 70% below on-demand 0.0672) | ~0.040 |
| 2 x public IPv4 | 0.010 |
| 2 x 20 GB gp3 | 0.004 |
| NAT gateway | 0 (none, see ADR 0001) |
| Load balancer | 0 (none) |
| **Total** | **~0.16** |

A 4-hour session costs about 0.65 USD; 60 USD covers about 375 hours. Always
on, the same cluster would cost about 115 USD/month: that is why it is
ephemeral.

## Cost of each workload

OpenCost runs in the cluster (`argocd/apps/opencost.yaml`) and Grafana shows the result in **NeuroOps / Cost**:
cost per namespace, per pod, and the share that is paid but reserved by nobody.

- Prices are fixed in the configuration: t4g.large Spot at about 0.023 USD per hour, split between CPU and memory. They
  are an estimate, and need an update when the node type changes. The bill is the reference.
- OpenCost does not see the EKS control plane (0.10 USD per hour), which is the largest line. The dashboard adds it.
- A NeuroOps pull request that changes a memory limit says what it can cost per month at most.

## Three ways to run it, per month

| | USD/month |
| --- | --- |
| Idle: no cluster, only what stays on between sessions | ~1 |
| Demo: 5 sessions of 4 hours | ~4 |
| Demo cluster left on all month | ~115 |
| **Production profile** (below) | **~500** |

### What production would cost

Estimate from list prices in us-east-1 (December 2026), before traffic, support plan and any
Savings Plan. It is a sizing exercise: this profile has not been deployed.

| Item | Quantity | USD/month |
| --- | --- | --- |
| EKS control plane | 1 | 73 |
| m7g.large on-demand, the stable base | 3, one per AZ | 179 |
| m7g.large Spot, for peaks | 2 on average | ~66 |
| NAT gateway, before data processing | 3, one per AZ | 99 |
| ALB | 1, low traffic | ~22 |
| WAF | 1 web ACL, managed rules | ~10 |
| EBS gp3 | ~350 GB, nodes and Prometheus | 28 |
| CloudTrail, GuardDuty, KMS, logs | low volume | ~25 |
| **Total** | | **~500** |

Where to cut first:

1. **NAT gateways** (20%): one instead of three saves 66 USD, but an AZ failure then cuts
   internet access for all nodes. VPC endpoints for ECR and S3 reduce the data part.
2. **The on-demand base** (36%): a one-year Compute Savings Plan, once the load is known.
3. **Do not cut** the third AZ or WAF to save 10%: those are the reasons to pay for this profile.

## What stays on

Always-on resources (`envs/global`): budget (2 free per account), ECR
storage (cents), IAM and the OIDC provider (free), state bucket (cents),
kill switch Lambda, SNS and schedule (free tier: a few invocations a month),
incident reports bucket (cents, deleted after 30 days),
2 Secrets Manager secrets (0.40 USD each per month, so 0.80 USD/month; API
calls are a few cents at a 1-hour refresh).

## Nodes that come and go

The cluster has two fixed Spot nodes. Karpenter adds others when pods do not fit, and removes them about a minute after
they are no longer needed. `make karpenter-demo` shows both.

| Peak of 2 hours a day that needs a third node | Node hours per month | USD/month |
| --- | --- | --- |
| Third node always on | 730 | ~17 |
| Third node from Karpenter | ~65 | ~1.5 |

Estimate at 0.023 USD per hour for t4g.large Spot. The NodePool allows 6 vCPU at most, about 0.07 USD per hour, so that a
mistake in a Deployment cannot get expensive.

## Measured

| | Value |
| --- | --- |
| `make up` (VPC + EKS 1.37 + 2 nodes, 27 resources, before Argo CD) | 809 s (13.5 min) |
| `make down` (27 resources) | 348 s (5.8 min) |
| Cost of that first session (about 25 min of cluster) | about 0.08 USD |
| `make up` with Argo CD installed (35 resources) | 717 s (12 min) |
| `make up` from nothing, on 2026-12-24 with 2 x t4g.large | 855 s (14 min) |
| Apps Healthy about 15 min later | 12 of 14; the other 2 were configuration errors, fixed since |

## To check in the console

- Billing > Credits: which services the credits cover, and whether Amazon
  Bedrock third-party models are included (Amazon Nova is first-party).
