# GoURL 短链接服务

将长链接映射为短码，访问 `短域名/短码` 时 302 重定向到原始长链接，并统计访问次数。纯 Go 标准库实现（Go 1.22+），内存存储 + JSON 文件持久化，无任何第三方依赖。

## 标准命令

```bash
go build ./...     # 编译
go run ./cmd/server   # 启动（默认监听 :8080，可用 -addr / -data / -base-url 等 flag 调整）
go test ./...      # 测试（建议加 -race）
go vet ./...       # 静态检查
```
