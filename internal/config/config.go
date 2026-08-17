// Package config 提供服务启动配置与命令行 flag 解析。
package config

import (
	"flag"
	"strings"
)

// Config 汇总服务运行所需的全部配置项。
type Config struct {
	Addr         string // 监听地址，如 ":8080"
	DataPath     string // JSON 持久化文件路径
	BaseURL      string // 拼接 short_url 使用的外部基础地址
	MinLen       int    // 自动短码最小长度（不足左补 '0'）
	MaxCustomLen int    // 自定义短码最大长度
}

// ParseFlags 从命令行解析配置，附带默认值。
func ParseFlags() Config {
	cfg := Config{}
	flag.StringVar(&cfg.Addr, "addr", ":8080", "HTTP listen address")
	flag.StringVar(&cfg.DataPath, "data", "data/links.json", "path to the JSON data file")
	flag.StringVar(&cfg.BaseURL, "base-url", "http://localhost:8080", "external base URL used to build short links")
	flag.IntVar(&cfg.MinLen, "min-len", 6, "minimum length of auto-generated codes")
	flag.IntVar(&cfg.MaxCustomLen, "max-custom-len", 16, "maximum length of custom codes")
	flag.Parse()
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.MinLen < 1 {
		cfg.MinLen = 1
	}
	if cfg.MaxCustomLen < 1 {
		cfg.MaxCustomLen = 1
	}
	return cfg
}
