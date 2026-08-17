// Package model 定义短链接服务的核心数据结构与统一错误类型。
package model

import "time"

// Link 是一条短码到长链接的映射记录。
type Link struct {
	Code          string     `json:"code"`                      // 短码（唯一主键）
	LongURL       string     `json:"long_url"`                  // 原始长链接
	CreatedAt     time.Time  `json:"created_at"`                // 创建时间
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`      // 过期时间，nil 表示永不过期
	VisitCount    int64      `json:"visit_count"`               // 访问次数
	LastVisitedAt *time.Time `json:"last_visited_at,omitempty"` // 最近访问时间
}

// Expired 判断记录在 now 时刻是否已过期。
func (l *Link) Expired(now time.Time) bool {
	return l.ExpiresAt != nil && now.After(*l.ExpiresAt)
}

// APIError 是统一错误响应体，Status 不参与 JSON 序列化。
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"-"`
}

func (e *APIError) Error() string {
	return e.Code + ": " + e.Message
}
