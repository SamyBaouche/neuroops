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
- ECR keeps the 10 most recent images.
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

Always-on resources (`envs/global`): budget (2 free per account), ECR
storage (cents), IAM and the OIDC provider (free), state bucket (cents),
kill switch Lambda, SNS and schedule (free tier: a few invocations a month),
2 Secrets Manager secrets (0.40 USD each per month, so 0.80 USD/month; API
calls are a few cents at a 1-hour refresh).

## Measured

| | Value |
| --- | --- |
| `make up` (VPC + EKS 1.37 + 2 nodes, 27 resources, before Argo CD) | 809 s (13.5 min) |
| `make down` (27 resources) | 348 s (5.8 min) |
| Cost of that first session (about 25 min of cluster) | about 0.08 USD |
| `make up` with Argo CD installed (35 resources) | 717 s (12 min) |
| `make up` until all apps are Healthy | _to fill_ |

## To check in the console

- Billing > Credits: which services the credits cover, and whether Amazon
  Bedrock third-party models are included (Amazon Nova is first-party).
