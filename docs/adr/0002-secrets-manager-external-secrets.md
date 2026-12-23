# ADR 0002: AWS Secrets Manager and External Secrets instead of Vault

- Status: accepted (replaces the Vault lab install)
- Date: 2026-12-23

## Context

Secrets (the Slack webhook, the GitHub token used in pr mode) lived in a
HashiCorp Vault installed in the cluster. On minikube that meant unsealing
it by hand after each reboot, TLS off and scripts using the root token. On
EKS the cluster is destroyed after each session, so an in-cluster Vault
would lose its data every time, or need its own storage and unseal setup.

## Decision

- **AWS Secrets Manager** is the source of truth. Terraform (`envs/global`)
  creates the secret containers only; values are set with the AWS CLI
  (`make secrets`), so they never appear in Terraform code or state.
- **External Secrets Operator** (installed by Argo CD) copies each secret
  into a Kubernetes Secret through one `ClusterSecretStore` and refreshes
  it every hour. Applications keep reading ordinary Secrets.
- ESO gets AWS credentials from **EKS Pod Identity**: an IAM role bound to
  the `external-secrets/external-secrets` service account, allowed only
  `GetSecretValue` and `DescribeSecret` on `neuroops/*`. No access keys.

## Consequences

- Secrets survive `make down`: a new cluster has them a few minutes after
  `make up`, with no manual step.
- Cost: 0.40 USD per secret per month (0.80 USD for two).
- Rotation is one `put-secret-value`; pods see it at the next refresh
  (or restart, for env vars).
- Minikube has no Pod Identity: there the Secret is created by hand. The
  charts render `ExternalSecret` only when the CRD exists.

## Alternatives considered

- **Vault on EKS**: dynamic secrets and leases, but it needs storage, an
  unseal mechanism (KMS auto-unseal) and its own upgrades. Too much for two
  static secrets on an ephemeral cluster.
- **Sealed Secrets**: encrypted secrets in Git, but the key lives in the
  cluster and is lost with every `make down`.
- **SSM Parameter Store** (free standard tier): would work with the same
  ESO setup; Secrets Manager was chosen for built-in rotation and to match
  what most AWS teams use. Switching is a one-line change in the store.
