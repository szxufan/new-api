package aws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// newCanceledAwsRequestContext 返回请求上下文已被取消（模拟客户端断连 / 测试取消）的 gin 上下文
func newCanceledAwsRequestContext() *gin.Context {
	requestContext, cancelRequest := context.WithCancel(context.Background())
	cancelRequest()
	ginContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginContext.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(requestContext)
	return ginContext
}

// 渠道测试跟随请求上下文：测试超时 / 主动取消能中断 Bedrock 调用
func TestNewAwsInvokeContextPropagatesRequestCancellation(t *testing.T) {
	originalTimeout := common.RelayTimeout
	common.RelayTimeout = 0
	t.Cleanup(func() { common.RelayTimeout = originalTimeout })

	invokeContext, cancelInvoke := newAwsInvokeContext(newCanceledAwsRequestContext(), &relaycommon.RelayInfo{IsChannelTest: true})
	defer cancelInvoke()

	require.ErrorIs(t, invokeContext.Err(), context.Canceled)
}

// 正式流量保持脱离请求上下文：客户端断连不应把 Bedrock 调用判为渠道错误而触发重试
func TestNewAwsInvokeContextKeepsProductionDetachedFromRequest(t *testing.T) {
	originalTimeout := common.RelayTimeout
	common.RelayTimeout = 0
	t.Cleanup(func() { common.RelayTimeout = originalTimeout })

	tests := []struct {
		name string
		info *relaycommon.RelayInfo
	}{
		{name: "production request", info: &relaycommon.RelayInfo{}},
		{name: "nil relay info", info: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invokeContext, cancelInvoke := newAwsInvokeContext(newCanceledAwsRequestContext(), test.info)
			defer cancelInvoke()

			require.NoError(t, invokeContext.Err())
		})
	}
}

// 渠道详细测试依赖流状态判断性能子项是否通过；AWS 事件流不经过 StreamScannerHandler，
// 没有这步记录时任何 AWS 流式测试都会因“stream end status is unavailable”被判失败
func TestFinalizeAwsChannelTestStream(t *testing.T) {
	t.Run("completed stream ends with done", func(t *testing.T) {
		info := &relaycommon.RelayInfo{IsChannelTest: true, StreamStatus: relaycommon.NewStreamStatus()}
		finalizeAwsChannelTestStream(info, nil)
		require.True(t, info.StreamStatus.IsNormalEnd())
		require.Equal(t, relaycommon.StreamEndReasonDone, info.StreamStatus.EndReason)
	})

	t.Run("broken stream is not treated as normal end", func(t *testing.T) {
		info := &relaycommon.RelayInfo{IsChannelTest: true, StreamStatus: relaycommon.NewStreamStatus()}
		finalizeAwsChannelTestStream(info, context.DeadlineExceeded)
		require.False(t, info.StreamStatus.IsNormalEnd())
		require.Equal(t, relaycommon.StreamEndReasonScannerErr, info.StreamStatus.EndReason)
		require.ErrorIs(t, info.StreamStatus.EndError, context.DeadlineExceeded)
	})

	t.Run("production stream without status stays untouched", func(t *testing.T) {
		info := &relaycommon.RelayInfo{}
		finalizeAwsChannelTestStream(info, nil)
		finalizeAwsChannelTestStream(nil, nil)
		require.Nil(t, info.StreamStatus)
	})
}
