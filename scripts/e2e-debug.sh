#!/usr/bin/env bash
# L1: debug-bridge contract test (HTTP + SSE, no browser).
# L2: Node + playwright-core UI smoke test against the same debug binary.
# Run from anywhere: scripts/e2e-debug.sh
# Set E2E_SKIP_CONTRACT=1 or E2E_SKIP_UI=1 to run only one layer.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"
ORIG_HOME="${HOME:-}"

need() {
	command -v "$1" >/dev/null 2>&1 || {
		echo "缺少依赖：$1" >&2
		exit 1
	}
}

need go
need npm
need curl
if [ -z "${DISPLAY:-}" ]; then
	need Xvfb
fi

if [ ! -d frontend/node_modules ]; then
	(cd frontend && npm ci)
elif [ ! -d frontend/node_modules/playwright-core ]; then
	(cd frontend && npm install --no-audit --no-fund)
fi
(cd frontend && npm run build)

TMP=$(mktemp -d)
XVFB_PID=""
APP_PID=""
cleanup() {
	set +e
	if [ -n "$APP_PID" ]; then
		kill "$APP_PID" 2>/dev/null
		wait "$APP_PID" 2>/dev/null
	fi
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

if [ "${E2E_SKIP_CONTRACT:-0}" != "1" ]; then
	go test -tags e2e ./e2e -run '^TestDebugBridge$' -count=1 -v
fi

if [ "${E2E_SKIP_UI:-0}" = "1" ]; then
	exit 0
fi

# L2: start the same debug binary for the Node/browser smoke test.
PORT=$(node -e 'const net=require("net");const s=net.createServer();s.listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})')
export FAKE_LL_LOG="$TMP/fake-ui.log"
: >"$FAKE_LL_LOG"
export PATH="$ROOT/e2e/fixtures:$PATH"
export GTK_A11Y=none
export NO_AT_BRIDGE=1
LLBUILDER_DEBUG_BRIDGE=1 LLBUILDER_DEBUG_BRIDGE_PORT="$PORT" "$E2E_APP_BIN" >"$TMP/app-ui.log" 2>&1 &
APP_PID=$!

for _ in $(seq 1 150); do
	if curl -fsS "http://127.0.0.1:$PORT/health" >/dev/null 2>&1; then
		break
	fi
	sleep 0.1
done
if ! curl -fsS "http://127.0.0.1:$PORT/health" >/dev/null 2>&1; then
	echo "UI 测试用应用未启动：" >&2
	cat "$TMP/app-ui.log" >&2
	exit 1
fi

CHROME_PATH="${CHROME_PATH:-}"
if [ -z "$CHROME_PATH" ]; then
	for candidate in \
		/usr/bin/google-chrome \
		/usr/bin/google-chrome-stable \
		/usr/bin/chromium \
		/usr/bin/chromium-browser \
		"$ORIG_HOME"/.agent-browser/browsers/*/chrome; do
		if [ -x "$candidate" ]; then
			CHROME_PATH="$candidate"
			break
		fi
	done
fi
if [ -z "$CHROME_PATH" ]; then
	echo "未找到 Chrome；请设置 CHROME_PATH 或执行 agent-browser install" >&2
	exit 1
fi

export CHROME_PATH
export ORIG_HOME
export E2E_URL="http://127.0.0.1:$PORT"
export E2E_PROJECT_ROOT="$HOME/linglong-projects"
export E2E_FAKE_LOG="$FAKE_LL_LOG"
export E2E_ARTIFACTS="$TMP/artifacts"
mkdir -p "$E2E_PROJECT_ROOT" "$E2E_ARTIFACTS"

if ! npm --prefix frontend run test:e2e; then
	echo "UI 测试输出（应用日志）：" >&2
	cat "$TMP/app-ui.log" >&2
	exit 1
fi
