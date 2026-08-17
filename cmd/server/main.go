// gourl 短链接服务入口：解析配置 → 初始化 store → 注册路由 → 启动服务。
package main

import (
	"log"
	"net/http"
	"time"

	"gourl/internal/config"
	"gourl/internal/handler"
	"gourl/internal/shortener"
	"gourl/internal/store"
)

func main() {
	cfg := config.ParseFlags()

	st := store.NewMemoryStore()
	if err := st.LoadFromFile(cfg.DataPath); err != nil {
		// 数据文件损坏：记录日志并以空存储启动，不 panic
		log.Printf("warn: load %s: %v (starting with an empty store)", cfg.DataPath, err)
	}

	gen := shortener.NewGenerator(cfg.MinLen)
	// 重启后计数器从 0 开始，先推进到已持久化短码段之后，避免大量冲突重试
	gen.FastForward(st.MaxDecodedID(cfg.MinLen))

	h := handler.New(st, gen, cfg.BaseURL, cfg.DataPath, cfg.MaxCustomLen)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           h.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("gourl listening on %s (base-url=%s data=%s)", cfg.Addr, cfg.BaseURL, cfg.DataPath)
	log.Fatal(srv.ListenAndServe())
}
