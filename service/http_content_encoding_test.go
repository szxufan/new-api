package service

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// encodeForTest 用指定编码压缩 payload，模拟违反协商的上游响应体。
func encodeForTest(t *testing.T, encoding string, payload []byte) []byte {
	t.Helper()
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		var w io.WriteCloser
		switch encoding {
		case "gzip":
			w = gzip.NewWriter(pw)
		case "deflate":
			w = zlib.NewWriter(pw)
		case "br":
			w = brotli.NewWriter(pw)
		case "zstd":
			zw, zerr := zstd.NewWriter(pw)
			if zerr != nil {
				_ = pw.CloseWithError(zerr)
				return
			}
			w = zw
		default:
			_ = pw.CloseWithError(io.ErrUnexpectedEOF)
			return
		}
		_, _ = w.Write(payload)
		_ = w.Close()
	}()
	encoded, err := io.ReadAll(pr)
	require.NoError(t, err)
	return encoded
}

func TestDecodeUpstreamContentEncoding(t *testing.T) {
	payload := []byte(`{"id":"chatcmpl-1","choices":[]}`)

	for _, encoding := range []string{"gzip", "deflate", "br", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			resp := &http.Response{
				Header: http.Header{},
				Body:   io.NopCloser(bytes.NewReader(encodeForTest(t, encoding, payload))),
			}
			resp.Header.Set("Content-Encoding", encoding)
			resp.Header.Set("Content-Length", "1024")

			require.NoError(t, decodeUpstreamContentEncoding(resp))

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, payload, body)
			require.Empty(t, resp.Header.Get("Content-Encoding"))
			require.Empty(t, resp.Header.Get("Content-Length"))
			require.Equal(t, int64(-1), resp.ContentLength)
			require.True(t, resp.Uncompressed)
			require.NoError(t, resp.Body.Close())
		})
	}

	t.Run("no encoding is a no-op", func(t *testing.T) {
		resp := &http.Response{Header: http.Header{}, Body: http.NoBody}
		require.NoError(t, decodeUpstreamContentEncoding(resp))
		require.Empty(t, resp.Header.Get("Content-Encoding"))
	})

	t.Run("identity is a no-op", func(t *testing.T) {
		resp := &http.Response{Header: http.Header{}}
		resp.Header.Set("Content-Encoding", "identity")
		resp.Body = http.NoBody
		require.NoError(t, decodeUpstreamContentEncoding(resp))
		require.Equal(t, "identity", resp.Header.Get("Content-Encoding"))
	})

	t.Run("unknown encoding passes through untouched", func(t *testing.T) {
		encoded := encodeForTest(t, "zstd", payload)
		resp := &http.Response{Header: http.Header{}}
		resp.Header.Set("Content-Encoding", "x-custom")
		resp.Body = io.NopCloser(bytes.NewReader(encoded))

		require.NoError(t, decodeUpstreamContentEncoding(resp))
		require.Equal(t, "x-custom", resp.Header.Get("Content-Encoding"))

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, encoded, body, "unknown encoding must stay byte-faithful")
	})

	t.Run("layered encoding passes through untouched", func(t *testing.T) {
		encoded := encodeForTest(t, "gzip", payload)
		resp := &http.Response{Header: http.Header{}}
		resp.Header.Set("Content-Encoding", "gzip, br")
		resp.Body = io.NopCloser(bytes.NewReader(encoded))

		require.NoError(t, decodeUpstreamContentEncoding(resp))
		require.Equal(t, "gzip, br", resp.Header.Get("Content-Encoding"))
	})

	t.Run("repeated content-encoding header lines pass through untouched", func(t *testing.T) {
		encoded := encodeForTest(t, "gzip", payload)
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(encoded))}
		resp.Header.Add("Content-Encoding", "gzip")
		resp.Header.Add("Content-Encoding", "br")

		require.NoError(t, decodeUpstreamContentEncoding(resp))
		require.Equal(t, []string{"gzip", "br"}, resp.Header.Values("Content-Encoding"))

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, encoded, body, "layered header lines must stay byte-faithful")
	})

	t.Run("bodyless response is a no-op", func(t *testing.T) {
		resp := &http.Response{Header: http.Header{}, Body: http.NoBody}
		resp.Header.Set("Content-Encoding", "gzip")

		require.NoError(t, decodeUpstreamContentEncoding(resp))
		require.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
	})

	t.Run("empty body with encoding is normalized", func(t *testing.T) {
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(nil))}
		resp.Header.Set("Content-Encoding", "gzip")
		resp.Header.Set("Content-Length", "0")

		require.NoError(t, decodeUpstreamContentEncoding(resp))
		require.Empty(t, resp.Header.Get("Content-Encoding"))
		require.Empty(t, resp.Header.Get("Content-Length"))
		require.Equal(t, int64(0), resp.ContentLength)

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Empty(t, body)
		require.NoError(t, resp.Body.Close())
	})

	t.Run("nil response is a no-op", func(t *testing.T) {
		require.NoError(t, decodeUpstreamContentEncoding(nil))
	})
}

// voidCloser 模拟 zstd.Decoder：只有无返回值的 Close()，不满足 io.Closer。
type voidCloser struct {
	closed bool
}

func (c *voidCloser) Read([]byte) (int, error) { return 0, io.EOF }

func (c *voidCloser) Close() { c.closed = true }

// errorCloser 模拟 http.Response.Body：Close() 返回 error。
type errorCloser struct {
	closed bool
}

func (c *errorCloser) Read([]byte) (int, error) { return 0, io.EOF }

func (c *errorCloser) Close() error {
	c.closed = true
	return nil
}

func TestDecodedBodyCloseReleasesDecoderAndOrigin(t *testing.T) {
	decoder := &voidCloser{}
	origin := &errorCloser{}

	body := &decodedBody{Reader: decoder, origin: origin}
	require.NoError(t, body.Close())
	require.True(t, decoder.closed, "decoder with a value-less Close must still be released")
	require.True(t, origin.closed)
}

// TestContentDecodingTransportRoundTrip 模拟只被声明 gzip 却单方面返回
// Content-Encoding: zstd 的上游，验证包装后的客户端拿到的是明文。
func TestContentDecodingTransportRoundTrip(t *testing.T) {
	payload := []byte(`{"ok":true}`)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "zstd")
		_, _ = w.Write(encodeForTest(t, "zstd", payload))
	}))
	defer server.Close()

	client := &http.Client{Transport: withContentDecoding(http.DefaultTransport)}

	resp, err := client.Get(server.URL)
	require.NoError(t, err)
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, payload, body)
	require.Empty(t, resp.Header.Get("Content-Encoding"))
}

// TestContentDecodingTransportExplicitAcceptEncoding 显式携带 Accept-Encoding 时
// net/http 不再透明解压 gzip，此时由包装层兜底解码。
func TestContentDecodingTransportExplicitAcceptEncoding(t *testing.T) {
	payload := []byte(`{"ok":true}`)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(encodeForTest(t, "gzip", payload))
	}))
	defer server.Close()

	client := &http.Client{Transport: withContentDecoding(http.DefaultTransport)}

	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, payload, body)
	require.Empty(t, resp.Header.Get("Content-Encoding"))
}

// TestContentDecodingTransportTransparentGzipUnchanged 确认无显式
// Accept-Encoding 时 net/http 自身的透明 gzip 路径不受影响。
func TestContentDecodingTransportTransparentGzipUnchanged(t *testing.T) {
	payload := []byte(`{"ok":true}`)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(encodeForTest(t, "gzip", payload))
	}))
	defer server.Close()

	client := &http.Client{Transport: withContentDecoding(http.DefaultTransport)}

	resp, err := client.Get(server.URL)
	require.NoError(t, err)
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, payload, body)
}
