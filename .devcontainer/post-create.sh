#!/usr/bin/env bash
# Tools that have no dev container feature, then a quick check.
set -euo pipefail
go install sigs.k8s.io/kind@latest
# Go toolchain from go.mod (the image may ship an older one).
go version
make --version | head -1
for tool in docker kubectl helm terraform aws gh kind; do
  printf '%-10s %s\n' "$tool" "$(command -v "$tool" >/dev/null && echo ok || echo MISSING)"
done
echo
echo "Ready. Try: make test   |   make kind-up   |   aws login && make up"
