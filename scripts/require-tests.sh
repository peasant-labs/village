#!/usr/bin/env bash
# Usage: go test -json ... | scripts/require-tests.sh [<group>]
# <group> is a key of scripts/gate-required-tests.yaml; without it the one
# group whose tests appear in the stream is chosen.
set -euo pipefail
dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
if [[ $# -gt 1 ]]; then
  echo "usage: require-tests.sh [<group of scripts/gate-required-tests.yaml>] < go-test.jsonl" >&2
  exit 2
fi
exec go run "$dir/require-tests.go" "$dir/gate-required-tests.yaml" "${1:-auto}"
