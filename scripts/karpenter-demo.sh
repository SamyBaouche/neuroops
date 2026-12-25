#!/usr/bin/env bash
# Karpenter demo: asks for more CPU than the cluster has, times the arrival of a
# Spot node, then removes the load and times its departure. Costs less than 0.01 USD.
set -euo pipefail

NS=karpenter-demo
TIMEOUT=${TIMEOUT:-600}

now() { date +%s; }
log() { printf '\n\033[1m[%s] %s\033[0m\n' "$(date +%H:%M:%S)" "$*"; }
nodes() { kubectl get nodes -l karpenter.sh/nodepool --no-headers 2>/dev/null | awk "$1" | wc -l | tr -d ' '; }
wait_until() { # LABEL START COMMAND...
  local label=$1 start=$2; shift 2
  until "$@"; do
    printf '\r  %s: %ss ' "$label" "$(( $(now) - start ))"
    (( $(now) - start < TIMEOUT )) || {
      echo; echo "Timeout. Karpenter logs:"; kubectl logs -n kube-system deploy/karpenter --tail=20; exit 1; }
    sleep 3
  done
  echo
}
ready() { (( $(nodes '$2 == "Ready"') >= 1 )); }
gone() { (( $(nodes '1') == 0 )); }

kubectl version --request-timeout=10s >/dev/null 2>&1 || {
  echo "Cluster unreachable. New network since make up? Run: make access"; exit 1; }
[[ "$(kubectl get nodepool spot-arm -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null)" == True ]] || {
  echo "Karpenter is not ready: make gitops-status, then kubectl describe nodepool,ec2nodeclass"; exit 1; }
gone || { echo "Karpenter already has nodes: kubectl get nodes -l karpenter.sh/nodepool"; exit 1; }
trap 'kubectl delete namespace $NS --ignore-not-found --wait=false >/dev/null' EXIT

log "1/3 Two pods that ask for 1.2 CPU each: the fixed nodes have no room"
kubectl create namespace "$NS" >/dev/null
kubectl apply -n "$NS" -f - >/dev/null <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata: { name: hungry }
spec:
  replicas: 2
  selector: { matchLabels: { app: hungry } }
  template:
    metadata: { labels: { app: hungry } }
    spec:
      terminationGracePeriodSeconds: 0
      # Never on the fixed nodes, so that the demo always needs a new one.
      nodeSelector: { karpenter.sh/nodepool: spot-arm }
      containers:
        - name: pause
          image: registry.k8s.io/pause:3.10
          resources: { requests: { cpu: 1200m, memory: 64Mi } }
YAML
start=$(now)
wait_until "waiting for a node" "$start" ready
up=$(( $(now) - start ))
kubectl rollout status -n "$NS" deploy/hungry --timeout=300s
pods=$(( $(now) - start ))
kubectl get nodes -L karpenter.sh/capacity-type,node.kubernetes.io/instance-type,karpenter.sh/nodepool

log "2/3 The load is over"
kubectl delete deployment hungry -n "$NS" >/dev/null
start=$(now)
wait_until "waiting for Karpenter to remove its nodes" "$start" gone
down=$(( $(now) - start ))

log "3/3 First node ready in ${up}s, all pods running in ${pods}s, nodes removed ${down}s after the load ended"
