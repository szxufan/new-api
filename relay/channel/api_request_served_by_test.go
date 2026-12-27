package channel_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
		name          string
		header        string
		originModel   string
		upstreamModel string
		wantServedBy  string
	}{
		{
			name:          "records different model",
			header:        "gpt-4o-2024-11-20",
			originModel:   "gpt-4o",
			upstreamModel: "gpt-4o",
			wantServedBy:  "gpt-4o-2024-11-20",
		},
		{
			name:          "ignores same as request model",
			header:        "gpt-4o",
			originModel:   "gpt-4o",
			upstreamModel: "gpt-4o",
			wantServedBy:  "",
		},
		{
			name:          "ignores mapped upstream model",
			header:        "gpt-4o-2024-08-06",
			originModel:   "gpt-4o",
			upstreamModel: "gpt-4o-2024-08-06",
			wantServedBy:  "",
		},
		{
			name:          "records model different from mapped upstream model",
			header:        "gpt-4o-2024-11-20",
			originModel:   "gpt-4o",
			upstreamModel: "gpt-4o-2024-08-06",
			wantServedBy:  "gpt-4o-2024-11-20",
		},
		{
			name:          "trims whitespace",
			header:        "  gpt-4o-2024-11-20  ",
			originModel:   "gpt-4o",
			upstreamModel: "gpt-4o",
			wantServedBy:  "gpt-4o-2024-11-20",
		},
		{
			name:          "no header",
			header:        "",
			originModel:   "gpt-4o",
			upstreamModel: "gpt-4o",
			wantServedBy:  "",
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
			info := &relaycommon.RelayInfo{
				OriginModelName: tt.originModel,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: tt.upstreamModel,
				},
			}
			req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader("{}"))
			require.NoError(t, err)

			resp, err := channel.DoRequest(ginContext, req, info)
			require.NoError(t, err)
			defer resp.Body.Close()

			require.Equal(t, tt.wantServedBy, info.ServedByModel)
		})
	}
}
