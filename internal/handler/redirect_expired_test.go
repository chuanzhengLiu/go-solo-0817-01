package handler

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"gourl/internal/model"
	"gourl/internal/shortener"
	"gourl/internal/store"
)

// newTestServerWithData 与 newTestServer 相同，但显式返回持久化文件路径，
// 便于校验落盘内容。
func newTestServerWithData(t *testing.T) (*httptest.Server, *store.MemoryStore, string) {
	t.Helper()
	st := store.NewMemoryStore()
	dataPath := filepath.Join(t.TempDir(), "data", "links.json")
	h := New(st, shortener.NewGenerator(6), "http://localhost:8080", dataPath, 16)
	srv := httptest.NewServer(h.Routes())
	t.Cleanup(srv.Close)
	return srv, st, dataPath
}

func saveExpiredLink(t *testing.T, st *store.MemoryStore, code string) {
	t.Helper()
	past := time.Now().Add(-time.Hour)
	link := &model.Link{
		Code:      code,
		LongURL:   "https://example.com/old/" + code,
		CreatedAt: past,
		ExpiresAt: &past,
	}
	if err := st.Save(link); err != nil {
		t.Fatalf("seed expired link: %v", err)
	}
}

// TestRedirectExpiredNotCounted 过期短码的跳转被 410 拒绝后，
// 不应产生任何访问统计：visit_count 保持 0，last_visited_at 保持为空。
func TestRedirectExpiredNotCounted(t *testing.T) {
	srv, st := newTestServer(t)
	saveExpiredLink(t, st, "exp001")

	// 连续访问两次过期短码，均应为 410
	for i := 0; i < 2; i++ {
		r, err := noRedirectClient.Get(srv.URL + "/r/exp001")
		if err != nil {
			t.Fatalf("GET /r/exp001: %v", err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusGone {
			t.Fatalf("redirect status = %d, want 410", r.StatusCode)
		}
	}

	// 被拒绝的访问不得计入统计
	r, err := http.Get(srv.URL + "/api/v1/stats/exp001")
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusOK {
		t.Fatalf("stats status = %d, want 200", r.StatusCode)
	}
	stats := decodeBody[statsResponse](t, r)
	if stats.VisitCount != 0 {
		t.Errorf("visit_count = %d, want 0 (expired redirects must not be counted)", stats.VisitCount)
	}
	if stats.LastVisitedAt != nil {
		t.Errorf("last_visited_at = %v, want nil (expired redirects must not be counted)", *stats.LastVisitedAt)
	}
}

// TestRedirectExpiredNotPersisted 过期短码被拒绝的访问不仅不能计入内存统计，
// 也不能写入持久化文件（否则幽灵计数在重启后仍然存在）。
func TestRedirectExpiredNotPersisted(t *testing.T) {
	srv, st, dataPath := newTestServerWithData(t)
	saveExpiredLink(t, st, "exp001")

	// 一条正常短链，跳转一次，确保持久化文件已生成且正常计数不受干扰
	resp := postShorten(t, srv, `{"url":"https://example.com/live"}`)
	live := decodeBody[shortenResponse](t, resp)
	r, err := noRedirectClient.Get(srv.URL + "/r/" + live.Code)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusFound {
		t.Fatalf("live redirect status = %d, want 302", r.StatusCode)
	}

	// 访问过期短码 → 410
	r, err = noRedirectClient.Get(srv.URL + "/r/exp001")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusGone {
		t.Fatalf("expired redirect status = %d, want 410", r.StatusCode)
	}

	// 模拟重启：从持久化文件恢复数据，校验落盘的计数
	reloaded := store.NewMemoryStore()
	if err := reloaded.LoadFromFile(dataPath); err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	exp, err := reloaded.Get("exp001")
	if err != nil {
		t.Fatalf("reloaded expired link missing: %v", err)
	}
	if exp.VisitCount != 0 {
		t.Errorf("persisted visit_count = %d, want 0 (rejected redirect must not be persisted)", exp.VisitCount)
	}
	if exp.LastVisitedAt != nil {
		t.Errorf("persisted last_visited_at = %v, want nil", *exp.LastVisitedAt)
	}
	lv, err := reloaded.Get(live.Code)
	if err != nil {
		t.Fatalf("reloaded live link missing: %v", err)
	}
	if lv.VisitCount != 1 {
		t.Errorf("live link persisted visit_count = %d, want 1", lv.VisitCount)
	}
}
