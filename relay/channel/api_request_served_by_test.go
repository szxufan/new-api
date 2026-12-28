package channel_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDoRequestCapturesXServedByModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()

	tests := []struct {
		name           string
		header         string
		originModel    string
		upstreamModel  string
		isModelMapped  bool
		enableHeader   bool
		wantServedBy   string
		wantRespHeader string
	}{
		{
			name:           "records different model but does not expose upstream header without mapping",
			header:         "gpt-4o-2024-11-20",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o",
			isModelMapped:  false,
			enableHeader:   true,
			wantServedBy:   "gpt-4o-2024-11-20",
			wantRespHeader: "",
		},
		{
			name:           "does not return header when token setting disabled",
			header:         "gpt-4o-2024-11-20",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o",
			isModelMapped:  true,
			enableHeader:   false,
			wantServedBy:   "gpt-4o-2024-11-20",
			wantRespHeader: "",
		},
		{
			name:           "ignores same as request model",
			header:         "gpt-4o",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o",
			isModelMapped:  false,
			enableHeader:   true,
			wantServedBy:   "",
			wantRespHeader: "",
		},
		{
			name:           "returns mapped model when header equals mapped model",
			header:         "gpt-4o-2024-08-06",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o-2024-08-06",
			isModelMapped:  true,
			enableHeader:   true,
			wantServedBy:   "",
			wantRespHeader: "gpt-4o-2024-08-06",
		},
		{
			name:           "returns mapped model instead of upstream served header",
			header:         "gpt-4o-2024-11-20",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o-2024-08-06",
			isModelMapped:  true,
			enableHeader:   true,
			wantServedBy:   "gpt-4o-2024-11-20",
			wantRespHeader: "gpt-4o-2024-08-06",
		},
		{
			name:           "upstream header equal request model still returns mapped model",
			header:         "gpt-4o",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o-2024-08-06",
			isModelMapped:  true,
			enableHeader:   true,
			wantServedBy:   "",
			wantRespHeader: "gpt-4o-2024-08-06",
		},
		{
			name:           "no header returns mapped model when enabled",
			header:         "",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o-2024-08-06",
			isModelMapped:  true,
			enableHeader:   true,
			wantServedBy:   "",
			wantRespHeader: "gpt-4o-2024-08-06",
		},
		{
			name:           "no header and same model returns no header",
			header:         "",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o",
			isModelMapped:  false,
			enableHeader:   true,
			wantServedBy:   "",
			wantRespHeader: "",
		},
		{
			name:           "trims whitespace",
			header:         "  gpt-4o-2024-11-20  ",
			originModel:    "gpt-4o",
			upstreamModel:  "gpt-4o",
			isModelMapped:  false,
			enableHeader:   true,
			wantServedBy:   "gpt-4o-2024-11-20",
			wantRespHeader: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.header != "" {
					w.Header().Set("X-Served-By", tt.header)
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			ginContext, _ := gin.CreateTestContext(httptest.NewRecorder())
			ginContext.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
			common.SetContextKey(ginContext, constant.ContextKeyTokenReturnXServedBy, tt.enableHeader)
			info := &relaycommon.RelayInfo{
				OriginModelName: tt.originModel,
				ClientModelName: tt.originModel,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: tt.upstreamModel,
					IsModelMapped:     tt.isModelMapped,
				},
			}
			req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader("{}"))
			require.NoError(t, err)

			resp, err := channel.DoRequest(ginContext, req, info)
			require.NoError(t, err)
			defer resp.Body.Close()

			require.Equal(t, tt.wantServedBy, info.ServedByModel)
			require.Equal(t, tt.wantRespHeader, ginContext.Writer.Header().Get(common.UpstreamServedByHeader))
		})
	}
}
