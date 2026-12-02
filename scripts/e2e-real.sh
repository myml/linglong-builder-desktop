#!/usr/bin/env bash
# L4: nightly regression against the real ll-builder (may download base layers).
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
need ll-builder
if [ -z "${DISPLAY:-}" ]; then
	need Xvfb
fi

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

go build -tags debug -o "$TMP/app-debug" .
export E2E_APP_BIN="$TMP/app-debug"
export E2E_REAL_LL_BUILDER=1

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

go test -tags e2e ./e2e -run '^TestRealLlBuilder$' -count=1 -v -timeout 45m
