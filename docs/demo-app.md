# Demo app

The small Go API NeuroOps practices on, in [`examples/demo-app`](../examples/demo-app). It can fail on demand.

| Path | What it is for |
| --- | --- |
| `GET /` | normal traffic |
| `GET /health` | Kubernetes liveness: "should this pod be restarted?" |
| `GET /ready` | Kubernetes readiness: "can this pod take traffic?" |
| `GET /fail` | turns the pod unhealthy until Kubernetes restarts it |
| `GET /load` | uses CPU for about 5 seconds, to test autoscaling |
| `GET /metrics` | Prometheus metrics |

After `/fail`, `/` and `/ready` return 503 and `/health` returns 500. A restart clears that.

Kubernetes checks `/ready` every 1 second. One failure removes the pod from the Service. It checks `/health` every 5 seconds and restarts the container after 2 failures. The Horizontal Pod Autoscaler keeps at least 2 pods and scales to 5 when CPU stays above 50%. Each pod asks for `100m` CPU and is capped at `500m` (`100m` = 0.1 CPU).

## Load tests on a laptop

Minikube on a Mac (Apple Silicon, 4 CPU, 8 GB), in the first version of the project, before EKS and the operator.

100 k6 clients calling `GET /` through `minikube service`. The failure tests used 2 replicas. Those runs used a local image, before GitOps was wired up.

| Test | Requests | Errors | Availability | p99 |
| --- | ---: | ---: | ---: | ---: |
| 2 min, no failures | 2,006,660 | 0.00% | 100% | 31.9 ms |
| 6 min, readiness probe every 5 s | 4,423,709 | 3.56% | 96.44% | 46.1 ms |
| 6 min, readiness probe every 1 s, 10 failures | 2,677,076 | 2.22% | 97.78% | 84.4 ms |

The first row was about 16,700 requests/s (p50 4.25 ms, p95 14.6 ms). Later tests were slower, around 6–7k requests/s, because the laptop and the tunnel were busy after about an hour. That is not a code change.

On the last row, all 10 pods recovered by themselves. Time to Ready: average 19.1 s, min 11.8 s, p95 26.1 s.

I missed the 99.5% availability target on both failure runs. Checking readiness every 1 s instead of every 5 s cut the error rate from 3.56% to 2.22%. The pod starts returning 503 right away, but Kubernetes only stops sending traffic after the next readiness check.

Under CPU load the autoscaler went from 2 to 5 pods. Slack then got `NeuroOpsHPAAtMaxReplicas`, because 5 is the maximum. It also got `NeuroOpsPodRestarted` when a pod failed its liveness probe.

![Grafana dashboard: about 9.7k req/s on the hour, p99 4.95 ms, 5 pods, 5 restarts. The HPA line goes up to 5. This hour shows 0% 5xx. The error rates in the table are from the k6 runs, not from these tiles.](images/grafana-dashboard.png)

![Slack messages for a restarted pod and for the HPA sitting at 5 replicas.](images/slack-alerts.png)

![Alert rules in Grafana. They were not firing in this screenshot.](images/alert-rules.png)

![A JSON log in Loki, including a trace id.](images/loki-logs.png)

## Run it on Minikube

Leave the `minikube service` terminal open. On a Mac with the Docker driver, that tunnel is what k6 connects to.

```bash
minikube start --driver=docker --cpus=4 --memory=8192
minikube addons enable metrics-server

minikube image build -t neuroops:local examples/demo-app/
helm upgrade --install neuroops charts/demo-app -n neuroops --create-namespace \
  -f charts/demo-app/values-local.yaml

# monitoring stack through Argo CD (needs Argo CD on minikube)
kubectl apply -n argocd -f argocd/apps/kube-prometheus-stack.yaml -f argocd/apps/loki.yaml \
  -f argocd/apps/tempo.yaml -f argocd/apps/alloy.yaml

# no External Secrets on minikube: create the Slack Secret by hand
kubectl create secret generic slack-webhook -n neuroops \
  --from-literal=url=https://hooks.slack.com/services/XXX
helm upgrade neuroops charts/demo-app -n neuroops \
  -f charts/demo-app/values-local.yaml \
  --set tracing.enabled=true
```

`hpa.minReplicas`, Slack alerting, the readiness period, and `imagePullSecrets` already live in `charts/demo-app/values.yaml`. Do not pass them with `--set`. Keep `-f charts/demo-app/values-local.yaml` on these local commands or the pod will try to pull the ECR image instead of `neuroops:local`.

Pushing to `main` is the path that updates the cluster through Argo CD. These Helm commands are only for a fully local image.

```bash
# terminal 1, leave it open
minikube service neuroops-service -n neuroops --url

# terminal 2
k6 run -e BASE_URL="$URL" -e VUS=100 -e DURATION=2m examples/demo-app/loadtest/traffic.js
k6 run -e BASE_URL="$URL" -e VUS=100 -e DURATION=6m examples/demo-app/loadtest/traffic.js
INTERVAL=30 ./examples/demo-app/scripts/inject-failures.sh 10
k6 run -e BASE_URL="$URL" examples/demo-app/loadtest/autoscale.js
```

Grafana: `kubectl port-forward svc/neuroops-monitoring-grafana 3000:80 -n monitoring`, user `admin`. The password is in the secret `neuroops-monitoring-grafana`.

```bash
kubectl get secret neuroops-monitoring-grafana -n monitoring \
  -o jsonpath="{.data.admin-password}" | base64 -d; echo
```
