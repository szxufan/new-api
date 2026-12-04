package zhipu_4v

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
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

func newZhipuImageTestEnv(t *testing.T, responseBody string) (*gin.Context, *httptest.ResponseRecorder, *http.Response, *relaycommon.RelayInfo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(responseBody)),
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelSetting: dto.ChannelSettings{}},
		StartTime:   time.Now(),
	}
	return c, recorder, resp, info
}

func TestZhipu4vImageHandler_ReturnsB64ImageDirectly(t *testing.T) {
	c, recorder, resp, info := newZhipuImageTestEnv(t,
		`{"created": 123, "data": [{"b64_image": "aW1hZ2UtYnl0ZXM="}]}`)

	_, apiErr := zhipu4vImageHandler(c, resp, info)
	require.Nil(t, apiErr)

	var payload openAIImagePayload
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.Len(t, payload.Data, 1)
	assert.Equal(t, "aW1hZ2UtYnl0ZXM=", payload.Data[0].B64Json)
	assert.Empty(t, payload.Data[0].Url)
}

func TestZhipu4vImageHandler_DownloadsB64FromURL(t *testing.T) {
	disableSSRFProtectionForTest(t)

	const payloadBytes = "zhipu-image-bytes"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(payloadBytes))
	}))
	defer server.Close()

	imageURL := server.URL + "/image.png"
	c, recorder, resp, info := newZhipuImageTestEnv(t,
		`{"created": 123, "data": [{"url": "`+imageURL+`"}]}`)

	_, apiErr := zhipu4vImageHandler(c, resp, info)
	require.Nil(t, apiErr)

	var payload openAIImagePayload
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.Len(t, payload.Data, 1)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte(payloadBytes)), payload.Data[0].B64Json)
}

func TestZhipu4vImageHandler_FallsBackToURLWhenDownloadFails(t *testing.T) {
	disableSSRFProtectionForTest(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	imageURL := server.URL + "/image.png"
	c, recorder, resp, info := newZhipuImageTestEnv(t,
		`{"created": 123, "data": [{"url": "`+imageURL+`"}]}`)

	_, apiErr := zhipu4vImageHandler(c, resp, info)
	require.Nil(t, apiErr)

	var payload openAIImagePayload
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.Len(t, payload.Data, 1, "下载失败时应降级返回 URL 而不是丢弃图片")
	assert.Equal(t, imageURL, payload.Data[0].Url)
	assert.Empty(t, payload.Data[0].B64Json)
}
