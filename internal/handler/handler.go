// Package handler 提供短链接服务的 HTTP 接口。
package handler

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gourl/internal/model"
	"gourl/internal/shortener"
	"gourl/internal/store"
)

const maxURLLen = 2048

// genMaxRetry 是自动生成短码遇到冲突时的最大重试次数。
const genMaxRetry = 32

// Handler 聚合短链接服务的全部 HTTP handler 及其依赖。
type Handler struct {
	store        store.Store
	gen          *shortener.Generator
	baseURL      string
	dataPath     string
	maxCustomLen int
}

// New 创建 Handler。baseURL 用于拼接 short_url，dataPath 为持久化文件路径。
func New(st store.Store, gen *shortener.Generator, baseURL, dataPath string, maxCustomLen int) *Handler {
	return &Handler{
		store:        st,
		gen:          gen,
		baseURL:      strings.TrimRight(baseURL, "/"),
		dataPath:     dataPath,
		maxCustomLen: maxCustomLen,
	}
}

// Routes 注册路由并包裹日志 / Recovery 中间件。
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/shorten", h.shorten)
	mux.HandleFunc("GET /r/{code}", h.redirect)
	mux.HandleFunc("GET /api/v1/stats/{code}", h.stats)
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("/", h.notFound) // 兜底：未匹配路径统一返回 JSON 404
	return Logging(Recovery(mux))
}

type shortenRequest struct {
	URL        string `json:"url"`
	CustomCode string `json:"custom_code"`
	ExpireDays *int   `json:"expire_days"`
}

type shortenResponse struct {
	Code      string     `json:"code"`
	ShortURL  string     `json:"short_url"`
	LongURL   string     `json:"long_url"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type statsResponse struct {
	Code          string     `json:"code"`
	LongURL       string     `json:"long_url"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	VisitCount    int64      `json:"visit_count"`
	LastVisitedAt *time.Time `json:"last_visited_at,omitempty"`
}

// shorten 处理 POST /api/v1/shorten。
func (h *Handler) shorten(w http.ResponseWriter, r *http.Request) {
	var req shortenRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, &model.APIError{Code: "INVALID_URL", Message: "request body must be valid JSON", Status: http.StatusBadRequest})
		return
	}
	if apiErr := validateLongURL(req.URL); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if req.ExpireDays != nil && *req.ExpireDays <= 0 {
		writeError(w, &model.APIError{Code: "INVALID_URL", Message: "expire_days must be a positive integer", Status: http.StatusBadRequest})
		return
	}
	var expiresAt *time.Time
	if req.ExpireDays != nil {
		t := time.Now().Add(time.Duration(*req.ExpireDays) * 24 * time.Hour)
		expiresAt = &t
	}

	newLink := func(code string) *model.Link {
		return &model.Link{
			Code:      code,
			LongURL:   req.URL,
			CreatedAt: time.Now(),
			ExpiresAt: expiresAt,
		}
	}

	var code string
	if req.CustomCode != "" {
		if !validCode(req.CustomCode, h.maxCustomLen) {
			writeError(w, &model.APIError{Code: "INVALID_CODE", Message: "custom_code must match [0-9A-Za-z] with length 1-" + strconv.Itoa(h.maxCustomLen), Status: http.StatusBadRequest})
			return
		}
		code = req.CustomCode
		if err := h.store.Save(newLink(code)); err != nil {
			if errors.Is(err, store.ErrCodeExists) {
				writeError(w, &model.APIError{Code: "CODE_EXISTS", Message: "custom code is already taken", Status: http.StatusConflict})
				return
			}
			log.Printf("shorten: save %q: %v", code, err)
			writeError(w, errInternal())
			return
		}
	} else {
		saved := false
		for i := 0; i < genMaxRetry; i++ {
			code = h.gen.Next()
			err := h.store.Save(newLink(code))
			if err == nil {
				saved = true
				break
			}
			if !errors.Is(err, store.ErrCodeExists) {
				log.Printf("shorten: save %q: %v", code, err)
				writeError(w, errInternal())
				return
			}
			// 与既有短码冲突（例如重启后计数器回退），换下一个重试
		}
		if !saved {
			log.Printf("shorten: failed to generate a unique code after %d attempts", genMaxRetry)
			writeError(w, errInternal())
			return
		}
	}

	if err := h.store.Persist(h.dataPath); err != nil {
		log.Printf("shorten: persist %q: %v", code, err)
		writeError(w, errInternal())
		return
	}
	writeJSON(w, http.StatusCreated, shortenResponse{
		Code:      code,
		ShortURL:  h.baseURL + "/r/" + code,
		LongURL:   req.URL,
		ExpiresAt: expiresAt,
	})
}

// redirect 处理 GET /r/{code}：命中计数后 302 到长链接。
//
// 选用 302 而非 301：301 会被浏览器缓存，后续访问不再回源、统计失真；
// 302 每次都会经过本服务，计数准确。
func (h *Handler) redirect(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if !validCode(code, h.maxCustomLen) {
		writeError(w, &model.APIError{Code: "NOT_FOUND", Message: "short code not found", Status: http.StatusNotFound})
		return
	}
	link, err := h.store.Get(code)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, &model.APIError{Code: "NOT_FOUND", Message: "short code not found", Status: http.StatusNotFound})
			return
		}
		log.Printf("redirect: get %q: %v", code, err)
		writeError(w, errInternal())
		return
	}
	// 过期短码的跳转被 410 拒绝，不得计入统计也不得落盘——否则会留下
	// 幽灵计数，重启后依然查得到。因此先判过期，再计数与落盘。
	if link.Expired(time.Now()) {
		writeError(w, &model.APIError{Code: "EXPIRED", Message: "short code has expired", Status: http.StatusGone})
		return
	}
	if err := h.store.IncrementVisit(code); err != nil {
		log.Printf("redirect: increment %q: %v", code, err)
	}
	// 计数落盘失败不应阻断跳转，记录日志即可
	if err := h.store.Persist(h.dataPath); err != nil {
		log.Printf("redirect: persist %q: %v", code, err)
	}
	w.Header().Set("Location", link.LongURL)
	w.WriteHeader(http.StatusFound)
}

// stats 处理 GET /api/v1/stats/{code}；过期的短码仍可查看统计。
func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	link, err := h.store.Get(code)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, &model.APIError{Code: "NOT_FOUND", Message: "short code not found", Status: http.StatusNotFound})
			return
		}
		log.Printf("stats: get %q: %v", code, err)
		writeError(w, errInternal())
		return
	}
	writeJSON(w, http.StatusOK, statsResponse{
		Code:          link.Code,
		LongURL:       link.LongURL,
		CreatedAt:     link.CreatedAt,
		ExpiresAt:     link.ExpiresAt,
		VisitCount:    link.VisitCount,
		LastVisitedAt: link.LastVisitedAt,
	})
}

// healthz 处理 GET /healthz。
func (h *Handler) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// notFound 兜底未匹配路径，返回统一 JSON 错误。
func (h *Handler) notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, &model.APIError{Code: "NOT_FOUND", Message: "resource not found", Status: http.StatusNotFound})
}

// validateLongURL 校验长链接：仅接受 http/https，长度不超过 2048。
func validateLongURL(raw string) *model.APIError {
	bad := func(msg string) *model.APIError {
		return &model.APIError{Code: "INVALID_URL", Message: msg, Status: http.StatusBadRequest}
	}
	if raw == "" {
		return bad("url is required")
	}
	if len(raw) > maxURLLen {
		return bad("url exceeds 2048 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return bad("url is not a valid absolute URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return bad("only http:// and https:// URLs are accepted")
	}
	return nil
}

// validCode 校验短码字符集 [0-9A-Za-z] 与长度 1..maxLen。
func validCode(code string, maxLen int) bool {
	if len(code) == 0 || len(code) > maxLen {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !('0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z') {
			return false
		}
	}
	return true
}

func errInternal() *model.APIError {
	return &model.APIError{Code: "INTERNAL", Message: "internal server error", Status: http.StatusInternalServerError}
}

// writeJSON 以统一格式写出 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("writeJSON: %v", err)
	}
}

// writeError 按 {"code","message"} 约定写出错误响应并记录日志。
func writeError(w http.ResponseWriter, err *model.APIError) {
	writeJSON(w, err.Status, err)
}
