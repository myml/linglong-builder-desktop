#!/usr/bin/env bash
# L3: headless `-tags server` smoke test (HTTP Wails transport, no GTK).
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

need() {
	command -v "$1" >/dev/null 2>&1 || {
		echo "缺少依赖：$1" >&2
		exit 1
	}
}

need go
need npm

if [ ! -d frontend/node_modules ]; then
	(cd frontend && npm ci)
fi
(cd frontend && npm run build)

TMP=$(mktemp -d)
cleanup() {
	rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

go build -tags server -o "$TMP/app-server" .
export E2E_SERVER_BIN="$TMP/app-server"

go test -tags e2e ./e2e -run '^TestServerSmoke$' -count=1 -v
