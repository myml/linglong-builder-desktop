#!/usr/bin/env bash
# L5: GTK file-dialog / GSettings schema regression under Xvfb + private DBus.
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
need xvfb-run
need dbus-run-session

if [ ! -d frontend/node_modules ]; then
	(cd frontend && npm ci)
fi
(cd frontend && npm run build)

TMP=$(mktemp -d)
cleanup() {
	rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

go build -tags debug -o "$TMP/app-debug" .
export E2E_APP_BIN="$TMP/app-debug"
export E2E_DIALOG=1

xvfb-run -a dbus-run-session -- go test -tags e2e ./e2e \
	-run '^TestChooseDirectoryDialog$' -count=1 -v -timeout 3m
