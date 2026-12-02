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
need curl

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

start_xvfb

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

# L2: browser smoke runs twice: plain desktop and Linglong-package mode.
# In Linglong mode LINGLONG_APPID is set, so the backend must use
# systemd-run -> host-run.sh instead of calling ll-builder directly.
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
export PATH="$ROOT/e2e/fixtures:$PATH"
export GTK_A11Y=none
export NO_AT_BRIDGE=1

run_ui_mode() {
	mode=$1
	port=$(node -e 'const net=require("net");const s=net.createServer();s.listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})')
	export E2E_MODE="$mode"
	export FAKE_LL_LOG="$TMP/fake-ui-$mode.log"
	export FAKE_SYSTEMD_LOG="$TMP/systemd-ui-$mode.log"
	export E2E_FAKE_LOG="$FAKE_LL_LOG"
	export E2E_SYSTEMD_LOG="$FAKE_SYSTEMD_LOG"
	mode_home="$TMP/home-ui-$mode"
	export E2E_PROJECT_ROOT="$mode_home/linglong-projects"
	export E2E_ARTIFACTS="$TMP/artifacts-$mode"
	: >"$FAKE_LL_LOG"
	: >"$FAKE_SYSTEMD_LOG"
	mkdir -p "$E2E_PROJECT_ROOT" "$mode_home/.config" "$mode_home/.local/share" "$mode_home/.cache" "$E2E_ARTIFACTS"

	applog="$TMP/app-ui-$mode.log"
	if [ "$mode" = "linglong" ]; then
		HOME="$mode_home" XDG_CONFIG_HOME="$mode_home/.config" XDG_DATA_HOME="$mode_home/.local/share" \
			XDG_CACHE_HOME="$mode_home/.cache" LINGLONG_APPID=cn.org.linyaps.builder.desktop \
			LLBUILDER_DEBUG_BRIDGE=1 LLBUILDER_DEBUG_BRIDGE_PORT="$port" \
			"$E2E_APP_BIN" >"$applog" 2>&1 &
	else
		HOME="$mode_home" XDG_CONFIG_HOME="$mode_home/.config" XDG_DATA_HOME="$mode_home/.local/share" \
			XDG_CACHE_HOME="$mode_home/.cache" LINGLONG_APPID= \
			LLBUILDER_DEBUG_BRIDGE=1 LLBUILDER_DEBUG_BRIDGE_PORT="$port" \
			"$E2E_APP_BIN" >"$applog" 2>&1 &
	fi
	APP_PID=$!

	for _ in $(seq 1 150); do
		if curl -fsS "http://127.0.0.1:$port/health" >/dev/null 2>&1; then
			break
		fi
		sleep 0.1
	done
	if ! curl -fsS "http://127.0.0.1:$port/health" >/dev/null 2>&1; then
		echo "UI 测试用应用未启动（$mode）：" >&2
		cat "$applog" >&2
		kill "$APP_PID" 2>/dev/null || true
		wait "$APP_PID" 2>/dev/null || true
		APP_PID=""
		return 1
	fi

	export E2E_URL="http://127.0.0.1:$port"
	if ! npm --prefix frontend run test:e2e; then
		echo "UI 测试输出（$mode，应用日志）：" >&2
		cat "$applog" >&2
		kill "$APP_PID" 2>/dev/null || true
		wait "$APP_PID" 2>/dev/null || true
		APP_PID=""
		return 1
	fi

	kill "$APP_PID" 2>/dev/null || true
	wait "$APP_PID" 2>/dev/null || true
	APP_PID=""
}

for mode in ${E2E_UI_MODES:-host linglong}; do
	run_ui_mode "$mode"
done
