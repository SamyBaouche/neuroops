#!/usr/bin/env bash
# AI demo: breaks a readiness probe, a failure no rule can fix, then shows what
# the AI advisor found and what it proposes. About 2 minutes, less than 0.01 USD.
#
#   scripts/ai-demo.sh          # on the current cluster (EKS after make up)
#   KEEP=1 scripts/ai-demo.sh   # keep the namespace to look around
#
# Runs in its own namespace with a dry-run policy: no pull request is opened.
set -euo pipefail

NS=${NS:-ai-demo}
APP=shop-api
TIMEOUT=${TIMEOUT:-240}

now() { date +%s; }
log() { printf '\n\033[1m[%s] %s\033[0m\n' "$(date +%H:%M:%S)" "$*"; }
message() { # REASON: the last NeuroOps event message with this reason
  kubectl get events -n "$NS" --field-selector "involvedObject.name=$APP,reason=$1" \
    -o jsonpath='{range .items[*]}{.message}{"\n"}{end}' 2>/dev/null | tail -1
}
cleanup() {
  if [[ -z "${KEEP:-}" ]]; then
    kubectl delete namespace "$NS" --wait=false --ignore-not-found >/dev/null
    kubectl delete remediationpolicy ai-demo --ignore-not-found >/dev/null
  fi
}

kubectl version --request-timeout=10s >/dev/null 2>&1 || {
  echo "Cluster unreachable. New network since make up? Run: make access"; exit 1; }
[[ "$(kubectl get deploy -n neuroops-system -o yaml)" == *NEUROOPS_AI_PROVIDER* ]] || {
  echo "The AI advisor is not running yet. After merging the change, wait for Argo CD (about 3 min)."; exit 1; }
kubectl rollout status -n neuroops-system deploy/neuroops-operator --timeout=180s
IMAGE=${IMAGE:-$(kubectl get deploy neuroops-api -n neuroops-staging \
  -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)}
[[ -n "$IMAGE" ]] || { echo "Set IMAGE=<demo image> (staging deployment not found)"; exit 1; }
if kubectl get namespace "$NS" >/dev/null 2>&1; then
  echo "Namespace $NS exists (previous run). Wait, or: kubectl delete namespace $NS"; exit 1
fi
trap cleanup EXIT

log "1/3 A healthy app"
kubectl create namespace "$NS" >/dev/null
kubectl label namespace "$NS" neuroops.io/ai-demo=true >/dev/null
kubectl apply -f - >/dev/null <<YAML
apiVersion: remediation.neuroops.io/v1alpha1
kind: RemediationPolicy
metadata:
  name: ai-demo
spec:
  mode: dry-run
  namespaceSelector:
    matchLabels:
      neuroops.io/ai-demo: "true"
  remediators:
    rollout: { enabled: true }
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: $APP
  namespace: $NS
spec:
  replicas: 1
  progressDeadlineSeconds: 45
  selector: { matchLabels: { app: $APP } }
  template:
    metadata: { labels: { app: $APP } }
    spec:
      containers:
        - name: api
          image: $IMAGE
          ports: [{ containerPort: 8080 }]
          env: [{ name: OTEL_SERVICE_NAME, value: $APP }]
          resources:
            requests: { cpu: 10m, memory: 32Mi }
            limits: { memory: 64Mi }
          readinessProbe:
            httpGet: { path: /ready, port: 8080 }
            periodSeconds: 2
YAML
kubectl rollout status -n "$NS" "deploy/$APP" --timeout=180s

log "2/3 A bad change: the readiness probe now calls /healthz/ready, which does not exist"
start=$(now)
kubectl patch deploy "$APP" -n "$NS" --type json -p '[
  {"op":"replace","path":"/spec/template/spec/containers/0/readinessProbe/httpGet/path","value":"/healthz/ready"}
]' >/dev/null
echo "Waiting for NeuroOps (Kubernetes itself needs 45 s to call the rollout stuck)..."

while [[ -z "$(message NeuroOpsAdvice)" ]]; do
  if (( $(now) - start > TIMEOUT )); then
    echo "No AI answer after ${TIMEOUT}s. Operator logs:"
    kubectl logs -n neuroops-system deploy/neuroops-operator --tail=300 | grep -iE "advis|$NS|error" | tail -15 || true
    exit 1
  fi
  sleep 2
done
elapsed=$(( $(now) - start ))
sleep 3 # the decision event follows the advice

log "3/3 The answer, ${elapsed}s after the bad change"
printf '\n\033[1mDIAGNOSIS (AI)\033[0m\n'
message NeuroOpsAdvice | awk '{gsub(/ \|\| /, "\n  -> "); print}'
printf '\n\033[1mPROPOSED FIX\033[0m\n'
kubectl get events -n "$NS" --field-selector "involvedObject.name=$APP" --sort-by=.lastTimestamp \
  -o jsonpath='{range .items[*]}{.reason}{"\t"}{.message}{"\n"}{end}' \
  | grep '^NeuroOps' | grep -vE '^NeuroOps(Advice|Recovered)' | tail -1 | cut -f2- || true
printf '\nDry-run: nothing was changed. In pr mode this is a pull request, and a human merges it.\n'
