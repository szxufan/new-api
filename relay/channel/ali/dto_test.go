package ali

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAliTestContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return c
}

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

func TestResultToOpenAIImageDate_DownloadsB64WithProvidedClient(t *testing.T) {
	disableSSRFProtectionForTest(t)

	const payload = "ali-image-bytes"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	imageURL := server.URL + "/result.png"
	output := &AliOutput{Results: []TaskResult{{Url: imageURL}}}

	data := output.ResultToOpenAIImageDate(newAliTestContext(), "b64_json", &http.Client{})
	require.Len(t, data, 1)
	assert.Equal(t, imageURL, data[0].Url)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte(payload)), data[0].B64Json)
}

func TestResultToOpenAIImageDate_KeepsURLWhenDownloadFails(t *testing.T) {
	disableSSRFProtectionForTest(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	imageURL := server.URL + "/result.png"
	output := &AliOutput{Results: []TaskResult{{Url: imageURL}}}

	data := output.ResultToOpenAIImageDate(newAliTestContext(), "b64_json", &http.Client{})
	require.Len(t, data, 1, "下载失败时应保留图片而不是丢弃")
	assert.Equal(t, imageURL, data[0].Url)
	assert.Empty(t, data[0].B64Json)
}
