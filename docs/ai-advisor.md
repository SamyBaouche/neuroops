# AI advisor

For each incident, NeuroOps can ask a language model for the root cause, the
evidence and the steps to fix it. It is off by default (`ai.enabled`).

## What it does

| Situation | Rule | AI |
| --- | --- | --- |
| Known failure with a fix (OOMKill, bad image) | Plans the fix | Adds the diagnosis to the pull request, Slack and `kubectl neuroops explain` |
| Known failure, no rule can fix it (probe, env variable) | Refuses | Diagnoses, and proposes a values change when it is confident (70% or more) |
| Missing Secret or ConfigMap | Reports it | Explains what to create |
| A guardrail refused the fix | Refuses | Explains only. It cannot go around the refusal |

An AI change is a pull request labelled `ai-proposed`. A human merges it.

## What the model receives

The container's state and settings, the difference with the previous revision,
the last warnings and the last 80 log lines. Before the request, the operator:

- never sends the value of variables named like a secret, or of Secret references;
- masks tokens, keys, passwords, URLs with credentials and email addresses;
- limits every field in size.

Masking is based on patterns, so it can miss an unusual format. For data that must
not leave the network, use the `ollama` provider.

## Why it is safe

1. **No access.** The model has no tools and no credentials. It returns text.
2. **Fixed schema.** An answer outside the expected JSON is discarded.
3. **Allowlist.** A change may only touch the image tag, resources and probes that
   the container already has, with a plain value. `image.tag` may only go back to a
   tag that already ran.
4. **Same guardrails** as the rules: memory cap, pull requests per hour, excluded namespaces.
5. **Logs are data.** The prompt says so, a recorded incident tests it
   (`prompt-injection`), and the allowlist holds even if the model is fooled.
6. **Budget.** One request per incident, a timeout, and a monthly cap in USD.
7. **Optional.** If the AI is off, slow, wrong or over budget, NeuroOps reports the
   incident as before.

## Run it

```yaml
# Helm values of charts/neuroops
ai:
  enabled: true
  provider: bedrock        # IAM role through EKS Pod Identity, see terraform/envs/demo/pod_identity.tf
  monthlyBudgetUSD: 1
```

## See it live

```bash
kubectl neuroops demo    # or make ai-demo: breaks an app, shows the diagnosis, applies the fix
```

## Check the quality

```bash
make eval    # recorded incidents, real model, report in docs/ai-eval.md
```

Latest result: 7/7 on Nova 2 Lite ([report](ai-eval.md)), after 5/6 with the first prompt. This is a
small set, written by us and used to improve the prompt: it catches regressions, it does not
measure accuracy in production. It checks the category, the changed setting and the confidence, not the wording of the steps.

The same evaluation runs on a local model, with no AWS account:

```bash
ollama pull qwen2.5:7b     # about 5 GB, once
make eval-ollama           # report in docs/ai-eval-ollama.md. Another model: OLLAMA_MODEL=...
```

Result with this model: 4/7 ([report](ai-eval-ollama.md)). It obeyed the prompt injection, and the memory cap is what
refuses its answer ([details](results.md#the-same-incidents-on-a-local-model)). With a small local model, keep the policy in
`dry-run`, or evaluate a larger one first.

Metrics: `neuroops_ai_requests_total`, `neuroops_ai_tokens_total`,
`neuroops_ai_cost_usd_total`, `neuroops_ai_duration_seconds`, `neuroops_ai_changes_total`.
They are on the NeuroOps operator dashboard in Grafana.

## Limits

- One request at a time: a slow answer delays the next incident by up to 30 seconds.
- The monthly budget is counted in memory and starts again when the operator restarts.
- Environment variables are explained, not changed: they are lists in Helm values.
