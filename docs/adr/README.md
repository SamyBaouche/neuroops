# Architecture decision records

One page per decision that would be expensive to change: the context, the options, the
choice, what it costs us, and when it would be wrong.

| ADR | Decision | Main reason |
| --- | --- | --- |
| [0001](0001-public-subnets-no-nat.md) | Public subnets, no NAT gateway | A NAT gateway costs about 33 USD/month |
| [0002](0002-secrets-manager-external-secrets.md) | Secrets Manager, not Vault | Nothing to run, survives `make down` |
| [0003](0003-argocd-bootstrapped-by-terraform.md) | Terraform installs Argo CD, Argo CD installs the rest | One owner per resource |
| [0004](0004-ai-advisor-not-actor.md) | The AI advises, it does not act | A wrong answer must stay harmless |
| [0005](0005-eks-not-ecs.md) | EKS, not ECS | The product is a Kubernetes operator |
| [0006](0006-pull-requests-not-direct-patches.md) | Pull requests, not direct patches | Reviewed, reversible, no write access |
| [0007](0007-bedrock-not-self-hosted-model.md) | Bedrock, not a GPU | A few incidents a day do not fill a GPU |
| [0008](0008-argocd-not-flux.md) | Argo CD, not Flux | UI for the demo, Argo Rollouts |
| [0009](0009-karpenter-on-a-small-base.md) | Karpenter on top of a small fixed group | Pay for a third node only when needed |
| [0010](0010-self-hosted-model-from-zero.md) | A self-hosted model that starts from zero | Private data, and no idle GPU |

To add one: copy the structure of [0006](0006-pull-requests-not-direct-patches.md), take the next number,
open a pull request. An accepted ADR is not rewritten: a new one replaces it.
