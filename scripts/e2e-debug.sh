#!/usr/bin/env bash
# L1: debug-bridge contract test (HTTP + SSE, no browser).
# Run from anywhere: scripts/e2e-debug.sh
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
need curl
need Xvfb

if [ ! -d frontend/node_modules ]; then
	(cd frontend && npm ci)
fi
(cd frontend && npm run build)

TMP=$(mktemp -d)
XVFB_PID=""
cleanup() {
	set +e
	if [ -n "$XVFB_PID" ]; then
		kill "$XVFB_PID" 2>/dev/null
		wait "$XVFB_PID" 2>/dev/null
	fi
	rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

# Build before switching HOME so the Go build cache and npm cache stay warm.
go build -tags debug -o "$TMP/app-debug" .
export E2E_APP_BIN="$TMP/app-debug"

# Keep the test's Go build/module cache outside the throwaway HOME. Without
# GOMODCACHE the auto-selected Go 1.25 toolchain would be downloaded again.
export GOCACHE="${GOCACHE:-$(go env GOCACHE)}"
export GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"
export GOPATH="${GOPATH:-$(go env GOPATH)}"

if [ -z "${DISPLAY:-}" ]; then
	Xvfb :99 -screen 0 1280x1024x24 -nolisten tcp >"$TMP/xvfb.log" 2>&1 &
	XVFB_PID=$!
	export DISPLAY=:99
	sleep 0.5
	if ! kill -0 "$XVFB_PID" 2>/dev/null; then
		echo "Xvfb 启动失败：" >&2
		cat "$TMP/xvfb.log" >&2
		exit 1
	fi
fi

export HOME="$TMP/home"
export XDG_CONFIG_HOME="$TMP/home/.config"
export XDG_DATA_HOME="$TMP/home/.local/share"
export XDG_CACHE_HOME="$TMP/home/.cache"
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_CACHE_HOME"

go test -tags e2e ./e2e -run '^TestDebugBridge$' -count=1 -v
