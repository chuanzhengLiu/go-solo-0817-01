package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gourl/internal/model"
	"gourl/internal/shortener"
	"gourl/internal/store"
)

// noRedirectClient 不跟随 302，便于检查 Location 头。
var noRedirectClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func newTestServer(t *testing.T) (*httptest.Server, *store.MemoryStore) {
	t.Helper()
	st := store.NewMemoryStore()
	h := New(st, shortener.NewGenerator(6), "http://localhost:8080", filepath.Join(t.TempDir(), "links.json"), 16)
	srv := httptest.NewServer(h.Routes())
	t.Cleanup(srv.Close)
	return srv, st
}

func postShorten(t *testing.T, srv *httptest.Server, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(srv.URL+"/api/v1/shorten", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/v1/shorten: %v", err)
	}
	return resp
}

func decodeBody[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	defer resp.Body.Close()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return v
}

func TestShortenOK(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := postShorten(t, srv, `{"url":"https://example.com/a/very/long/path?foo=bar"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	body := decodeBody[shortenResponse](t, resp)
	if body.Code != "000001" {
		t.Errorf("code = %q, want %q", body.Code, "000001")
	}
	if body.ShortURL != "http://localhost:8080/r/000001" {
		t.Errorf("short_url = %q", body.ShortURL)
	}
	if body.LongURL != "https://example.com/a/very/long/path?foo=bar" {
		t.Errorf("long_url = %q", body.LongURL)
	}
	if body.ExpiresAt != nil {
		t.Errorf("expires_at should be omitted, got %v", body.ExpiresAt)
	}
}

func TestShortenInvalidURL(t *testing.T) {
	srv, _ := newTestServer(t)
	cases := []struct {
		name string
		body string
	}{
		{"ftp scheme", `{"url":"ftp://example.com/file"}`},
		{"no scheme", `{"url":"example.com/path"}`},
		{"empty url", `{"url":""}`},
		{"too long", `{"url":"https://example.com/` + strings.Repeat("a", 2048) + `"}`},
		{"bad json", `{not json`},
		{"bad expire_days", `{"url":"https://example.com","expire_days":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := postShorten(t, srv, tc.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			body := decodeBody[model.APIError](t, resp)
			if body.Code != "INVALID_URL" {
				t.Errorf("error code = %q, want INVALID_URL", body.Code)
			}
		})
	}
}

func TestShortenCustomCode(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := postShorten(t, srv, `{"url":"https://example.com/brand","custom_code":"mybrand","expire_days":30}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	body := decodeBody[shortenResponse](t, resp)
	if body.Code != "mybrand" || body.ExpiresAt == nil {
		t.Errorf("unexpected response: %+v", body)
	}

	// 重复提交同一自定义码 → 409 CODE_EXISTS
	resp = postShorten(t, srv, `{"url":"https://example.com/other","custom_code":"mybrand"}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409", resp.StatusCode)
	}
	errBody := decodeBody[model.APIError](t, resp)
	if errBody.Code != "CODE_EXISTS" {
		t.Errorf("error code = %q, want CODE_EXISTS", errBody.Code)
	}
}

func TestShortenInvalidCustomCode(t *testing.T) {
	srv, _ := newTestServer(t)
	cases := []string{
		`{"url":"https://example.com","custom_code":"bad-code"}`,
		`{"url":"https://example.com","custom_code":"bad_code"}`,
		`{"url":"https://example.com","custom_code":"` + strings.Repeat("a", 17) + `"}`,
	}
	for _, body := range cases {
		resp := postShorten(t, srv, body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (%s)", resp.StatusCode, body)
		}
		errBody := decodeBody[model.APIError](t, resp)
		if errBody.Code != "INVALID_CODE" {
			t.Errorf("error code = %q, want INVALID_CODE", errBody.Code)
		}
	}
}

func TestRedirectAndStats(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := postShorten(t, srv, `{"url":"https://example.com/landing"}`)
	created := decodeBody[shortenResponse](t, resp)

	// 跳转两次
	for i := 0; i < 2; i++ {
		r, err := noRedirectClient.Get(srv.URL + "/r/" + created.Code)
		if err != nil {
			t.Fatalf("GET /r/%s: %v", created.Code, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusFound {
			t.Fatalf("redirect status = %d, want 302", r.StatusCode)
		}
		if loc := r.Header.Get("Location"); loc != "https://example.com/landing" {
			t.Errorf("Location = %q", loc)
		}
	}

	// 统计接口字段完整，计数为 2
	r, err := http.Get(srv.URL + "/api/v1/stats/" + created.Code)
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusOK {
		t.Fatalf("stats status = %d, want 200", r.StatusCode)
	}
	stats := decodeBody[statsResponse](t, r)
	if stats.Code != created.Code || stats.LongURL != "https://example.com/landing" {
		t.Errorf("stats mismatch: %+v", stats)
	}
	if stats.VisitCount != 2 {
		t.Errorf("visit_count = %d, want 2", stats.VisitCount)
	}
	if stats.CreatedAt.IsZero() || stats.LastVisitedAt == nil {
		t.Errorf("timestamps incomplete: %+v", stats)
	}
}

func TestRedirectNotFound(t *testing.T) {
	srv, _ := newTestServer(t)
	// 非法字符的短码同样按 404 处理（文档第 9.2 节）
	for _, path := range []string{"/r/nope00", "/r/bad-code"} {
		r, err := noRedirectClient.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, r.StatusCode)
		}
		body := decodeBody[model.APIError](t, r)
		if body.Code != "NOT_FOUND" {
			t.Errorf("GET %s error code = %q", path, body.Code)
		}
	}
	// 空码 /r/ 不匹配 "GET /r/{code}" 路由，走兜底 404
	r, err := noRedirectClient.Get(srv.URL + "/r/")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Errorf("GET /r/ status = %d, want 404", r.StatusCode)
	}
}

func TestRedirectExpired(t *testing.T) {
	srv, st := newTestServer(t)
	past := time.Now().Add(-time.Hour)
	if err := st.Save(&model.Link{Code: "exp001", LongURL: "https://example.com/old", CreatedAt: past, ExpiresAt: &past}); err != nil {
		t.Fatal(err)
	}
	r, err := noRedirectClient.Get(srv.URL + "/r/exp001")
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusGone {
		t.Fatalf("status = %d, want 410", r.StatusCode)
	}
	body := decodeBody[model.APIError](t, r)
	if body.Code != "EXPIRED" {
		t.Errorf("error code = %q, want EXPIRED", body.Code)
	}

	// 过期短码的统计仍可查看
	sr, err := http.Get(srv.URL + "/api/v1/stats/exp001")
	if err != nil {
		t.Fatal(err)
	}
	if sr.StatusCode != http.StatusOK {
		t.Fatalf("stats for expired code status = %d, want 200", sr.StatusCode)
	}
	sr.Body.Close()
}

func TestStatsNotFound(t *testing.T) {
	srv, _ := newTestServer(t)
	r, err := http.Get(srv.URL + "/api/v1/stats/nope00")
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", r.StatusCode)
	}
	body := decodeBody[model.APIError](t, r)
	if body.Code != "NOT_FOUND" {
		t.Errorf("error code = %q, want NOT_FOUND", body.Code)
	}
}

func TestHealthz(t *testing.T) {
	srv, _ := newTestServer(t)
	r, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", r.StatusCode)
	}
	body := decodeBody[map[string]string](t, r)
	if body["status"] != "ok" {
		t.Errorf("body = %v", body)
	}
}

func TestPersistenceAcrossRestart(t *testing.T) {
	// 同一个数据文件、两个 handler 实例，模拟进程重启
	dir := t.TempDir()
	dataPath := filepath.Join(dir, "links.json")

	st1 := store.NewMemoryStore()
	h1 := New(st1, shortener.NewGenerator(6), "http://localhost:8080", dataPath, 16)
	srv1 := httptest.NewServer(h1.Routes())
	resp := postShorten(t, srv1, `{"url":"https://example.com/persist"}`)
	created := decodeBody[shortenResponse](t, resp)
	srv1.Close()

	st2 := store.NewMemoryStore()
	if err := st2.LoadFromFile(dataPath); err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	gen2 := shortener.NewGenerator(6)
	gen2.FastForward(st2.MaxDecodedID(6))
	h2 := New(st2, gen2, "http://localhost:8080", dataPath, 16)
	srv2 := httptest.NewServer(h2.Routes())
	defer srv2.Close()

	// 重启后旧短码仍可跳转
	r, err := noRedirectClient.Get(srv2.URL + "/r/" + created.Code)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusFound || r.Header.Get("Location") != "https://example.com/persist" {
		t.Errorf("after restart: status = %d, Location = %q", r.StatusCode, r.Header.Get("Location"))
	}

	// 重启后新短码不与旧短码冲突
	resp2 := postShorten(t, srv2, `{"url":"https://example.com/new"}`)
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("shorten after restart status = %d, want 201", resp2.StatusCode)
	}
	created2 := decodeBody[shortenResponse](t, resp2)
	if created2.Code == created.Code {
		t.Errorf("code %q reused after restart", created2.Code)
	}
}
