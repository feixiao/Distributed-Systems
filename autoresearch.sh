#!/usr/bin/env bash
# Autoresearch harness: score the completeness of the Go distributed-systems
# and message-queue summary in docs/go-ecosystem.md.
#
# Emits:
#   METRIC coverage=<covered>/<total>   (primary; more is better)
#   METRIC words=<non-whitespace runes> (secondary)
#
# Deterministic: pure file read, no network, no clocks.
set -euo pipefail
cd "$(dirname "$0")"
exec env GOFLAGS=-mod=mod go -C harness run ./checker -doc ../docs/go-ecosystem.md
