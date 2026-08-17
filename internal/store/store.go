// Package store 提供短链接记录的内存存储与 JSON 文件持久化。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gourl/internal/model"
	"gourl/internal/shortener"
)

var (
	// ErrCodeExists 表示写入的短码已被占用。
	ErrCodeExists = errors.New("store: code already exists")
	// ErrNotFound 表示短码不存在。
	ErrNotFound = errors.New("store: link not found")
)

// Store 定义短链接记录的读写契约。
type Store interface {
	Save(link *model.Link) error          // 写入；code 已存在时返回 ErrCodeExists
	Get(code string) (*model.Link, error) // 不存在返回 ErrNotFound
	IncrementVisit(code string) error     // 访问计数 +1 并更新 LastVisitedAt
	LoadFromFile(path string) error       // 启动时从 JSON 文件加载
	Persist(path string) error            // 全量快照写盘（临时文件 + rename）
}

// MemoryStore 基于 sync.RWMutex + map 的内存实现。
type MemoryStore struct {
	mu    sync.RWMutex
	links map[string]*model.Link
}

var _ Store = (*MemoryStore)(nil)

// NewMemoryStore 创建一个空的内存存储。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{links: make(map[string]*model.Link)}
}

// Save 写入新记录；调用方持有的 link 会被拷贝，之后互不影响。
func (s *MemoryStore) Save(link *model.Link) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.links[link.Code]; ok {
		return ErrCodeExists
	}
	cp := *link
	s.links[link.Code] = &cp
	return nil
}

// Get 返回记录副本，避免调用方读到并发修改中的字段。
func (s *MemoryStore) Get(code string) (*model.Link, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.links[code]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *l
	return &cp, nil
}

// IncrementVisit 将访问计数 +1 并更新最近访问时间。
func (s *MemoryStore) IncrementVisit(code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[code]
	if !ok {
		return ErrNotFound
	}
	l.VisitCount++
	now := time.Now()
	l.LastVisitedAt = &now
	return nil
}

// LoadFromFile 从 JSON 文件恢复数据；文件不存在视为空存储，文件损坏返回错误（不 panic）。
func (s *MemoryStore) LoadFromFile(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: read %s: %w", path, err)
	}
	var links []*model.Link
	if err := json.Unmarshal(data, &links); err != nil {
		return fmt.Errorf("store: decode %s: %w", path, err)
	}
	m := make(map[string]*model.Link, len(links))
	for _, l := range links {
		if l == nil || l.Code == "" {
			continue
		}
		// 逐字段拷贝，与 Save / Get 的拷贝语义保持一致，
		// 避免 map 直接持有反序列化产出的临时对象
		m[l.Code] = &model.Link{
			Code:          l.Code,
			LongURL:       l.LongURL,
			CreatedAt:     l.CreatedAt,
			ExpiresAt:     l.ExpiresAt,
			VisitCount:    l.VisitCount,
			LastVisitedAt: l.LastVisitedAt,
		}
	}
	s.mu.Lock()
	s.links = m
	s.mu.Unlock()
	return nil
}

// Persist 将全量记录序列化后写入临时文件，再原子 rename 覆盖正式文件。
func (s *MemoryStore) Persist(path string) error {
	s.mu.RLock()
	links := make([]*model.Link, 0, len(s.links))
	for _, l := range s.links {
		links = append(links, l)
	}
	s.mu.RUnlock()

	data, err := json.MarshalIndent(links, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode: %w", err)
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("store: mkdir %s: %w", dir, err)
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("store: write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("store: rename %s -> %s: %w", tmp, path, err)
	}
	return nil
}

// MaxDecodedID 返回已存短码中 base62 解码出的最大 ID。
//
// 只统计长度不超过 minLen 的短码：自动生成的短码在计数器达到 62^minLen 之前
// 都会被左填充到 minLen，而较长的短码几乎必然是自定义短码，其解码值没有
// 序列含义，若计入会让计数器跳到天文数字、生成的短码变长。
func (s *MemoryStore) MaxDecodedID(minLen int) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var max int64
	for code := range s.links {
		if len(code) > minLen {
			continue
		}
		if id, err := shortener.DecodeBase62(code); err == nil && id > max {
			max = id
		}
	}
	return max
}
