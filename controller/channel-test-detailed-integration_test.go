package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
	"github.com/tidwall/gjson"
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
			waitClockAdvance()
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
	for _, status := range response.Data.Multimodal.statuses() {
		require.Equal(t, detailedTestStatusSkipped, status)
	}
	require.Equal(t, detailedReasonUnsupportedEndpoint, response.Data.Multimodal.Image.FailureReason)
	require.Zero(t, upstreamCalls.Load())
}

// ---- 多模态子项：通过真实 handler 端到端执行 ----

// withFixedDetailedTestRand 固定多模态素材的随机源，使假上游可以预判期望答案
func withFixedDetailedTestRand(t *testing.T) {
	t.Helper()
	original := newDetailedTestRand
	newDetailedTestRand = fixedDetailedTestRand
	t.Cleanup(func() { newDetailedTestRand = original })
}

func expectedDetailedModalityAnswers(t *testing.T, items ...string) map[string]string {
	t.Helper()
	answers := make(map[string]string, len(items))
	for _, item := range items {
		fixture, err := newDetailedModalityFixture(item, fixedDetailedTestRand())
		require.NoError(t, err)
		answers[item] = fixture.expected
	}
	return answers
}

// detailedBodyRecorder 记录假上游收到的原始请求体
type detailedBodyRecorder struct {
	mu     sync.Mutex
	bodies [][]byte
}

func (r *detailedBodyRecorder) record(request *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, false
	}
	r.mu.Lock()
	r.bodies = append(r.bodies, body)
	r.mu.Unlock()
	return body, true
}

func (r *detailedBodyRecorder) snapshot() [][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]byte(nil), r.bodies...)
}

// detailedChatMediaItem 识别 OpenAI 格式消息里的媒体部件属于哪个多模态子项；纯文本请求返回空
func detailedChatMediaItem(body []byte) string {
	partTypes := map[string]string{
		"image_url":   detailedTestItemImage,
		"file":        detailedTestItemPDF,
		"input_audio": detailedTestItemAudio,
		"video_url":   detailedTestItemVideo,
	}
	for _, part := range gjson.GetBytes(body, "messages.0.content").Array() {
		if item, ok := partTypes[part.Get("type").String()]; ok {
			return item
		}
	}
	return ""
}

// waitClockAdvance 等系统时钟至少走过一个刻度再返回。
// HasSendResponse 以「首包时间晚于开始时间」判断是否已发送响应；Windows 时钟粒度较粗时，
// 假上游在同一个刻度内回包会让两个时间戳完全相同，被误判为未发送
func waitClockAdvance() {
	arrived := time.Now()
	for !time.Now().After(arrived) {
		time.Sleep(time.Millisecond)
	}
}

func writeDetailedFakeStream(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := writer.(http.Flusher)
	waitClockAdvance()
	events := []string{
		`data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"upstream-test-model","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}` + "\n\n",
		`data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"upstream-test-model","choices":[{"index":0,"delta":{"content":"1 2"},"finish_reason":null}]}` + "\n\n",
		`data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"upstream-test-model","choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":90,"total_tokens":1090}}` + "\n\n",
		"data: [DONE]\n\n",
	}
	for _, event := range events {
		_, _ = writer.Write([]byte(event))
		if flusher != nil {
			flusher.Flush()
		}
	}
}

func writeDetailedFakeChatCompletion(writer http.ResponseWriter, content string) {
	message := map[string]any{"role": "assistant", "content": content}
	payload := map[string]any{
		"id": "chatcmpl-test", "object": "chat.completion", "created": 1, "model": "upstream-test-model",
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 100, "completion_tokens": 20, "total_tokens": 120},
	}
	writeDetailedFakeJSON(writer, payload)
}

func writeDetailedFakeJSON(writer http.ResponseWriter, payload map[string]any) {
	data, err := common.Marshal(payload)
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write(data)
}

// setupDetailedHandlerTest 准备管理员、渠道与日志表，使真实 handler 可以按渠道 id 取到数据
func setupDetailedHandlerTest(t *testing.T, userID, channelID, channelType int, models, baseURL string) {
	t.Helper()
	db := setupEndpointFilterTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	require.NoError(t, db.Create(&model.User{
		Id:       userID,
		Username: fmt.Sprintf("detailed-test-admin-%d", userID),
		Role:     common.RoleRootUser,
		Group:    "default",
		Status:   common.UserStatusEnabled,
		Quota:    1000000,
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id:      channelID,
		Name:    "fake-upstream",
		Type:    channelType,
		Key:     "test-key",
		BaseURL: lo.ToPtr(baseURL),
		Models:  models,
		Group:   "default",
	}).Error)
	service.InitHttpClient()
}

func postDetailedHandler(t *testing.T, userID, channelID int, body string) (channelDetailedTestResult, string, bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/channel/test/%d/detailed", channelID), strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	ginContext.Request = request
	ginContext.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channelID)}}
	ginContext.Set("id", userID)
	TestChannelDetailed(ginContext)

	var response struct {
		Success bool                      `json:"success"`
		Message string                    `json:"message"`
		Data    channelDetailedTestResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	return response.Data, response.Message, response.Success
}

// requireDetailedUpstreamMedia 解码上游请求中媒体部件的 base64 数据并校验文件头
func requireDetailedUpstreamMedia(t *testing.T, dataURL, mimeType string, check func(t *testing.T, data []byte)) []byte {
	t.Helper()
	prefix := "data:" + mimeType + ";base64,"
	require.True(t, strings.HasPrefix(dataURL, prefix), "data URL 前缀错误: %.40s", dataURL)
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err)
	check(t, decoded)
	return decoded
}

func TestDetailedChannelTestHandlerRunsAllItemsAgainstFakeOpenAIUpstream(t *testing.T) {
	withSelfUseModeEnabled(t)
	withFixedDetailedTestRand(t)
	answers := expectedDetailedModalityAnswers(t, detailedTestModalityItems...)

	recorder := &detailedBodyRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, ok := recorder.record(request)
		if !ok {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		if gjson.GetBytes(body, "stream").Bool() {
			writeDetailedFakeStream(writer)
			return
		}
		switch item := detailedChatMediaItem(body); item {
		case "":
			// 工具调用请求
			writeDetailedFakeJSON(writer, map[string]any{
				"id": "chatcmpl-tool", "object": "chat.completion", "created": 1, "model": "upstream-test-model",
				"choices": []any{map[string]any{"index": 0, "finish_reason": "tool_calls", "message": map[string]any{
					"role": "assistant", "content": nil,
					"tool_calls": []any{map[string]any{"id": "call-1", "type": "function", "function": map[string]any{
						"name": "get_current_weather", "arguments": `{"location":"Paris"}`,
					}}},
				}}},
				"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 20, "total_tokens": 120},
			})
		default:
			writeDetailedFakeChatCompletion(writer, answers[item])
		}
	}))
	defer server.Close()
	setupDetailedHandlerTest(t, 9103, 9203, constant.ChannelTypeOpenAI, "gpt-4o-mini", server.URL)
	originalStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() { constant.StreamingTimeout = originalStreamingTimeout })

	data, message, success := postDetailedHandler(t, 9103, 9203, `{"model":"gpt-4o-mini","tests":["performance","tool_call","image","pdf","audio","video"]}`)
	require.True(t, success, message)
	require.Equal(t, detailedTestStatusPassed, data.Status)
	require.Equal(t, detailedTestStatusPassed, data.Performance.Status, data.Performance.Error)
	require.Equal(t, detailedTestStatusPassed, data.ToolCall.Status, data.ToolCall.Error)
	require.Equal(t, "Paris", data.ToolCall.Location)
	for _, item := range detailedTestModalityItems {
		summary := data.Multimodal.item(item)
		require.Equal(t, detailedTestStatusPassed, summary.Status, "%s: %s", item, summary.Error)
		require.Empty(t, summary.FailureReason, item)
		require.Equal(t, answers[item], summary.Expected, item)
		require.Equal(t, answers[item], summary.ResponseText, item)
		require.Positive(t, summary.DurationMs, item)
		require.NotEmpty(t, summary.Question, item)
	}
	require.NotEmpty(t, data.Multimodal.Image.ImageURL)
	require.Empty(t, data.Multimodal.Video.ImageURL)

	bodies := recorder.snapshot()
	require.Len(t, bodies, 6, "每个子项各发起一次上游请求")
	// 顺序：性能（流式）→ 工具 → 图片 → PDF → 音频 → 视频
	require.True(t, gjson.GetBytes(bodies[0], "stream").Bool())
	require.Equal(t, "required", gjson.GetBytes(bodies[1], "tool_choice").String())
	require.Equal(t, gjson.String, gjson.GetBytes(bodies[1], "messages.0.content").Type, "工具调用的 content 仍是纯文本")
	for _, body := range bodies[1:] {
		require.False(t, gjson.GetBytes(body, "stream").Bool())
		require.Equal(t, int64(detailedToolCallOutputTokens), gjson.GetBytes(body, "max_tokens").Int())
	}
	for _, body := range bodies[2:] {
		require.Equal(t, "text", gjson.GetBytes(body, "messages.0.content.0.type").String())
	}
	requireDetailedUpstreamMedia(t, gjson.GetBytes(bodies[2], "messages.0.content.1.image_url.url").String(), "image/png", func(t *testing.T, data []byte) {
		config, err := png.DecodeConfig(bytes.NewReader(data))
		require.NoError(t, err)
		require.Equal(t, detailedTestImageWidth, config.Width)
		require.Equal(t, detailedTestImageHeight, config.Height)
	})
	require.Equal(t, "high", gjson.GetBytes(bodies[2], "messages.0.content.1.image_url.detail").String())
	require.Equal(t, detailedTestPDFName, gjson.GetBytes(bodies[3], "messages.0.content.1.file.filename").String())
	requireDetailedUpstreamMedia(t, gjson.GetBytes(bodies[3], "messages.0.content.1.file.file_data").String(), "application/pdf", func(t *testing.T, data []byte) {
		require.True(t, bytes.HasPrefix(data, []byte("%PDF-1.4")))
		require.Contains(t, string(data), answers[detailedTestItemPDF])
	})
	require.Equal(t, "wav", gjson.GetBytes(bodies[4], "messages.0.content.1.input_audio.format").String())
	audio, err := base64.StdEncoding.DecodeString(gjson.GetBytes(bodies[4], "messages.0.content.1.input_audio.data").String())
	require.NoError(t, err)
	require.Equal(t, "RIFF", string(audio[0:4]))
	requireDetailedUpstreamMedia(t, gjson.GetBytes(bodies[5], "messages.0.content.1.video_url.url").String(), "video/mp4", func(t *testing.T, data []byte) {
		require.Equal(t, "ftyp", string(data[4:8]))
	})

	// 只勾选图片：其余子项标记为未选择，不影响总体状态
	data, message, success = postDetailedHandler(t, 9103, 9203, `{"model":"gpt-4o-mini","tests":["image"]}`)
	require.True(t, success, message)
	require.Equal(t, detailedTestStatusPassed, data.Status)
	require.Equal(t, detailedTestStatusPassed, data.Multimodal.Image.Status)
	require.Equal(t, detailedReasonNotSelected, data.Performance.FailureReason)
	require.Equal(t, detailedTestStatusSkipped, data.Performance.Status)
	require.Equal(t, detailedReasonNotSelected, data.ToolCall.FailureReason)
	require.Equal(t, detailedTestStatusSkipped, data.ToolCall.Status)
	for _, item := range []string{detailedTestItemPDF, detailedTestItemAudio, detailedTestItemVideo} {
		summary := data.Multimodal.item(item)
		require.Equal(t, detailedTestStatusSkipped, summary.Status, item)
		require.Equal(t, detailedReasonNotSelected, summary.FailureReason, item)
	}
	require.Len(t, recorder.snapshot(), 7)

	// 未带 tests 时只执行默认子项（性能 / 工具 / 图片）
	data, message, success = postDetailedHandler(t, 9103, 9203, `{"model":"gpt-4o-mini"}`)
	require.True(t, success, message)
	require.Equal(t, detailedTestStatusPassed, data.Status)
	require.Equal(t, detailedTestStatusPassed, data.Multimodal.Image.Status)
	require.Equal(t, detailedReasonNotSelected, data.Multimodal.Video.FailureReason)
	require.Len(t, recorder.snapshot(), 10)

	_, message, success = postDetailedHandler(t, 9103, 9203, `{"tests":["performance","hologram"]}`)
	require.False(t, success)
	require.Contains(t, message, `"hologram"`)
	require.Len(t, recorder.snapshot(), 10, "参数非法时不应发起任何上游请求")
}

func TestDetailedChannelTestConvertsMediaForClaude(t *testing.T) {
	withSelfUseModeEnabled(t)
	withFixedDetailedTestRand(t)
	answers := expectedDetailedModalityAnswers(t, detailedTestItemImage, detailedTestItemPDF)

	recorder := &detailedBodyRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, ok := recorder.record(request)
		if !ok {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		answer := ""
		for _, block := range gjson.GetBytes(body, "messages.0.content").Array() {
			switch block.Get("type").String() {
			case "image":
				answer = answers[detailedTestItemImage]
			case "document":
				answer = answers[detailedTestItemPDF]
			}
		}
		writeDetailedFakeJSON(writer, map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude",
			"content":     []any{map[string]any{"type": "text", "text": answer}},
			"stop_reason": "end_turn",
			"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
	}))
	defer server.Close()
	setupDetailedHandlerTest(t, 9104, 9204, constant.ChannelTypeAnthropic, "claude-3-5-haiku-20241022", server.URL)

	data, message, success := postDetailedHandler(t, 9104, 9204, `{"endpoint_type":"anthropic","tests":["image","pdf"]}`)
	require.True(t, success, message)
	require.Equal(t, detailedTestStatusPassed, data.Status)
	require.Equal(t, detailedTestStatusPassed, data.Multimodal.Image.Status, data.Multimodal.Image.Error)
	require.Equal(t, detailedTestStatusPassed, data.Multimodal.PDF.Status, data.Multimodal.PDF.Error)
	require.Equal(t, answers[detailedTestItemImage], data.Multimodal.Image.ResponseText)

	bodies := recorder.snapshot()
	require.Len(t, bodies, 2)
	require.Positive(t, gjson.GetBytes(bodies[0], "max_tokens").Int(), "Claude 要求 max_tokens")
	require.Equal(t, "image", gjson.GetBytes(bodies[0], "messages.0.content.1.type").String())
	require.Equal(t, "base64", gjson.GetBytes(bodies[0], "messages.0.content.1.source.type").String())
	require.Equal(t, "image/png", gjson.GetBytes(bodies[0], "messages.0.content.1.source.media_type").String())
	imageData, err := base64.StdEncoding.DecodeString(gjson.GetBytes(bodies[0], "messages.0.content.1.source.data").String())
	require.NoError(t, err)
	config, err := png.DecodeConfig(bytes.NewReader(imageData))
	require.NoError(t, err)
	require.Equal(t, detailedTestImageWidth, config.Width)

	require.Equal(t, "document", gjson.GetBytes(bodies[1], "messages.0.content.1.type").String())
	require.Equal(t, "application/pdf", gjson.GetBytes(bodies[1], "messages.0.content.1.source.media_type").String())
	pdfData, err := base64.StdEncoding.DecodeString(gjson.GetBytes(bodies[1], "messages.0.content.1.source.data").String())
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(pdfData, []byte("%PDF-1.4")))
}

func TestDetailedChannelTestConvertsMediaForGemini(t *testing.T) {
	withSelfUseModeEnabled(t)
	withFixedDetailedTestRand(t)
	answers := expectedDetailedModalityAnswers(t, detailedTestModalityItems...)
	answersByMime := map[string]string{
		"image/png":       answers[detailedTestItemImage],
		"application/pdf": answers[detailedTestItemPDF],
		"audio/wav":       answers[detailedTestItemAudio],
		"video/mp4":       answers[detailedTestItemVideo],
	}

	recorder := &detailedBodyRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, ok := recorder.record(request)
		if !ok {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		answer := ""
		for _, part := range gjson.GetBytes(body, "contents.0.parts").Array() {
			if mime := part.Get("inlineData.mimeType").String(); mime != "" {
				answer = answersByMime[mime]
			}
		}
		writeDetailedFakeJSON(writer, map[string]any{
			"candidates": []any{map[string]any{
				"content":      map[string]any{"role": "model", "parts": []any{map[string]any{"text": answer}}},
				"finishReason": "STOP",
			}},
			"usageMetadata": map[string]any{"promptTokenCount": 10, "candidatesTokenCount": 5, "totalTokenCount": 15},
		})
	}))
	defer server.Close()
	setupDetailedHandlerTest(t, 9105, 9205, constant.ChannelTypeGemini, "gemini-2.0-flash", server.URL)

	data, message, success := postDetailedHandler(t, 9105, 9205, `{"endpoint_type":"gemini","tests":["image","pdf","audio","video"]}`)
	require.True(t, success, message)
	require.Equal(t, detailedTestStatusPassed, data.Status)
	for _, item := range detailedTestModalityItems {
		summary := data.Multimodal.item(item)
		require.Equal(t, detailedTestStatusPassed, summary.Status, "%s: %s", item, summary.Error)
		require.Equal(t, answers[item], summary.ResponseText, item)
	}

	bodies := recorder.snapshot()
	require.Len(t, bodies, 4)
	expectedMimes := []string{"image/png", "application/pdf", "audio/wav", "video/mp4"}
	for index, mime := range expectedMimes {
		require.Equal(t, mime, gjson.GetBytes(bodies[index], "contents.0.parts.1.inlineData.mimeType").String())
		require.NotEmpty(t, gjson.GetBytes(bodies[index], "contents.0.parts.1.inlineData.data").String())
		// Gemini 的思考 token 计入 max_tokens，沿用渠道测试的上限
		require.Equal(t, int64(detailedGeminiOutputTokens), gjson.GetBytes(bodies[index], "generationConfig.maxOutputTokens").Int())
	}
}

func contextWithTimeoutForTest(t *testing.T, timeout time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx
}
