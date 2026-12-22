# AWS costs

Budget: **60 USD of credits**. Rule: the guardrail exists before any resource.

## Guardrails

- AWS Budget `neuroops-monthly`: 60 USD, email at 10, 30 and 50 USD actual
  spend, and when the forecast passes 60 USD. Credits are **excluded** from
  the budget on purpose: with them included, spend would show about 0 USD
  while the credits burn.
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
| 2 x t4g.medium Spot (about 70% below on-demand 0.0336) | ~0.020 |
| 2 x public IPv4 | 0.010 |
| 2 x 20 GB gp3 | 0.004 |
| NAT gateway | 0 (none, see ADR 0001) |
| Load balancer | 0 (none) |
| **Total** | **~0.14** |

A 4-hour session costs about 0.55 USD; 60 USD covers about 400 hours. Always
on, the same cluster would cost about 100 USD/month: that is why it is
ephemeral.

Always-on resources (`envs/global`): budget (2 free per account), ECR
storage (cents), IAM and the OIDC provider (free), state bucket (cents).

## Measured

| | Value |
| --- | --- |
| `make up` | _to fill: seconds_ |
| `make down` | _to fill: seconds_ |
| Cost of a session (Cost Explorer, tag Project=neuroops) | _to fill_ |

## To check in the console

- Billing > Credits: which services the credits cover, and whether Amazon
  Bedrock third-party models are included (Amazon Nova is first-party).
