# Contributing to NeuroOps

Thank you for your interest. You do not need an AWS account: everything below runs on a
laptop, for free.

**Best first contribution:** add a failure NeuroOps can detect. It is one Go file and
one test: [docs/write-a-remediator.md](docs/write-a-remediator.md). Tasks sized for a first pull
request have the label
[good first issue](https://github.com/SamyBaouche/neuroops/issues?q=is%3Aissue%20is%3Aopen%20label%3A%22good%20first%20issue%22).

## Set up

**In the browser or a container:** open the repository in GitHub Codespaces, or in VS Code
with *Dev Containers: Reopen in Container*. All the tools are installed for you.

**On your machine:** Go (the version in `go.mod`), Docker, `kubectl`, Helm,
[kind](https://kind.sigs.k8s.io/) and `make`. On Windows, use WSL2 or the dev container.

```bash
git clone https://github.com/SamyBaouche/neuroops && cd neuroops
make test        # unit tests and a local Kubernetes API. The first run downloads tools
```

## See it work on kind

```bash
make kind-up                                # local cluster + CRDs
make helm-kind                              # build the operator and install it
kubectl apply -f examples/oom-quickstart.yaml
kubectl get events -n oom-demo --field-selector reason=NeuroOpsRemediationPlanned -w
make kind-down                              # clean up
```

After a few seconds, an event says which memory limit NeuroOps would set, and why.

## Make a change

1. Comment on the issue so that nobody does the same work twice. For a new idea, open an
   issue first when it is more than a small fix.
2. Create a branch from `main`, and add a test that fails without your change.
3. Run the checks CI runs:

   ```bash
   make lint test
   make helm-lint       # when a chart changed
   ```

4. Open a pull request. Small ones are reviewed faster.

### Generated files

Do not edit these by hand: `config/crd/bases/`, `config/rbac/role.yaml`, `zz_generated.*` and
the CRDs in `charts/neuroops/crds/`. After a change to `api/` or to a `+kubebuilder` comment:

```bash
make manifests generate helm-sync
```

CI fails when they are out of date.

### Commit messages

[Conventional Commits](https://www.conventionalcommits.org/), in English:

```text
feat(remediator): diagnose pods that cannot be scheduled
fix(cli): show the pull request of a refused incident
docs: explain the memory cap
```

### Rules for the code

- **A remediator decides, it never acts.** No write to the cluster or to Git from `Detect` or `Plan`.
- **When in doubt, refuse** and say why. A missed fix is better than a wrong one.
- **The AI is never required.** Everything must work with `ai.enabled: false`.
- No new permission in RBAC without a sentence in the pull request that explains it.
- No secrets in the code, tests or logs. Use values that are obviously fake.

Using an AI assistant is fine. You are responsible for what you submit, so read it and test it.

## Where things are

| Path | Content |
| --- | --- |
| `pkg/remediators/` | One folder per failure |
| `internal/controller/` | The controllers, guardrails and reports |
| `pkg/ai/` | The optional AI advisor |
| `pkg/gitops/` | Pull requests |
| `cmd/kubectl-neuroops/`, `internal/cli/` | The kubectl plugin |
| `charts/neuroops/` | The operator's Helm chart |
| `terraform/`, `argocd/` | The AWS demo environment, not needed to contribute |

Decisions are explained in [docs/adr](docs/adr/README.md).

## Questions

Open an issue with the question template. For a security problem, read [SECURITY.md](SECURITY.md) and do not open a
public issue. By taking part, you agree to follow the [code of conduct](CODE_OF_CONDUCT.md). Contributions are under the
[Apache 2.0 license](LICENSE).
