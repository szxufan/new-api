package replicate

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

// disableSSRFProtectionForTest 关闭 SSRF 防护并放开图片大小限制，允许测试访问 httptest 服务
func disableSSRFProtectionForTest(t *testing.T) {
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

func TestDownloadImagesToBase64UsesProvidedClient(t *testing.T) {
	disableSSRFProtectionForTest(t)

	const payload = "replicate-image-bytes"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	results, err := downloadImagesToBase64(&http.Client{}, []string{"", server.URL + "/image.png"})
	require.NoError(t, err)
	require.Len(t, results, 1, "空 URL 应被跳过")
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte(payload)), results[0])
}

func TestDownloadImagesToBase64ReturnsErrorOnFailure(t *testing.T) {
	disableSSRFProtectionForTest(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	_, err := downloadImagesToBase64(&http.Client{}, []string{server.URL + "/image.png"})
	require.Error(t, err)
}
