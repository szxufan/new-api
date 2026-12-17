package coze

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDoRequestPollingStopsOnRequestCancellation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	var retrieveCalls atomic.Int32
	var retrieveOnce sync.Once
	retrieveStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v3/chat":
			_, _ = writer.Write([]byte(`{"code":0,"data":{"id":"chat-1","conversation_id":"conversation-1"}}`))
		case "/v3/chat/retrieve":
			retrieveCalls.Add(1)
			retrieveOnce.Do(func() { close(retrieveStarted) })
			_, _ = writer.Write([]byte(`{"code":0,"data":{"status":"in_progress"}}`))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	requestContext, cancelRequest := context.WithCancel(context.Background())
	ginContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginContext.Request = httptest.NewRequest(http.MethodPost, "/v3/chat", nil).WithContext(requestContext)
	ginContext.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl: server.URL,
			ApiKey:         "test-key",
		},
	}
	adaptor := &Adaptor{}
	errorChannel := make(chan error, 1)
	go func() {
		_, err := adaptor.DoRequest(ginContext, info, strings.NewReader(`{}`))
		errorChannel <- err
	}()

	select {
	case <-retrieveStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("Coze polling did not start")
	}
	cancelRequest()
	select {
	case err := <-errorChannel:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("Coze polling did not stop after request cancellation")
	}
	require.Equal(t, int32(1), retrieveCalls.Load())
}

// 正式流量：客户端断连不打断轮询，也不返回错误——否则会被判为渠道错误并触发重试，
// 而每次重试都会先新建一个上游会话再在轮询处失败
func TestDoRequestPollingIgnoresRequestCancellationInProduction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	originalInterval := cozePollingInterval
	cozePollingInterval = 10 * time.Millisecond
	t.Cleanup(func() { cozePollingInterval = originalInterval })

	var chatCalls, retrieveCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v3/chat":
			chatCalls.Add(1)
			_, _ = writer.Write([]byte(`{"code":0,"data":{"id":"chat-1","conversation_id":"conversation-1"}}`))
		case "/v3/chat/retrieve":
			// 首次轮询仍在进行中，第二次完成
			if retrieveCalls.Add(1) == 1 {
				_, _ = writer.Write([]byte(`{"code":0,"data":{"status":"in_progress"}}`))
				return
			}
			_, _ = writer.Write([]byte(`{"code":0,"data":{"status":"completed","usage":{"token_count":5,"output_count":2,"input_count":3}}}`))
		default:
			_, _ = writer.Write([]byte(`{"code":0,"data":[]}`))
		}
	}))
	defer server.Close()

	requestContext, cancelRequest := context.WithCancel(context.Background())
	ginContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginContext.Request = httptest.NewRequest(http.MethodPost, "/v3/chat", nil).WithContext(requestContext)
	ginContext.Request.Header.Set("Content-Type", "application/json")
	cancelRequest() // 模拟客户端断连
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl: server.URL,
			ApiKey:         "test-key",
		},
	}

	resp, err := (&Adaptor{}).DoRequest(ginContext, info, strings.NewReader(`{}`))
	require.NoError(t, err)
	require.NotNil(t, resp)
	// 只创建一个上游会话，轮询进行到完成后才取消息详情
	require.Equal(t, int32(1), chatCalls.Load())
	require.Equal(t, int32(2), retrieveCalls.Load())
}

func TestCozePollingContextOnlyFollowsChannelTestRequests(t *testing.T) {
	requestContext, cancelRequest := context.WithCancel(context.Background())
	cancelRequest()
	ginContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginContext.Request = httptest.NewRequest(http.MethodPost, "/v3/chat", nil).WithContext(requestContext)

	require.ErrorIs(t, cozePollingContext(ginContext, &relaycommon.RelayInfo{IsChannelTest: true}).Err(), context.Canceled)
	require.NoError(t, cozePollingContext(ginContext, &relaycommon.RelayInfo{}).Err())
	require.NoError(t, cozePollingContext(ginContext, nil).Err())
}
