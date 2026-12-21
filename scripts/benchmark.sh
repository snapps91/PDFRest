#!/usr/bin/env bash
set -euo pipefail

exec go run "$(dirname "$0")/benchmark/main.go"
