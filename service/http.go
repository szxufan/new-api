package service

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
)

func CloseResponseBodyGracefully(httpResponse *http.Response) {
	if httpResponse == nil || httpResponse.Body == nil {
		return
	}
	err := httpResponse.Body.Close()
	if err != nil {
		common.SysError("failed to close response body: " + err.Error())
	}
}

// ShouldCopyUpstreamHeader checks whether a given upstream response header
// should be copied to the client response. It returns false for Content-Length
// (managed separately), X-Oneapi-Request-Id (to preserve the local instance
// ID), and X-Served-By (controlled separately by the API key setting). When
// the upstream header is X-Oneapi-Request-Id, the value is captured into the
// Gin context for later logging.
func ShouldCopyUpstreamHeader(c *gin.Context, k string, v []string) bool {
	if strings.EqualFold(k, "Content-Length") {
		return false
	}
	if strings.EqualFold(k, common.UpstreamServedByHeader) {
		return false
	}
	if strings.EqualFold(k, common.RequestIdKey) {
		if c != nil && len(v) > 0 {
			c.Set(common.UpstreamRequestIdKey, v[0])
		}
		return false
	}
	return true
}

func IOCopyBytesGracefully(c *gin.Context, src *http.Response, data []byte) {
	if c.Writer == nil {
		return
	}

	body := io.NopCloser(bytes.NewBuffer(data))

	// We shouldn't set the header before we parse the response body, because the parse part may fail.
	// And then we will have to send an error response, but in this case, the header has already been set.
	// So the httpClient will be confused by the response.
	// For example, Postman will report error, and we cannot check the response at all.
	if src != nil {
		for k, v := range src.Header {
			if !ShouldCopyUpstreamHeader(c, k, v) {
				continue
			}
			c.Writer.Header().Set(k, v[0])
		}
	}

	// set Content-Length header manually BEFORE calling WriteHeader
	c.Writer.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))

	// Write header with status code (this sends the headers)
	if src != nil {
		c.Writer.WriteHeader(src.StatusCode)
	} else {
		c.Writer.WriteHeader(http.StatusOK)
	}

	_, err := io.Copy(c.Writer, body)
	if err != nil {
		logger.LogError(c, fmt.Sprintf("failed to copy response body: %s", err.Error()))
	}
	c.Writer.Flush()
}

// decodedBody wraps a decoded (decompressed) response body reader and makes
// sure Close releases both the decoder and the original response body.
type decodedBody struct {
	io.Reader
	origin io.Closer
}

func (b *decodedBody) Close() error {
	decodedErr := closeIfCloser(b.Reader)
	originErr := b.origin.Close()
	if decodedErr != nil {
		return decodedErr
	}
	return originErr
}

// closeIfCloser releases r when it exposes a Close method. io.Closer is
// preferred, but some decoders (e.g. zstd.Decoder) only provide a Close method
// without a return value; skipping them would leak the decoder's internal
// goroutine when the response body is closed before it is fully drained.
func closeIfCloser(r io.Reader) error {
	if c, ok := r.(io.Closer); ok {
		return c.Close()
	}
	if c, ok := r.(interface{ Close() }); ok {
		c.Close()
	}
	return nil
}

// decodeUpstreamContentEncoding decodes an upstream response body that
// net/http did not transparently decompress, and strips Content-Encoding /
// Content-Length from the response headers, so relay handlers and raw
// passthrough endpoints (audio, video/image proxy, header-copying relays)
// always see plain bytes.
//
// net/http only decodes gzip, and only when it added "Accept-Encoding: gzip"
// itself. Every other case reaches us compressed: upstreams that answer with
// an encoding that was never offered (e.g. zstd while we asked for gzip),
// or gzip responses to requests carrying an explicit Accept-Encoding (channel
// header override). Forwarding those verbatim hands clients a Content-Encoding
// they never negotiated.
//
// Encodings we cannot decode (unknown or layered "a, b") are left untouched,
// keeping header and body consistent for a capable client.
func decodeUpstreamContentEncoding(resp *http.Response) error {
	if resp == nil || resp.Body == nil || resp.Body == http.NoBody {
		return nil
	}
	// Content-Encoding may span multiple header lines (stacked proxies); joining
	// them makes sure we never decode just the first layer of a layered body.
	encoding := strings.TrimSpace(strings.ToLower(strings.Join(resp.Header.Values("Content-Encoding"), ",")))
	if encoding == "" || encoding == "identity" {
		return nil
	}
	if strings.Contains(encoding, ",") {
		return nil
	}

	var decoded io.Reader
	var err error
	switch encoding {
	case "gzip":
		decoded, err = gzip.NewReader(resp.Body)
	case "deflate":
		decoded, err = zlib.NewReader(resp.Body)
	case "br":
		decoded = brotli.NewReader(resp.Body)
	case "zstd":
		var dec *zstd.Decoder
		dec, err = zstd.NewReader(resp.Body)
		if err == nil {
			decoded = dec
		}
	default:
		return nil
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			// 解码器初始化即读到 EOF：响应体为空，没有内容需要解码。只把有
			// 编码的头归一化，避免把空响应变成请求失败；HTTP/2 下
			// Content-Length: 0 的响应体并不是 http.NoBody，会走到这里。
			resp.Header.Del("Content-Encoding")
			resp.Header.Del("Content-Length")
			resp.ContentLength = 0
			return nil
		}
		return fmt.Errorf("decode %s response body failed: %w", encoding, err)
	}

	resp.Body = &decodedBody{Reader: decoded, origin: resp.Body}
	resp.Header.Del("Content-Encoding")
	resp.Header.Del("Content-Length")
	resp.ContentLength = -1
	resp.Uncompressed = true
	return nil
}

// contentDecodingTransport wraps an http.RoundTripper and decodes response
// bodies whose Content-Encoding net/http did not handle itself (see
// decodeUpstreamContentEncoding). Installed on every outbound relay client so
// the fix covers all relay and passthrough paths at once.
type contentDecodingTransport struct {
	base http.RoundTripper
}

func (t *contentDecodingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// Bodyless responses cannot carry content codings; don't hand their
	// (empty) body to a decoder.
	if req.Method == http.MethodHead ||
		resp.StatusCode == http.StatusNoContent ||
		resp.StatusCode == http.StatusNotModified {
		return resp, nil
	}
	if err := decodeUpstreamContentEncoding(resp); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

func (t *contentDecodingTransport) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// withContentDecoding wraps base so responses are decoded as described in
// decodeUpstreamContentEncoding. A nil base falls back to http.DefaultTransport.
func withContentDecoding(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &contentDecodingTransport{base: base}
}
