# 上游响应 Content-Encoding 解码

本文档说明中继出站请求对上游响应 `Content-Encoding` 的处理方式：在响应进入中继处理逻辑之前，把 net/http 没有自动解压的压缩响应体解码为明文。

## 背景

net/http 只会自动解压 **gzip**，且仅当 `Accept-Encoding: gzip` 是它自己添加的时候。以下情况响应体会保持压缩状态到达中继层：

- 上游返回了未协商的编码（例如只声明了 gzip，却返回 `Content-Encoding: zstd` 或 `br`）；
- 渠道 Header Override 显式设置了 `Accept-Encoding`，导致 net/http 关闭透明解压；
- 上游中间件无条件追加 `Content-Encoding`。

如果把这些响应原样转发，客户端会收到自己从未协商过的编码；对于会复制上游响应头的透传接口（音频、图片/视频代理、文件下载等），还会出现响应头与响应体不一致的问题。

## 实现

`service/http.go` 中的 `contentDecodingTransport` 包裹所有中继出站客户端使用的 `http.RoundTripper`，在 `RoundTrip` 返回后对响应体做解码：

- 支持解码：`gzip`、`deflate`（zlib）、`br`、`zstd`；
- 解码成功后：删除 `Content-Encoding` 与 `Content-Length`，`ContentLength` 置为 `-1`，并设置 `Uncompressed = true`，后续中继代码与客户端始终看到明文；
- 解码是流式的，不会整体缓冲响应体，SSE 流式响应同样适用。

## 不做解码的情况（原样透传）

| 情况 | 行为 |
| --- | --- |
| 无 `Content-Encoding` 或值为 `identity` | 不做任何改动 |
| 未知编码（如 `x-custom`） | 原样透传，保持头与体一致 |
| 多层编码（`gzip, br` 或重复的 `Content-Encoding` 头） | 原样透传，避免只解掉一层而产生损坏数据 |
| 无响应体（HEAD、204、304、`http.NoBody`） | 不做解码 |

空响应体（HTTP/2 下 `Content-Length: 0` 的响应体并不是 `http.NoBody`）在解码器初始化时读到 `io.EOF`，按「没有内容需要解码」处理：删除编码相关头并把 `ContentLength` 置为 0，不会让请求失败。

## 失败策略

解码器初始化失败（例如 `Content-Encoding: gzip` 但响应体不是合法 gzip，且不是空响应）时，会关闭响应体并返回错误，使请求以明确的错误失败，而不是把损坏数据继续转发给客户端。

## 生效范围

生效的客户端：

- `service.InitHttpClient()` 创建的默认中继客户端（含 `RelayTimeout` 两种分支）；
- `service.NewProxyHttpClient()` 创建的代理客户端（HTTP/HTTPS 代理、SOCKS5/SOCKS5H 代理）。

不在范围内：Ollama 管理接口等自行创建的 `http.Client`，它们只解析自身调用的响应，不参与上游响应的透传。

## 资源释放

解码后的响应体由 `decodedBody` 包装，`Close` 会同时释放解码器与原始响应体。`zstd.Decoder` 的 `Close()` 没有返回值（不满足 `io.Closer`），因此 `service/http.go` 额外按 `interface{ Close() }` 识别并释放，否则提前关闭响应体时其流式解码 goroutine 会泄漏。

## 依赖

`github.com/klauspost/compress`（zstd）由间接依赖调整为直接依赖；brotli 解码使用已有的 `github.com/andybalholm/brotli`。

## 相关代码与测试

- `service/http.go`：`decodeUpstreamContentEncoding`、`contentDecodingTransport`、`decodedBody`
- `service/http_client.go`：为默认客户端与代理客户端安装解码层；`ResetProxyClientCache` 改用 `client.CloseIdleConnections()`
- `service/http_content_encoding_test.go`：各编码解码、透传分支、空响应体、资源释放与 `RoundTrip` 集成测试
