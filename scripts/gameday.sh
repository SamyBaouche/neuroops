#!/usr/bin/env bash
# Chaos game day: injects the four failures NeuroOps handles into throwaway
# Deployments, then measures how long NeuroOps takes to detect each one.
#
#   scripts/gameday.sh                 # on the current cluster (EKS after make up)
#   KEEP=1 scripts/gameday.sh          # keep the namespace to look around
#
# Everything runs in the "gameday" namespace, outside Argo CD (self-heal would
# undo the injections) and under its own dry-run RemediationPolicy, so no
# pull request is opened on the real repository. Writes a Markdown report to
# docs/gameday/report-<date>.md.
set -euo pipefail

NS=${NS:-gameday}
TIMEOUT=${TIMEOUT:-300}
REPORT_DIR=${REPORT_DIR:-docs/gameday}
command -v kubectl >/dev/null || { echo "kubectl not found"; exit 1; }
kubectl version --request-timeout=10s >/dev/null 2>&1 || {
  echo "Cluster unreachable. New network since make up? Run: make access"; exit 1; }
# The demo image staging runs (pulled from ECR with the node role on EKS).
IMAGE=${IMAGE:-$(kubectl get deploy neuroops-api -n neuroops-staging \
  -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)}
BUSYBOX=public.ecr.aws/docker/library/busybox:1.37

[[ -n "$IMAGE" ]] || { echo "Set IMAGE=<demo image> (staging deployment not found)"; exit 1; }

now() { date +%s; }
log() { printf '\n\033[1m[%s] %s\033[0m\n' "$(date +%H:%M:%S)" "$*"; }

# --- setup -------------------------------------------------------------------
log "Setup: namespace $NS and a dry-run policy"
kubectl create namespace "$NS" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl label namespace "$NS" neuroops.io/gameday=true --overwrite >/dev/null
kubectl apply -f - >/dev/null <<YAML
apiVersion: remediation.neuroops.io/v1alpha1
kind: RemediationPolicy
metadata:
  name: gameday
spec:
  mode: dry-run
  namespaceSelector:
    matchLabels:
      neuroops.io/gameday: "true"
  remediators:
    oomKill: { enabled: true, increasePercent: 50, maxMemory: 1Gi }
    crashLoop: { enabled: true }
    imagePull: { enabled: true }
    rollout: { enabled: true }
YAML

# deploy NAME [extra env yaml]: a healthy demo Deployment, waited until Ready.
deploy() {
  local name=$1 env=${2:-}
  kubectl apply -n "$NS" -f - >/dev/null <<YAML
apiVersion: apps/v1
kind: Deployment
metadata:
  name: $name
spec:
  replicas: 1
  progressDeadlineSeconds: 45
  selector: { matchLabels: { app: $name } }
  template:
    metadata: { labels: { app: $name } }
    spec:
      containers:
        - name: app
          image: $IMAGE
          ports: [{ containerPort: 8080 }]
          env: [ { name: OTEL_SERVICE_NAME, value: $name } $env ]
          resources:
            requests: { cpu: 10m, memory: 32Mi }
            limits: { memory: 64Mi }
          readinessProbe:
            httpGet: { path: /ready, port: 8080 }
            periodSeconds: 2
YAML
  kubectl rollout status -n "$NS" deploy/"$name" --timeout=180s >/dev/null
}

# detect NAME START: seconds until NeuroOps writes an event on the Deployment.
detect() {
  local name=$1 start=$2 deadline=$(( $(now) + TIMEOUT ))
  while (( $(now) < deadline )); do
    if kubectl get events -n "$NS" --field-selector "involvedObject.name=$name" \
        -o jsonpath='{range .items[*]}{.reason}{"\n"}{end}' 2>/dev/null | grep -q '^NeuroOps'; then
      echo $(( $(now) - start ))
      return 0
    fi
    sleep 2
  done
  echo "timeout"
}

# summary NAME: the last NeuroOps message about the Deployment.
summary() {
  kubectl get events -n "$NS" --field-selector "involvedObject.name=$1" \
    -o jsonpath='{range .items[*]}{.reason}{"|"}{.message}{"\n"}{end}' 2>/dev/null \
    | grep '^NeuroOps' | grep -v '^NeuroOpsRecovered' | tail -1 | cut -d'|' -f2- | sed 's/|/\\|/g'
}

declare -a ROWS

record() { # scenario name start
  local ttd
  ttd=$(detect "$2" "$3")
  echo "  detected in: ${ttd}s"
  ROWS+=("| $1 | \`$2\` | ${ttd} | $(summary "$2") |")
}

# --- 1. OOMKill --------------------------------------------------------------
log "1/4 OOMKill: /oom allocates until the 64Mi limit"
deploy gd-oomkill ', { name: OOM_ENDPOINT_ENABLED, value: "true" }'
pod=$(kubectl get pod -n "$NS" -l app=gd-oomkill -o jsonpath='{.items[0].metadata.name}')
start=$(now)
kubectl get --raw "/api/v1/namespaces/$NS/pods/$pod:8080/proxy/oom" >/dev/null 2>&1 || true
record "OOMKill" gd-oomkill "$start"

# --- 2. CrashLoopBackOff -----------------------------------------------------
log "2/4 CrashLoopBackOff: a new version that exits at start"
deploy gd-crashloop
start=$(now)
kubectl patch deploy gd-crashloop -n "$NS" --type json -p "[
  {\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/image\",\"value\":\"$BUSYBOX\"},
  {\"op\":\"add\",\"path\":\"/spec/template/spec/containers/0/command\",\"value\":[\"sh\",\"-c\",\"echo boom; exit 1\"]}
]" >/dev/null
record "CrashLoopBackOff" gd-crashloop "$start"

# --- 3. ImagePullBackOff -----------------------------------------------------
log "3/4 ImagePullBackOff: a typo in the image tag"
deploy gd-imagepull
bad="${IMAGE%?}x"   # last character of the tag changed
start=$(now)
kubectl set image deploy/gd-imagepull -n "$NS" app="$bad" >/dev/null
record "ImagePullBackOff" gd-imagepull "$start"

# --- 4. Stuck rollout --------------------------------------------------------
log "4/4 Stuck rollout: a new version whose readiness probe never passes"
deploy gd-rollout
start=$(now)
kubectl patch deploy gd-rollout -n "$NS" --type json -p '[
  {"op":"replace","path":"/spec/template/spec/containers/0/readinessProbe/httpGet/path","value":"/does-not-exist"}
]' >/dev/null
record "Stuck rollout (ProgressDeadlineExceeded)" gd-rollout "$start"

# --- report ------------------------------------------------------------------
mkdir -p "$REPORT_DIR"
report="$REPORT_DIR/report-$(date +%Y-%m-%d).md"
{
  echo "# Game day $(date +%Y-%m-%d)"
  echo
  echo "Cluster: \`$(kubectl config current-context)\`, image \`${IMAGE##*/}\`, NeuroOps policy \`gameday\` (dry-run)."
  echo "Time to detect = from the injection to the first NeuroOps event on the Deployment (polled every 2 s)."
  echo "It includes the time Kubernetes itself needs to show the failure (restarts, back-off, progress deadline)."
  echo
  echo "| Failure | Deployment | Time to detect (s) | What NeuroOps proposed |"
  echo "| --- | --- | --- | --- |"
  printf '%s\n' "${ROWS[@]}"
  echo
  echo "Runbooks: [docs/runbooks](../runbooks/)."
} > "$report"
log "Report written to $report"
cat "$report"

if [[ -z "${KEEP:-}" ]]; then
  log "Cleanup"
  kubectl delete namespace "$NS" --wait=false >/dev/null
  kubectl delete remediationpolicy gameday >/dev/null
fi
