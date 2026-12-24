# Delivery: release, supply chain, DORA

## Two pipelines

| Pipeline | Trigger | What it ships |
| --- | --- | --- |
| `ci-cd.yml` | push to `main` | Demo app: test, build on native amd64 and arm64 runners, Trivy, push to ECR, cosign sign, bump `charts/demo-app/values.yaml` (Argo CD deploys it) |
| `release.yml` | tag `vX.Y.Z` | Operator and DORA exporter images on GHCR, Trivy, SBOM, cosign signature and SBOM attestation, Helm chart as OCI, GitHub release |
| `terraform.yml` | PR on `terraform/` | fmt, validate, read-only plan of `global` and `demo`, one PR comment per root with the plan and the tfguard review |

```bash
make release VERSION=v0.9.0     # tags and pushes; release.yml does the rest
```

The first release creates the GHCR packages as **private**. Make
`neuroops`, `neuroops-dora` and `charts/neuroops` public once in GitHub:
Profile > Packages > package > Package settings > Change visibility.

## Supply chain

- **Native arm64 runners** (`ubuntu-24.04-arm`) instead of QEMU: each
  architecture builds on its own CPU, then `imagetools` joins them into one
  multi-arch tag.
- **Trivy** fails the build on HIGH or CRITICAL CVEs that have a fix. The
  demo app moved from `alpine:latest` to distroless for that reason: no
  shell, no package manager, nothing to patch.
- **cosign keyless**: GitHub Actions gets a short-lived certificate from
  Sigstore for its workflow identity and signs the image digest. No private
  key exists, so none can leak.
- **SBOM** (SPDX, Syft) attached to the GitHub release and attested on the
  image: `cosign verify-attestation --type spdxjson ...`.
- **Kyverno** (installed by Argo CD) checks this project's images in `neuroops`,
  `neuroops-staging`, `neuroops-system` and `dora`, and refuses those not signed by `release.yml`
  (GHCR) or `ci-cd.yml` on `main` (ECR). Policy:
  `argocd/platform/policies/verify-images.yaml`.

Check the policy on the cluster:

```bash
# v0.9.1 was pushed but never signed (Trivy stopped the release): refused
kubectl run unsigned -n neuroops --image=ghcr.io/samybaouche/neuroops:0.9.1
```

## DORA metrics

`cmd/dora-exporter` reads the completed `ci-cd.yml` runs on `main` from the
GitHub API every 10 minutes and serves Prometheus metrics for 7 and 30 days.
Grafana dashboard: **NeuroOps / DORA metrics**.

| Metric | Definition here |
| --- | --- |
| Deployment frequency | Successful runs per day (each one ships to the cluster through Argo CD) |
| Lead time for changes | Median time from the first commit of the pull request to the end of the deploy run |
| Change failure rate | Failed runs / (successful + failed runs) |
| Time to restore | Median time from the first failed run to the next successful one |

The dashboard also shows the workloads' MTTR measured by NeuroOps
(`neuroops_mttr_seconds`): pipeline restore time and service restore time
side by side.

Limits: a run that fails on a flaky test counts as a failed change; Argo CD
sync time (up to 3 minutes) is not in the lead time.
