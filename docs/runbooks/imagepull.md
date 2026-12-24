# Runbook: ImagePullBackOff / ErrImagePull

**Signal**: pod `ImagePullBackOff`; NeuroOps event `[imagepull]`, usually a **diagnosis** (no automatic fix).

## 1. Confirm (2 min)
```bash
kubectl neuroops explain <workload>
kubectl describe pod -n <ns> <pod> | grep -A5 Events
```
The kubelet message says which case it is.

## 2. Mitigate by cause
| Message | Cause | Fix |
| --- | --- | --- |
| `not found` / `manifest unknown` | Tag missing or typo | Merge the NeuroOps PR if it found a close tag; otherwise fix the tag in Git |
| `unauthorized` / `403` | Registry credentials | EKS: node role ECR policy; GHCR: package must be public |
| `toomanyrequests` | Rate limit (Docker Hub) | Use `public.ecr.aws` or a pull-through cache |
| `i/o timeout` | Network | Check the S3/ECR endpoints and node egress |

## 3. Verify
New pod pulls and becomes `Ready`.

## 4. Follow-up
A tag that does not exist should never reach Git: CI writes tags only after a successful push.
