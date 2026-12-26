#!/bin/sh
# Installs kubectl-neuroops on macOS or Linux, from the latest release, and checks its SHA-256.
#   curl -fsSL https://raw.githubusercontent.com/SamyBaouche/neuroops/main/scripts/install.sh | sh
# NEUROOPS_VERSION=v1.0.0 picks a version, NEUROOPS_BIN_DIR a folder (default: ~/.local/bin).
set -eu

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
  darwin | linux) ;;
  *) echo "Unsupported system: $os. On Windows, use scripts/install.ps1" >&2; exit 1 ;;
esac
arch=$(uname -m)
case "$arch" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "Unsupported processor: $arch" >&2; exit 1 ;;
esac

releases=https://github.com/SamyBaouche/neuroops/releases
if [ -n "${NEUROOPS_VERSION:-}" ]; then url="$releases/download/$NEUROOPS_VERSION"; else url="$releases/latest/download"; fi
dir=${NEUROOPS_BIN_DIR:-$HOME/.local/bin}
file="kubectl-neuroops_${os}_${arch}.tar.gz"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/$file" "$url/$file"
curl -fsSL -o "$tmp/checksums.txt" "$url/kubectl-neuroops_checksums.txt"

want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null; then got=$(sha256sum "$tmp/$file"); else got=$(shasum -a 256 "$tmp/$file"); fi
if [ -z "$want" ] || [ "$want" != "${got%% *}" ]; then
  echo "Wrong checksum for $file: nothing installed" >&2
  exit 1
fi

mkdir -p "$dir"
tar -xzf "$tmp/$file" -C "$tmp" kubectl-neuroops
install -m 0755 "$tmp/kubectl-neuroops" "$dir/kubectl-neuroops"
echo "Installed: $dir/kubectl-neuroops"
case ":$PATH:" in
  *":$dir:"*) echo "Try it: kubectl neuroops" ;;
  *)
    echo "Add it to your PATH, then try kubectl neuroops:"
    echo "  export PATH=\"$dir:\$PATH\""
    ;;
esac
