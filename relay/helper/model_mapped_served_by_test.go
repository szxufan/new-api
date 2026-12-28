package helper

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelMappedHelperSetsXServedByHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("model_mapping", `{"gpt-4o":"gpt-4o-2024-08-06"}`)
	common.SetContextKey(ctx, constant.ContextKeyTokenReturnXServedBy, true)
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ClientModelName: "gpt-4o",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"},
	}
	require.NoError(t, ModelMappedHelper(ctx, info, nil))
	require.Equal(t, "gpt-4o-2024-08-06", ctx.Writer.Header().Get(common.UpstreamServedByHeader))

	// 未开启开关时不写入响应头
	ctx2, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx2.Set("model_mapping", `{"gpt-4o":"gpt-4o-2024-08-06"}`)
	info2 := &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ClientModelName: "gpt-4o",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"},
	}
	require.NoError(t, ModelMappedHelper(ctx2, info2, nil))
	require.Empty(t, ctx2.Writer.Header().Get(common.UpstreamServedByHeader))
}
