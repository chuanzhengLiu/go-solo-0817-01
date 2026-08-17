# GoURL 短链接服务

将长链接映射为短码，访问 `短域名/短码` 时 302 重定向到原始长链接，并统计访问次数。
纯 Go 标准库实现（Go 1.22+），内存存储 + JSON 文件持久化，无任何第三方依赖。

## 运行

```bash
go run ./cmd/server -addr :8080 -data ./data/links.json -base-url http://localhost:8080
```

配置项：

| flag | 默认值 | 说明 |
|---|---|---|
| `-addr` | `:8080` | HTTP 监听地址 |
| `-data` | `data/links.json` | JSON 持久化文件路径 |
| `-base-url` | `http://localhost:8080` | 拼接 `short_url` 的外部基础地址 |
| `-min-len` | `6` | 自动短码最小长度（不足左补 `0`） |
| `-max-custom-len` | `16` | 自定义短码最大长度 |

## 示例

```bash
# 生成短链接（支持 custom_code 与 expire_days 两个可选字段）
curl -X POST localhost:8080/api/v1/shorten \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/a/very/long/path"}'
# => {"code":"000001","short_url":"http://localhost:8080/r/000001","long_url":"..."}

# 302 跳转
curl -i localhost:8080/r/000001

# 访问统计
curl localhost:8080/api/v1/stats/000001

# 健康检查
curl localhost:8080/healthz
```

## 设计要点

- **302 而非 301**：301 会被浏览器缓存，后续访问不再回源、无法计数；302 每次都
  经过本服务，统计准确。这是用缓存效率换统计精度的有意取舍。
- **短码生成**：进程内原子自增 ID + base62 编码，不足 `-min-len` 用 `0` 左填充。
  重启时从持久化数据中恢复最大 ID（`FastForward`），避免与既有短码冲突；
  极小概率冲突时自动重试（最多 32 次）。
- **并发安全**：存储层所有读写经 `sync.RWMutex`，计数自增与快照在同一锁内，
  `go test -race ./...` 通过。
- **持久化**：每次写操作后全量快照：先写 `path + ".tmp"` 再 `os.Rename` 原子覆盖；
  启动时文件损坏则记录日志并以空存储启动，不 panic。每次跳转都同步落盘是
  教学项目的明确取舍，优化方向（批量/异步落盘）见需求文档第 14 节。
- **错误格式**：统一为 `{"code": "<错误码>", "message": "<说明>"}`，错误码包括
  `INVALID_URL` / `INVALID_CODE` / `NOT_FOUND` / `CODE_EXISTS` / `EXPIRED` / `INTERNAL`。
- **访问日志**：每个请求输出一行（方法、路径、状态码、耗时、客户端 IP）。

## 项目结构

```
cmd/server/main.go        # 入口：配置 → store → 路由 → 启动
internal/config/          # 配置与 flag 解析
internal/model/           # Link 记录、APIError
internal/shortener/       # base62 编解码、自增短码生成器
internal/store/           # Store 接口 + MemoryStore + JSON 持久化
internal/handler/         # shorten / redirect / stats / healthz 与中间件
```

依赖方向：`cmd` → `handler` → `store` / `shortener` / `model`，无反向依赖。

## 测试

```bash
go vet ./...
go test -race ./...
```
