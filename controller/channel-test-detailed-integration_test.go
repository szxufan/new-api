package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
)

func TestDetailedChannelTestWithFakeOpenAIUpstream(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupEndpointFilterTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	require.NoError(t, db.Create(&model.User{
		Id:       9101,
		Username: "detailed-test-admin",
		Role:     common.RoleRootUser,
		Group:    "default",
		Status:   common.UserStatusEnabled,
		Quota:    1000000,
	}).Error)
	gin.SetMode(gin.TestMode)
	originalStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() { constant.StreamingTimeout = originalStreamingTimeout })
	service.InitHttpClient()

	var mutex sync.Mutex
	var requestBodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := common.DecodeJson(request.Body, &body); err != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		mutex.Lock()
		requestBodies = append(requestBodies, body)
		mutex.Unlock()
		isStream, _ := body["stream"].(bool)
		if isStream {
			writer.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := writer.(http.Flusher)
			events := []string{
				`data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"upstream-test-model","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}` + "\n\n",
				`data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"upstream-test-model","choices":[{"index":0,"delta":{"content":"1 2"},"finish_reason":null}]}` + "\n\n",
				`data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"upstream-test-model","choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":90,"total_tokens":1090}}` + "\n\n",
				"data: [DONE]\n\n",
			}
			for index, event := range events {
				if index == 1 || index == 2 {
					time.Sleep(10 * time.Millisecond)
				}
				_, _ = writer.Write([]byte(event))
				if flusher != nil {
					flusher.Flush()
				}
			}
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"id":"chatcmpl-tool","object":"chat.completion","created":1,"model":"upstream-test-model","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call-1","type":"function","function":{"name":"get_current_weather","arguments":"{\"location\":\"Paris\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}}`))
	}))
	defer server.Close()

	channel := &model.Channel{
		Id:            9201,
		Name:          "fake-openai",
		Type:          constant.ChannelTypeOpenAI,
		Key:           "test-key",
		BaseURL:       lo.ToPtr(server.URL),
		Models:        "gpt-4o-mini",
		Group:         "default",
		ModelMapping:  lo.ToPtr(`{"gpt-4o-mini":"upstream-test-model"}`),
		ParamOverride: lo.ToPtr(`{"temperature":0.25}`),
	}
	performanceRequest := buildDetailedPerformanceRequest("gpt-4o-mini", "openai", channel)
	observer := newDetailedStreamObserver()
	performanceResult := runChannelTest(channel, 9101, "gpt-4o-mini", "openai", true, channelTestOptions{
		requestContext: contextWithTimeoutForTest(t, 5*time.Second),
		buildRequest:   staticChannelTestRequest(performanceRequest),
		observer:       observer,
		logContent:     "详细性能测试",
	})
	require.NoError(t, performanceResult.localErr)
	performanceSummary := summarizeDetailedPerformance(performanceResult, observer)
	require.Equal(t, detailedTestStatusPassed, performanceSummary.Status, performanceSummary.Error)
	require.Equal(t, 1000, performanceSummary.PromptTokens)
	require.Equal(t, 90, performanceSummary.CompletionTokens)
	require.NotNil(t, performanceSummary.FirstEventMs)
	require.NotNil(t, performanceSummary.FirstTokenMs)
	require.NotNil(t, performanceSummary.PrefillTokensPerSecond)
	require.NotNil(t, performanceSummary.DecodeTokensPerSecond)
	require.Equal(t, "upstream-test-model", performanceResult.info.UpstreamModelName)

	toolRequest := buildDetailedToolRequest("gpt-4o-mini", "openai", channel)
	toolResult := runChannelTest(channel, 9101, "gpt-4o-mini", "openai", false, channelTestOptions{
		requestContext:     contextWithTimeoutForTest(t, 5*time.Second),
		buildRequest:       staticChannelTestRequest(toolRequest),
		logContent:         "工具调用测试",
		retainResponseBody: true,
	})
	require.NoError(t, toolResult.localErr)
	toolSummary := summarizeDetailedToolCall(toolResult)
	require.Equal(t, detailedTestStatusPassed, toolSummary.Status, toolSummary.Error)
	require.Equal(t, detailedTestToolName, toolSummary.FunctionName)
	require.Equal(t, "Paris", toolSummary.Location)
	require.True(t, toolSummary.ArgumentsValid)

	mutex.Lock()
	defer mutex.Unlock()
	require.Len(t, requestBodies, 2)
	require.Equal(t, "upstream-test-model", requestBodies[0]["model"])
	require.Equal(t, "upstream-test-model", requestBodies[1]["model"])
	require.Equal(t, 0.25, requestBodies[0]["temperature"])
	require.Equal(t, 0.25, requestBodies[1]["temperature"])
	require.Equal(t, true, requestBodies[0]["stream"])
	_, performanceHasTools := requestBodies[0]["tools"]
	require.False(t, performanceHasTools)
	messages, ok := requestBodies[0]["messages"].([]any)
	require.True(t, ok)
	require.Len(t, messages, 1)
	prompt := messages[0].(map[string]any)["content"].(string)
	require.Greater(t, len(prompt), 5000)
	require.Equal(t, false, requestBodies[1]["stream"])
	require.Equal(t, "required", requestBodies[1]["tool_choice"])
	tools, ok := requestBodies[1]["tools"].([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	require.Equal(t, detailedTestToolName, tools[0].(map[string]any)["function"].(map[string]any)["name"])
}

func TestDetailedChannelTestHandlerSkipsRealtimeAndAcceptsEmptyBody(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupEndpointFilterTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       9102,
		Username: "detailed-test-admin-realtime",
		Role:     common.RoleRootUser,
		Group:    "default",
		Status:   common.UserStatusEnabled,
		Quota:    1000000,
	}).Error)
	service.InitHttpClient()

	var upstreamCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		writer.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	require.NoError(t, db.Create(&model.Channel{
		Id:      9202,
		Name:    "fake-realtime",
		Type:    constant.ChannelTypeOpenAI,
		Key:     "test-key",
		BaseURL: lo.ToPtr(server.URL),
		Models:  "gpt-4o-realtime-preview",
		Group:   "default",
	}).Error)

	// 不带请求体调用：空请求体应视为全部使用默认值，而不是因 EOF 被拒绝
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test/9202/detailed", nil)
	c.Params = gin.Params{{Key: "id", Value: "9202"}}
	c.Set("id", 9102)
	TestChannelDetailed(c)

	var response struct {
		Success bool                      `json:"success"`
		Message string                    `json:"message"`
		Data    channelDetailedTestResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	require.True(t, response.Success, response.Message)
	require.Equal(t, detailedTestStatusSkipped, response.Data.Status)
	require.Equal(t, "realtime", response.Data.EndpointType)
	require.Equal(t, detailedTestStatusSkipped, response.Data.Performance.Status)
	require.Equal(t, detailedTestStatusSkipped, response.Data.ToolCall.Status)
	require.Zero(t, upstreamCalls.Load())
}

func contextWithTimeoutForTest(t *testing.T, timeout time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx
}
