package service

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingTransport 记录请求是否经过传入的客户端
type countingTransport struct {
	calls int
	next  http.RoundTripper
}

func (t *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.calls++
	return t.next.RoundTrip(req)
}

// disableSSRFForTest 关闭 SSRF 防护并放开图片大小限制，允许测试访问 httptest 服务
func disableSSRFForTest(t *testing.T) {
	t.Helper()
	setting := system_setting.GetFetchSetting()
	previous := *setting
	*setting = system_setting.FetchSetting{EnableSSRFProtection: false}
	previousMaxSize := constant.MaxFileDownloadMB
	constant.MaxFileDownloadMB = 10
	t.Cleanup(func() {
		*setting = previous
		constant.MaxFileDownloadMB = previousMaxSize
	})
}

func TestGetImageFromUrlWithClientUsesProvidedClient(t *testing.T) {
	disableSSRFForTest(t)

	const payload = "fake-image-bytes"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	transport := &countingTransport{next: http.DefaultTransport}
	client := &http.Client{Transport: transport}

	mimeType, data, err := GetImageFromUrlWithClient(client, server.URL+"/image.png")
	require.NoError(t, err)
	assert.Equal(t, "image/png", mimeType)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte(payload)), data)
	assert.Equal(t, 1, transport.calls, "下载应经过传入的客户端")
}

func TestGetImageFromUrlWithClientReturnsErrorOnNon200(t *testing.T) {
	disableSSRFForTest(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := &http.Client{Transport: http.DefaultTransport}

	_, _, err := GetImageFromUrlWithClient(client, server.URL+"/image.png")
	require.Error(t, err)
}
