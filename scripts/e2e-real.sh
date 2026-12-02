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

# Always run under a private virtual screen unless explicitly opted out.
# A developer session usually has DISPLAY=:0; reusing it would pop test
# windows on the real desktop.
start_xvfb() {
	if [ "${E2E_USE_REAL_DISPLAY:-0}" = "1" ]; then
		if [ -z "${DISPLAY:-}" ]; then
			echo "E2E_USE_REAL_DISPLAY=1 但 DISPLAY 为空" >&2
			exit 1
		fi
		echo "使用现有 DISPLAY=$DISPLAY（E2E_USE_REAL_DISPLAY=1）"
		return
	fi
	need Xvfb
	local n=99
	while [ -e "/tmp/.X${n}-lock" ] || [ -e "/tmp/.X11-unix/X${n}" ]; do
		n=$((n + 1))
	done
	export DISPLAY=":$n"
	Xvfb "$DISPLAY" -screen 0 1280x1024x24 -nolisten tcp >"$TMP/xvfb.log" 2>&1 &
	XVFB_PID=$!
	for _ in $(seq 1 50); do
		if ! kill -0 "$XVFB_PID" 2>/dev/null; then
			echo "Xvfb 启动失败：" >&2
			cat "$TMP/xvfb.log" >&2
			exit 1
		fi
		if command -v xdpyinfo >/dev/null 2>&1; then
			if xdpyinfo -display "$DISPLAY" >/dev/null 2>&1; then
				echo "Xvfb DISPLAY=$DISPLAY"
				return
			fi
		else
			sleep 0.5
			echo "Xvfb DISPLAY=$DISPLAY"
			return
		fi
		sleep 0.1
	done
	echo "Xvfb 未就绪：$DISPLAY" >&2
	cat "$TMP/xvfb.log" >&2
	exit 1
}

need go
need npm
need ll-builder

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

start_xvfb

go test -tags e2e ./e2e -run '^TestRealLlBuilder$' -count=1 -v -timeout 45m
