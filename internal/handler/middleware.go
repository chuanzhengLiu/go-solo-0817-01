package handler

import (
	"log"
	"net"
	"net/http"
	"time"

	"gourl/internal/model"
)

// statusWriter 包装 ResponseWriter 以捕获状态码。
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Logging 为每个请求输出一行访问日志：方法、路径、状态码、耗时、客户端 IP。
func Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		log.Printf("%s %s %d %s ip=%s", r.Method, r.URL.Path, sw.status, time.Since(start), clientIP(r))
	})
}

// Recovery 兜底 handler 中的 panic，返回统一 500 JSON。
func Recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic: %s %s: %v", r.Method, r.URL.Path, rec)
				writeError(w, &model.APIError{Code: "INTERNAL", Message: "internal server error", Status: http.StatusInternalServerError})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
