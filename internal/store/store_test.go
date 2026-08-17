package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gourl/internal/model"
)

func newLink(code string) *model.Link {
	return &model.Link{
		Code:      code,
		LongURL:   "https://example.com/" + code,
		CreatedAt: time.Now(),
	}
}

func TestSaveAndGet(t *testing.T) {
	s := NewMemoryStore()
	if err := s.Save(newLink("abc123")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := s.Get("abc123")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Code != "abc123" || got.LongURL != "https://example.com/abc123" {
		t.Errorf("Get returned %+v", got)
	}
}

func TestSaveDuplicate(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Save(newLink("dup001"))
	if err := s.Save(newLink("dup001")); !errors.Is(err, ErrCodeExists) {
		t.Errorf("duplicate Save err = %v, want ErrCodeExists", err)
	}
}

func TestGetNotFound(t *testing.T) {
	s := NewMemoryStore()
	if _, err := s.Get("nope00"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get err = %v, want ErrNotFound", err)
	}
}

func TestIncrementVisit(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Save(newLink("vis001"))
	for i := 0; i < 3; i++ {
		if err := s.IncrementVisit("vis001"); err != nil {
			t.Fatalf("IncrementVisit: %v", err)
		}
	}
	got, _ := s.Get("vis001")
	if got.VisitCount != 3 {
		t.Errorf("VisitCount = %d, want 3", got.VisitCount)
	}
	if got.LastVisitedAt == nil {
		t.Error("LastVisitedAt should be set after visits")
	}
	if err := s.IncrementVisit("nope00"); !errors.Is(err, ErrNotFound) {
		t.Errorf("IncrementVisit err = %v, want ErrNotFound", err)
	}
}

func TestConcurrentReadWrite(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Save(newLink("shared"))

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// 并发写不同 key、读、计数，验证 -race 下无数据竞争
			_ = s.Save(newLink(fmt.Sprintf("code%03d", i)))
			_, _ = s.Get("shared")
			_ = s.IncrementVisit("shared")
		}(i)
	}
	wg.Wait()

	got, err := s.Get("shared")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.VisitCount != 100 {
		t.Errorf("VisitCount = %d, want 100", got.VisitCount)
	}
}

func TestPersistAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "links.json")

	s1 := NewMemoryStore()
	exp := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	link := newLink("keep01")
	link.ExpiresAt = &exp
	_ = s1.Save(link)
	_ = s1.Save(newLink("keep02"))
	_ = s1.IncrementVisit("keep01")
	if err := s1.Persist(path); err != nil {
		t.Fatalf("Persist: %v", err)
	}

	s2 := NewMemoryStore()
	if err := s2.LoadFromFile(path); err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	got, err := s2.Get("keep01")
	if err != nil {
		t.Fatalf("Get after reload: %v", err)
	}
	if got.VisitCount != 1 || got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) {
		t.Errorf("reloaded link mismatch: %+v", got)
	}
	if _, err := s2.Get("keep02"); err != nil {
		t.Errorf("keep02 missing after reload: %v", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	s := NewMemoryStore()
	if err := s.LoadFromFile(filepath.Join(t.TempDir(), "no-such.json")); err != nil {
		t.Errorf("LoadFromFile missing file err = %v, want nil", err)
	}
}

func TestLoadCorruptedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.json")
	if err := os.WriteFile(path, []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewMemoryStore()
	if err := s.LoadFromFile(path); err == nil {
		t.Error("LoadFromFile corrupted file should return an error")
	}
	// 不 panic 且存储仍为空可用
	if _, err := s.Get("any001"); !errors.Is(err, ErrNotFound) {
		t.Errorf("store should stay usable, Get err = %v", err)
	}
}

func TestMaxDecodedID(t *testing.T) {
	s := NewMemoryStore()
	_ = s.Save(newLink("000001"))
	_ = s.Save(newLink("00000A"))  // 10
	_ = s.Save(newLink("mybrand")) // 长度超过 minLen，不计入
	if got := s.MaxDecodedID(6); got != 10 {
		t.Errorf("MaxDecodedID = %d, want 10", got)
	}
}
