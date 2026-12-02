//go:build debug

// 调试桥：把桌面版（GTK）后端暴露给本机浏览器，便于无头/远程调试。
//
// 只在 `go build -tags debug` 时编译。它做三件事：
//  1. 提供前端静态资源（frontend/dist），浏览器打开后就是真实 UI；
//  2. 复用 Wails 的 HTTPTransport + MessageProcessor 处理 POST /wails/runtime，
//     因此浏览器里的点击会走真实的 Go 方法、真实的 GTK 对话框；
//  3. 处理 GET /wails/events（SSE），把后端事件（cmd:log、run:exit、ai:*）
//     转发给浏览器，前端用 window._wails.dispatchWailsEvent 接收。
//
// 仅监听 127.0.0.1，且只存在于 debug 构建，生产包（-tags production）不会包含。
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const debugBridgeDefaultPort = "9246"

type debugBridge struct {
	svc  *App
	dist fs.FS
	addr string
	port string

	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

// ServiceStartup 由 Wails 在桌面主循环启动后调用；此时绑定、窗口、GTK 都已就绪。
func (a *App) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	if err := startDebugBridge(a); err != nil {
		// 调试桥起不来不应该阻止桌面窗口启动。
		log.Printf("[debug-bridge] 启动失败（桌面功能不受影响）：%v", err)
	}
	return nil
}

func startDebugBridge(svc *App) error {
	if os.Getenv("LLBUILDER_DEBUG_BRIDGE") == "0" {
		log.Printf("[debug-bridge] LLBUILDER_DEBUG_BRIDGE=0，已禁用")
		return nil
	}

	port := os.Getenv("LLBUILDER_DEBUG_BRIDGE_PORT")
	if port == "" {
		port = debugBridgeDefaultPort
	}

	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		return fmt.Errorf("读取内嵌前端资源：%w", err)
	}

	addr := net.JoinHostPort("127.0.0.1", port)

	b := &debugBridge{
		svc:  svc,
		dist: dist,
		addr: addr,
		port: port,
		subs: make(map[chan []byte]struct{}),
	}
	// 复用 Wails 自带的 HTTPTransport：它负责 /wails/runtime 的 JSON 解析、
	// chunked body、错误格式和字符串/JSON 响应，和 WebView 内走的是同一套协议。
	transport := application.NewHTTPTransport(application.HTTPTransportWithLogger(slog.Default()))
	if err := transport.Start(context.Background(), application.NewMessageProcessor(slog.Default())); err != nil {
		return fmt.Errorf("启动 Wails HTTP transport：%w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("/wails/custom.js", b.handleCustomJS)
	mux.HandleFunc("/wails/events", b.handleEvents)
	mux.HandleFunc("/debug/emit", b.handleDebugEmit)
	mux.HandleFunc("/", b.serveAsset)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听 %s：%w", addr, err)
	}
	svc.setDebugEventSink(b.publishEvent)

	root := transport.Handler()(mux)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 浏览器同源校验：允许无 Origin（curl/测试客户端）以及本机页面；
			// 其它网页对运行时/调试端点的跨站调用一律拒绝。
			if (r.URL.Path == "/wails/runtime" || r.URL.Path == "/debug/emit") && !b.originAllowed(r.Header.Get("Origin")) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			root.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[debug-bridge] HTTP 服务退出：%v", err)
		}
	}()

	log.Printf("[debug-bridge] 浏览器调试端已启动：http://%s/ （仅监听 127.0.0.1，-tags debug 专用）", addr)
	return nil
}

// publishEvent 由 App.emit 调用，把事件广播给所有 SSE 订阅者。
func (b *debugBridge) publishEvent(ev *application.CustomEvent) {
	if ev == nil {
		return
	}
	payload := []byte(ev.ToJSON())
	if len(payload) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- payload:
		default:
			// 慢客户端：调试场景直接丢弃，避免阻塞后端事件循环。
		}
	}
}

func (b *debugBridge) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := make(chan []byte, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}()

	// 让 EventSource 断线后 1s 重连。
	_, _ = io.WriteString(w, "retry: 1000\n\n")
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if _, err := fmt.Fprintf(w, "data: %s\n\n", msg); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// handleDebugEmit 只用于验证事件通道：curl /debug/emit?name=debug:test&data=hi
// 会走 App.emit → SSE → 浏览器的 window._wails.dispatchWailsEvent。
// originAllowed 允许无 Origin 的本机客户端（curl/测试脚本），以及浏览器用
// 127.0.0.1 / localhost / [::1] 打开调试页时的同源请求；其它网页一律拒绝。
func (b *debugBridge) originAllowed(origin string) bool {
	if origin == "" {
		return true
	}
	return origin == "http://"+b.addr ||
		origin == "http://localhost:"+b.port ||
		origin == "http://[::1]:"+b.port
}

func (b *debugBridge) handleDebugEmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		name = "debug:test"
	}
	b.svc.emit(name, r.URL.Query().Get("data"))
	w.WriteHeader(http.StatusNoContent)
}

// handleCustomJS 提供 SSE 事件桥。前端 bundle 里的 runtime 已经把
// window._wails.dispatchWailsEvent 准备好，这里只需要把事件喂进去。
func (b *debugBridge) handleCustomJS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, debugEventsJS)
}

func (b *debugBridge) serveAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if rel == "" {
		rel = "index.html"
	}
	data, err := fs.ReadFile(b.dist, rel)
	if err != nil {
		// 无扩展名的路径按 SPA 路由回退到 index.html；缺失的静态资源仍返回 404。
		if path.Ext(rel) != "" {
			http.NotFound(w, r)
			return
		}
		rel = "index.html"
		data, err = fs.ReadFile(b.dist, rel)
		if err != nil {
			http.Error(w, "frontend/dist 未构建：先执行 npm run build", http.StatusNotFound)
			return
		}
	}

	if rel == "index.html" {
		data = injectDebugScript(data)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	} else if ct := mime.TypeByExtension(path.Ext(rel)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func injectDebugScript(html []byte) []byte {
	const tag = `<script src="/wails/custom.js"></script>`
	if bytes.Contains(html, []byte("/wails/custom.js")) {
		return html
	}
	idx := bytes.LastIndex(bytes.ToLower(html), []byte("</body>"))
	if idx < 0 {
		return append(html, []byte(tag)...)
	}
	out := make([]byte, 0, len(html)+len(tag))
	out = append(out, html[:idx]...)
	out = append(out, []byte(tag)...)
	out = append(out, html[idx:]...)
	return out
}

const debugEventsJS = `(function () {
  var pending = [];
  function dispatch(ev) {
    if (window._wails && typeof window._wails.dispatchWailsEvent === 'function') {
      window._wails.dispatchWailsEvent(ev);
    } else {
      pending.push(ev);
    }
  }
  var timer = setInterval(function () {
    if (window._wails && typeof window._wails.dispatchWailsEvent === 'function') {
      clearInterval(timer);
      pending.splice(0).forEach(dispatch);
    }
  }, 50);
  var es = new EventSource('/wails/events');
  es.onmessage = function (e) {
    try {
      dispatch(JSON.parse(e.data));
    } catch (err) {
      console.error('[debug-bridge] 无法解析事件：', err);
    }
  };
  es.onerror = function () {
    console.warn('[debug-bridge] 事件流断开，浏览器会自动重连');
  };
})();`
