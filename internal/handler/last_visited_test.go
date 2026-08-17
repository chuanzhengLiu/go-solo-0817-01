package handler

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"gourl/internal/model"
	"gourl/internal/shortener"
	"gourl/internal/store"
)

// fetchStats 查询短码的访问统计。
func fetchStats(t *testing.T, srv *httptest.Server, code string) statsResponse {
	t.Helper()
	r, err := http.Get(srv.URL + "/api/v1/stats/" + code)
	if err != nil {
		t.Fatalf("GET /api/v1/stats/%s: %v", code, err)
	}
	if r.StatusCode != http.StatusOK {
		t.Fatalf("stats status = %d, want 200", r.StatusCode)
	}
	return decodeBody[statsResponse](t, r)
}

// restartServer 模拟进程重启：从 dataPath 重新加载数据，按 main 的启动
// 序列（LoadFromFile → FastForward → New）拉起一个全新的服务实例。
func restartServer(t *testing.T, dataPath string) *httptest.Server {
	t.Helper()
	st := store.NewMemoryStore()
	if err := st.LoadFromFile(dataPath); err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	gen := shortener.NewGenerator(6)
	gen.FastForward(st.MaxDecodedID(6))
	srv := httptest.NewServer(New(st, gen, "http://localhost:8080", dataPath, 16).Routes())
	t.Cleanup(srv.Close)
	return srv
}

// TestLastVisitedRecordedOnRedirect 跳转一次后，stats 应立即报告最近访问时间。
func TestLastVisitedRecordedOnRedirect(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := postShorten(t, srv, `{"url":"https://example.com/lv1"}`)
	created := decodeBody[shortenResponse](t, resp)

	r, err := noRedirectClient.Get(srv.URL + "/r/" + created.Code)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusFound {
		t.Fatalf("redirect status = %d, want 302", r.StatusCode)
	}

	stats := fetchStats(t, srv, created.Code)
	if stats.VisitCount != 1 {
		t.Errorf("visit_count = %d, want 1", stats.VisitCount)
	}
	if stats.LastVisitedAt == nil {
		t.Error("last_visited_at is nil after one redirect")
	}
}

// TestLastVisitedSurvivesStoreReload 存储层：Persist → LoadFromFile 往返后
// 最近访问时间必须保留。
func TestLastVisitedSurvivesStoreReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.json")

	s1 := store.NewMemoryStore()
	if err := s1.Save(&model.Link{Code: "lv0002", LongURL: "https://example.com/lv2"}); err != nil {
		t.Fatal(err)
	}
	if err := s1.IncrementVisit("lv0002"); err != nil {
		t.Fatal(err)
	}
	if err := s1.Persist(path); err != nil {
		t.Fatalf("Persist: %v", err)
	}

	s2 := store.NewMemoryStore()
	if err := s2.LoadFromFile(path); err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	got, err := s2.Get("lv0002")
	if err != nil {
		t.Fatalf("Get after reload: %v", err)
	}
	if got.VisitCount != 1 {
		t.Errorf("visit_count = %d after reload, want 1", got.VisitCount)
	}
	if got.LastVisitedAt == nil {
		t.Error("last_visited_at lost after Persist/LoadFromFile round trip")
	}
}

// TestLastVisitedSurvivesServiceRestart 服务级：跳转后重启进程，
// stats 仍应报告重启前的最近访问时间与访问次数。
func TestLastVisitedSurvivesServiceRestart(t *testing.T) {
	dataPath := filepath.Join(t.TempDir(), "links.json")

	st1 := store.NewMemoryStore()
	srv1 := httptest.NewServer(New(st1, shortener.NewGenerator(6), "http://localhost:8080", dataPath, 16).Routes())
	resp := postShorten(t, srv1, `{"url":"https://example.com/lv3"}`)
	created := decodeBody[shortenResponse](t, resp)

	r, err := noRedirectClient.Get(srv1.URL + "/r/" + created.Code)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusFound {
		t.Fatalf("redirect status = %d, want 302", r.StatusCode)
	}

	// 重启前：统计正常
	before := fetchStats(t, srv1, created.Code)
	if before.VisitCount != 1 || before.LastVisitedAt == nil {
		t.Fatalf("before restart: %+v, want visit_count=1 with last_visited_at", before)
	}
	srv1.Close()

	// 重启后：访问次数与最近访问时间都应从持久化数据中恢复
	srv2 := restartServer(t, dataPath)
	after := fetchStats(t, srv2, created.Code)
	if after.VisitCount != 1 {
		t.Errorf("visit_count = %d after restart, want 1", after.VisitCount)
	}
	if after.LastVisitedAt == nil {
		t.Error("last_visited_at is nil after service restart")
	}
}
