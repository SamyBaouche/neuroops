#!/usr/bin/env bash
# Measures the time to repair staging after a bad change reaches Git.
#
#   scripts/mttr.sh manual      # you diagnose and fix it alone. NeuroOps is muted
#   scripts/mttr.sh neuroops    # NeuroOps opens the pull request, you review and merge it
#   SCENARIO=bad-tag|bad-probe scripts/mttr.sh ...   (default: a surprise)
#
# A commit breaks charts/demo-app/values-staging.yaml on main, Argo CD deploys it,
# and the clock starts when the bad version is live. It stops when staging runs a
# good version again. A client in the cluster sends requests during the whole run.
# Both modes ask Argo CD to sync right away, so its polling delay is not measured.
# One line per run is added to docs/results/mttr-runs.csv.
#
# Do not merge anything else during a run: CI writes to the same file.
set -euo pipefail

MODE=${1:-}
[[ "$MODE" == manual || "$MODE" == neuroops ]] || { sed -n '4,6p' "$0"; exit 1; }
NS=neuroops-staging
APP=neuroops-api
FILE=charts/demo-app/values-staging.yaml
TIMEOUT=${TIMEOUT:-2700}
OUT="$(git rev-parse --show-toplevel)/docs/results/mttr-runs.csv"
MUTE=00-mttr-manual # policies are read in name order: this one wins

if [[ -z "${SCENARIO:-}" ]]; then
  if (( RANDOM % 2 )); then SCENARIO=bad-tag; else SCENARIO=bad-probe; fi
fi
[[ "$SCENARIO" == bad-tag || "$SCENARIO" == bad-probe ]] || { echo "SCENARIO: bad-tag or bad-probe"; exit 1; }

now() { date +%s; }
log() { printf '\n\033[1m[%s] %s\033[0m\n' "$(date +%H:%M:%S)" "$*"; }
field() { kubectl get deploy "$APP" -n "$NS" -o jsonpath="{.spec.template.spec.containers[0].$1}"; }
refresh() { kubectl annotate application demo-app-staging -n argocd argocd.argoproj.io/refresh=normal --overwrite >/dev/null; }
waiting() { # LABEL SINCE: one status line, and the timeout
  printf '\r  %s: %ss ' "$1" "$(( $(now) - $2 ))"
  (( $(now) - $2 < TIMEOUT )) || { echo; echo "Timeout. Check staging, then fix $FILE on main."; exit 1; }
  sleep 3
}

kubectl version --request-timeout=10s >/dev/null 2>&1 || {
  echo "Cluster unreachable. New network since make up? Run: make access"; exit 1; }
kubectl rollout status deploy/"$APP" -n "$NS" --timeout=10s >/dev/null 2>&1 || {
  echo "Staging must be healthy before a run: make gitops-status"; exit 1; }

work=$(mktemp -d)
cleanup() {
  rm -rf "$work"
  kubectl delete remediationpolicy "$MUTE" --ignore-not-found >/dev/null 2>&1 || true
  kubectl delete pod mttr-client -n "$NS" --ignore-not-found --wait=false >/dev/null 2>&1 || true
}
trap cleanup EXIT

git clone -q --depth 1 --branch main "$(git remote get-url origin)" "$work/repo"
git -C "$work/repo" config user.name "$(git config user.name)"
git -C "$work/repo" config user.email "$(git config user.email)"

good_tag=$(field image | sed 's/.*://')
if [[ "$SCENARIO" == bad-tag ]]; then
  bad="${good_tag%????}dead"; path=image
else
  bad=/healthz/ready; path=readinessProbe.httpGet.path
fi
[[ "$(field "$path")" != *"$bad" ]] || { echo "Staging already has the bad value"; exit 1; }

if [[ "$MODE" == manual ]]; then
  kubectl apply -f - >/dev/null <<YAML
apiVersion: remediation.neuroops.io/v1alpha1
kind: RemediationPolicy
metadata: { name: $MUTE }
spec:
  mode: dry-run
  namespaceSelector: { matchLabels: { kubernetes.io/metadata.name: $NS } }
  guardrails: { excludedNamespaces: [$NS] }
YAML
fi

log "1/4 A client sends 5 requests per second to staging"
kubectl delete pod mttr-client -n "$NS" --ignore-not-found >/dev/null
kubectl run mttr-client -n "$NS" --image=curlimages/curl:8.11.1 --restart=Never --command -- sh -c \
  "while true; do curl -s -o /dev/null -m 2 -w '%{http_code}\n' http://neuroops-service:8080/; sleep 0.2; done" >/dev/null
kubectl wait pod/mttr-client -n "$NS" --for=condition=Ready --timeout=90s >/dev/null

log "2/4 A bad change is pushed to main and deployed"
SCENARIO=$SCENARIO BAD=$bad python3 - "$work/repo/$FILE" <<'PY'
import os, re, sys
f = sys.argv[1]
s = open(f).read()
bad = os.environ["BAD"]
if os.environ["SCENARIO"] == "bad-tag":
    s, n = re.subn(r"(?m)^(  tag: ).*$", lambda m: m[1] + bad, s, count=1)
    assert n == 1, "image.tag not found"
elif re.search(r"(?m)^readinessProbe:", s):
    s, n = re.subn(r"(?ms)(^readinessProbe:.*?\n\s+path: )[^\n]*", lambda m: m[1] + bad, s, count=1)
    assert n == 1, "readinessProbe path not found"
else:
    s = s.rstrip("\n") + "\nreadinessProbe:\n  httpGet:\n    path: " + bad + "\n"
open(f, "w").write(s)
PY
git -C "$work/repo" commit -qam "chore(staging): update values [skip ci]"
git -C "$work/repo" push -q origin main
t=$(now); refresh
until [[ "$(field "$path")" == *"$bad" ]]; do waiting "waiting for Argo CD" "$t"; (( ($(now) - t) % 30 < 4 )) && refresh; done
start=$(now); echo

opened="" ; url=""
if [[ "$MODE" == neuroops ]]; then
  log "3/4 Staging is broken. Waiting for the pull request of NeuroOps"
  since=$(date -u -r "$start" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -d "@$start" +%Y-%m-%dT%H:%M:%SZ)
  while [[ -z "$url" ]]; do
    url=$(kubectl get events -n "$NS" --field-selector reason=NeuroOpsPullRequestOpened \
      -o jsonpath='{range .items[*]}{.lastTimestamp}{" "}{.message}{"\n"}{end}' 2>/dev/null \
      | awk -v s="$since" '$1 >= s' | grep -oE 'https://github.com/[^ :]+/pull/[0-9]+' | tail -1 || true)
    [[ -n "$url" ]] || waiting "broken" "$start"
  done
  opened=$(( $(now) - start )); echo
  log "Pull request opened after ${opened}s. Review it, then merge: $url"
else
  log "3/4 Staging is broken. Find why, and fix it on main (pull request or push)"
  echo "  Start with: kubectl get pods -n $NS     The file to fix: $FILE"
fi

fixed() { # the bad value is gone from main
  git -C "$work/repo" fetch -q origin main && ! git -C "$work/repo" show "origin/main:$FILE" | grep -qF "$bad"
}
until fixed; do waiting "broken" "$start"; done
merged=$(( $(now) - start )); echo

log "4/4 Fix merged after ${merged}s. Waiting for staging"
refresh
until [[ "$(field "$path")" != *"$bad" ]] && kubectl rollout status deploy/"$APP" -n "$NS" --timeout=5s >/dev/null 2>&1; do
  waiting "broken" "$start"; (( ($(now) - merged - start) % 30 < 4 )) && refresh
done
total=$(( $(now) - start )); echo

codes=$(kubectl logs mttr-client -n "$NS" --tail=-1)
sent=$(grep -c . <<<"$codes" || true); ok=$(grep -c '^200$' <<<"$codes" || true)
availability=$(awk -v o="$ok" -v s="$sent" 'BEGIN { printf "%.2f", s ? 100 * o / s : 0 }')

mkdir -p "$(dirname "$OUT")"
[[ -f "$OUT" ]] || echo "date,mode,scenario,pr_opened_s,merged_s,recovered_s,requests,availability_pct" > "$OUT"
echo "$(date -u +%Y-%m-%dT%H:%MZ),$MODE,$SCENARIO,$opened,$merged,$total,$sent,$availability" >> "$OUT"

log "Recovered in ${total}s ($MODE, $SCENARIO). Availability during the run: ${availability}% of $sent requests"
column -s, -t "$OUT"
