package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDetailedStreamObserverMeaningfulContent(t *testing.T) {
	tests := []struct {
		name        string
		relayFormat types.RelayFormat
		chunks      []string
		wantToken   bool
	}{
		{
			name:        "openai ignores role and accepts fragmented content",
			relayFormat: types.RelayFormatOpenAI,
			chunks: []string{
				"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n",
				"data: {\"choices\":[{\"delta\":{\"content\":\"Hel",
				"lo\"}}]}\n\n",
			},
			wantToken: true,
		},
		{
			name:        "openai ignores usage only chunk",
			relayFormat: types.RelayFormatOpenAI,
			chunks:      []string{"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10}}\n\n"},
			wantToken:   false,
		},
		{
			name:        "responses text delta",
			relayFormat: types.RelayFormatOpenAIResponses,
			chunks: []string{
				"data: {\"type\":\"response.created\",\"response\":{}}\n\n",
				"data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n",
			},
			wantToken: true,
		},
		{
			name:        "responses function arguments delta",
			relayFormat: types.RelayFormatOpenAIResponses,
			chunks:      []string{"data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"{\\\"\"}\n\n"},
			wantToken:   true,
		},
		{
			name:        "claude text delta",
			relayFormat: types.RelayFormatClaude,
			chunks: []string{
				"data: {\"type\":\"message_start\",\"message\":{}}\n\n",
				"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\n\n",
			},
			wantToken: true,
		},
		{
			name:        "gemini function call",
			relayFormat: types.RelayFormatGemini,
			chunks:      []string{"data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"get_current_weather\",\"args\":{}}}]}}]}\n\n"},
			wantToken:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			observer := newDetailedStreamObserver()
			observer.SetRelayFormat(test.relayFormat)
			writer := observer.WrapResponseWriter(httptest.NewRecorder())
			for _, chunk := range test.chunks {
				_, err := writer.Write([]byte(chunk))
				require.NoError(t, err)
			}
			require.Equal(t, test.wantToken, !observer.FirstTokenAt().IsZero())
		})
	}
}

func TestSummarizeDetailedPerformance(t *testing.T) {
	start := time.Now()
	firstToken := start.Add(200 * time.Millisecond)
	streamStatus := relaycommon.NewStreamStatus()
	streamStatus.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	observer := newDetailedStreamObserver()
	observer.firstTokenAt = firstToken
	result := testResult{
		info: &relaycommon.RelayInfo{
			StartTime:         start,
			FirstResponseTime: start.Add(100 * time.Millisecond),
			StreamStatus:      streamStatus,
		},
		usage:           &dto.Usage{PromptTokens: 1000, CompletionTokens: 100},
		usageSource:     detailedTestUsageAdapter,
		responseEndedAt: start.Add(1200 * time.Millisecond),
	}

	summary := summarizeDetailedPerformance(result, observer)
	require.Equal(t, detailedTestStatusPassed, summary.Status)
	require.Equal(t, int64(100), *summary.FirstEventMs)
	require.Equal(t, int64(200), *summary.FirstTokenMs)
	require.Equal(t, int64(1000), *summary.GenerationMs)
	require.Equal(t, int64(1200), summary.TotalDurationMs)
	require.InDelta(t, 5000, *summary.PrefillTokensPerSecond, 0.001)
	require.InDelta(t, 100, *summary.DecodeTokensPerSecond, 0.001)
	require.Equal(t, detailedTestUsageAdapter, summary.UsageSource)
	require.Equal(t, "done", summary.StreamEndReason)
}

func TestSummarizeDetailedPerformanceRejectsMissingTokenAndAbnormalEnd(t *testing.T) {
	start := time.Now()
	observer := newDetailedStreamObserver()
	streamStatus := relaycommon.NewStreamStatus()
	streamStatus.SetEndReason(relaycommon.StreamEndReasonTimeout, nil)
	result := testResult{
		info: &relaycommon.RelayInfo{
			StartTime:    start,
			StreamStatus: streamStatus,
		},
		usage:           &dto.Usage{PromptTokens: 100, CompletionTokens: 10},
		responseEndedAt: start.Add(time.Second),
	}

	summary := summarizeDetailedPerformance(result, observer)
	require.Equal(t, detailedTestStatusFailed, summary.Status)
	require.Contains(t, summary.Error, "without a meaningful content token")
	require.Nil(t, summary.PrefillTokensPerSecond)
	require.Nil(t, summary.DecodeTokensPerSecond)

	observer.firstTokenAt = start.Add(100 * time.Millisecond)
	summary = summarizeDetailedPerformance(result, observer)
	require.Equal(t, detailedTestStatusFailed, summary.Status)
	require.Contains(t, summary.Error, "did not end normally")
}

func TestSummarizeDetailedToolCallFormats(t *testing.T) {
	tests := []struct {
		name        string
		relayFormat types.RelayFormat
		body        string
	}{
		{
			name:        "openai",
			relayFormat: types.RelayFormatOpenAI,
			body:        `{"choices":[{"message":{"tool_calls":[{"function":{"name":"get_current_weather","arguments":"{\"location\":\"Paris\"}"}}]}}]}`,
		},
		{
			name:        "responses",
			relayFormat: types.RelayFormatOpenAIResponses,
			body:        `{"output":[{"type":"function_call","name":"get_current_weather","arguments":"{\"location\":\"Paris\"}"}]}`,
		},
		{
			name:        "claude",
			relayFormat: types.RelayFormatClaude,
			body:        `{"content":[{"type":"tool_use","name":"get_current_weather","input":{"location":"Paris"}}]}`,
		},
		{
			name:        "gemini",
			relayFormat: types.RelayFormatGemini,
			body:        `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"get_current_weather","args":{"location":"Paris"}}}]}}]}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			start := time.Now()
			result := testResult{
				info: &relaycommon.RelayInfo{
					RelayFormat: test.relayFormat,
					StartTime:   start,
				},
				responseBody:    []byte(test.body),
				responseEndedAt: start.Add(300 * time.Millisecond),
			}
			summary := summarizeDetailedToolCall(result)
			require.Equal(t, detailedTestStatusPassed, summary.Status)
			require.Equal(t, detailedTestToolName, summary.FunctionName)
			require.True(t, summary.ArgumentsValid)
			require.Equal(t, "Paris", summary.Location)
			require.Equal(t, int64(300), summary.DurationMs)
		})
	}
}

func TestSummarizeDetailedToolCallValidationFailures(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantError string
		validJSON bool
	}{
		{
			name:      "missing tool call",
			body:      `{"choices":[{"message":{"content":"Paris is sunny"}}]}`,
			wantError: "does not contain a tool call",
		},
		{
			name:      "wrong function",
			body:      `{"choices":[{"message":{"tool_calls":[{"function":{"name":"other","arguments":"{\"location\":\"Paris\"}"}}]}}]}`,
			wantError: "unexpected tool name",
		},
		{
			name:      "invalid arguments",
			body:      `{"choices":[{"message":{"tool_calls":[{"function":{"name":"get_current_weather","arguments":"{bad}"}}]}}]}`,
			wantError: "not valid JSON",
		},
		{
			name:      "missing location",
			body:      `{"choices":[{"message":{"tool_calls":[{"function":{"name":"get_current_weather","arguments":"{}"}}]}}]}`,
			wantError: "non-empty location",
			validJSON: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := testResult{
				info:            &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI},
				responseBody:    []byte(test.body),
				responseEndedAt: time.Now(),
			}
			summary := summarizeDetailedToolCall(result)
			require.Equal(t, detailedTestStatusFailed, summary.Status)
			require.Contains(t, summary.Error, test.wantError)
			require.Equal(t, test.validJSON, summary.ArgumentsValid)
		})
	}
}

func TestDetailedRequestBuilders(t *testing.T) {
	channel := &model.Channel{}
	performance := buildDetailedPerformanceRequest("gpt-4o-mini", "", channel).(*dto.GeneralOpenAIRequest)
	require.True(t, *performance.Stream)
	require.True(t, performance.StreamOptions.IncludeUsage)
	require.Equal(t, uint(128), *performance.MaxTokens)
	require.Len(t, performance.Messages, 1)
	require.Greater(t, len(performance.Messages[0].StringContent()), 5000)

	tool := buildDetailedToolRequest("gpt-4o-mini", "", channel).(*dto.GeneralOpenAIRequest)
	require.False(t, *tool.Stream)
	require.Equal(t, "required", tool.ToolChoice)
	require.False(t, *tool.ParallelTooCalls)
	require.Len(t, tool.Tools, 1)
	require.Equal(t, detailedTestToolName, tool.Tools[0].Function.Name)
	require.Equal(t, uint(detailedToolCallOutputTokens), *tool.MaxTokens)

	responses := buildDetailedToolRequest("gpt-5-codex", "openai-response", channel).(*dto.OpenAIResponsesRequest)
	require.Equal(t, uint(detailedToolCallReasoningOutputTokens), *responses.MaxOutputTokens)
	require.Equal(t, detailedTestToolName, gjson.GetBytes(responses.Tools, "0.name").String())
	require.JSONEq(t, `"required"`, string(responses.ToolChoice))

	embedding := buildDetailedPerformanceRequest("text-embedding-3-small", "", channel)
	require.False(t, isDetailedTextRequest(embedding))
}

// 默认开启思考的模型无法靠模型名穷举识别，工具调用测试对所有模型统一放宽输出上限
func TestDetailedOutputTokens(t *testing.T) {
	tests := []struct {
		name            string
		model           string
		performance     uint
		toolCall        uint
		completionToken bool // 使用 max_completion_tokens 而非 max_tokens
	}{
		{name: "普通模型", model: "gpt-4o-mini", performance: 128, toolCall: 2048},
		{name: "默认开启思考但模型名无法识别", model: "glm-4.6", performance: 128, toolCall: 2048},
		{name: "o 系列", model: "o3-mini", performance: 512, toolCall: 4096, completionToken: true},
		{name: "gpt-5", model: "gpt-5", performance: 512, toolCall: 4096, completionToken: true},
		{name: "thinking", model: "qwen3-235b-a22b-thinking", performance: 512, toolCall: 2048},
		{name: "gemini", model: "gemini-2.5-pro", performance: 3000, toolCall: 3000},
	}

	channel := &model.Channel{}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			performance := buildDetailedPerformanceRequest(test.model, "", channel).(*dto.GeneralOpenAIRequest)
			tool := buildDetailedToolRequest(test.model, "", channel).(*dto.GeneralOpenAIRequest)
			if test.completionToken {
				require.Nil(t, performance.MaxTokens)
				require.Nil(t, tool.MaxTokens)
				require.Equal(t, test.performance, *performance.MaxCompletionTokens)
				require.Equal(t, test.toolCall, *tool.MaxCompletionTokens)
				return
			}
			require.Nil(t, performance.MaxCompletionTokens)
			require.Nil(t, tool.MaxCompletionTokens)
			require.Equal(t, test.performance, *performance.MaxTokens)
			require.Equal(t, test.toolCall, *tool.MaxTokens)
		})
	}
}

func TestDetailedResponsesOutputTokens(t *testing.T) {
	channel := &model.Channel{}
	performance := buildDetailedPerformanceRequest("gpt-4o", "openai-response", channel).(*dto.OpenAIResponsesRequest)
	require.Equal(t, uint(128), *performance.MaxOutputTokens)
	tool := buildDetailedToolRequest("gpt-4o", "openai-response", channel).(*dto.OpenAIResponsesRequest)
	require.Equal(t, uint(2048), *tool.MaxOutputTokens)

	codexPerformance := buildDetailedPerformanceRequest("gpt-5-codex", "openai-response", channel).(*dto.OpenAIResponsesRequest)
	require.Equal(t, uint(512), *codexPerformance.MaxOutputTokens)
	codexTool := buildDetailedToolRequest("codex-mini-latest", "openai-response", channel).(*dto.OpenAIResponsesRequest)
	require.Equal(t, uint(4096), *codexTool.MaxOutputTokens)
}

func TestDetailedPerformancePromptHasUniqueMarker(t *testing.T) {
	first := buildDetailedPerformancePrompt()
	second := buildDetailedPerformancePrompt()
	require.NotEqual(t, first, second)
	require.True(t, strings.Contains(first, "Unique test marker:"))

	// 标记必须位于参考材料之前：自动前缀缓存按公共前缀命中，
	// 放在末尾时参考材料仍会被缓存，连续测试测到的就不是冷启动 prefill
	require.True(t, strings.HasPrefix(first, "Unique test marker:"))
	require.Greater(t, strings.Index(first, "Reference material:"), 0)
	require.Greater(t, strings.Index(first, "Ignore the reference material"), 0)
	firstLine := strings.SplitN(first, "\n", 2)[0]
	require.NotEqual(t, firstLine, strings.SplitN(second, "\n", 2)[0])
}

func TestCombineDetailedTestStatus(t *testing.T) {
	passed, failed, skipped := detailedTestStatusPassed, detailedTestStatusFailed, detailedTestStatusSkipped
	require.Equal(t, passed, combineDetailedTestStatus(passed, passed))
	require.Equal(t, detailedTestStatusPartial, combineDetailedTestStatus(passed, failed))
	require.Equal(t, failed, combineDetailedTestStatus(failed, skipped))
	require.Equal(t, skipped, combineDetailedTestStatus(skipped, skipped))

	// skipped（未勾选 / 端点不适用 / 已取消）不参与统计，不会拉低总体状态
	require.Equal(t, passed, combineDetailedTestStatus(passed, skipped))
	require.Equal(t, passed, combineDetailedTestStatus(passed, passed, skipped, skipped, skipped, skipped))
	require.Equal(t, detailedTestStatusPartial, combineDetailedTestStatus(passed, passed, failed, skipped))
	require.Equal(t, detailedTestStatusPartial, combineDetailedTestStatus(passed, failed, failed, failed, failed))
	require.Equal(t, failed, combineDetailedTestStatus(failed, failed, skipped))
	require.Equal(t, skipped, combineDetailedTestStatus(skipped, skipped, skipped, skipped, skipped, skipped))
	require.Equal(t, skipped, combineDetailedTestStatus())
}

// newChannelDetailedTestResult 未勾选的子项标记为 skipped + not_selected，已勾选的子项在执行前为 failed
func TestNewChannelDetailedTestResultSelection(t *testing.T) {
	selected, err := normalizeDetailedTestItems([]string{detailedTestItemToolCall, detailedTestItemAudio})
	require.NoError(t, err)
	result := newChannelDetailedTestResult("gpt-4o-mini", "openai", selected)

	require.Equal(t, detailedTestStatusSkipped, result.Performance.Status)
	require.Equal(t, detailedReasonNotSelected, result.Performance.FailureReason)
	// 工具调用已勾选：执行前保持 failed，且没有跳过原因
	require.Equal(t, detailedTestStatusFailed, result.ToolCall.Status)
	require.Empty(t, result.ToolCall.FailureReason)
	require.Equal(t, detailedTestToolName, result.ToolCall.ExpectedFunction)
	for _, item := range detailedTestModalityItems {
		summary := result.Multimodal.item(item)
		require.NotNil(t, summary, item)
		if item == detailedTestItemAudio {
			require.Equal(t, detailedTestStatusFailed, summary.Status)
			require.Empty(t, summary.FailureReason)
			continue
		}
		require.Equal(t, detailedTestStatusSkipped, summary.Status, item)
		require.Equal(t, detailedReasonNotSelected, summary.FailureReason, item)
		require.Equal(t, detailedTestNotSelectedMessage, summary.Error, item)
	}
	require.Nil(t, result.Multimodal.item("hologram"))
	require.Equal(t, "unavailable", result.Performance.UsageSource)
}

// 端点不适用详细测试时，全部子项（含多模态）都应为 skipped + unsupported_endpoint
func TestSkipDetailedTestMarksEveryItem(t *testing.T) {
	selected, err := normalizeDetailedTestItems(nil)
	require.NoError(t, err)
	result := newChannelDetailedTestResult("gpt-4o-mini", "openai", selected)
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test/1/detailed", nil)
	skipDetailedTest(ginContext, &result, 1500*time.Millisecond)

	require.Equal(t, detailedTestStatusSkipped, result.Status)
	require.Equal(t, int64(1500), result.TotalDurationMs)
	statuses := append([]string{result.Performance.Status, result.ToolCall.Status}, result.Multimodal.statuses()...)
	for _, status := range statuses {
		require.Equal(t, detailedTestStatusSkipped, status)
	}
	require.Equal(t, detailedReasonUnsupportedEndpoint, result.Performance.FailureReason)
	require.Equal(t, detailedReasonUnsupportedEndpoint, result.Multimodal.Video.FailureReason)
}

func TestSummarizeDetailedToolCallReportsTruncation(t *testing.T) {
	tests := []struct {
		name        string
		relayFormat types.RelayFormat
		body        string
	}{
		{
			name:        "openai finish_reason length",
			relayFormat: types.RelayFormatOpenAI,
			body:        `{"choices":[{"message":{"role":"assistant","content":null},"finish_reason":"length"}]}`,
		},
		{
			name:        "responses incomplete",
			relayFormat: types.RelayFormatOpenAIResponses,
			body:        `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`,
		},
		{
			name:        "claude stop_reason max_tokens",
			relayFormat: types.RelayFormatClaude,
			body:        `{"content":[{"type":"text","text":"Let me think"}],"stop_reason":"max_tokens"}`,
		},
		{
			name:        "gemini finishReason MAX_TOKENS",
			relayFormat: types.RelayFormatGemini,
			body:        `{"candidates":[{"content":{"role":"model"},"finishReason":"MAX_TOKENS"}]}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := testResult{
				info:            &relaycommon.RelayInfo{RelayFormat: test.relayFormat},
				responseBody:    []byte(test.body),
				responseEndedAt: time.Now(),
			}
			summary := summarizeDetailedToolCall(result)
			require.Equal(t, detailedTestStatusFailed, summary.Status)
			require.Equal(t, detailedTestTruncatedError, summary.Error)
			require.False(t, summary.ArgumentsValid)
		})
	}
}

func TestSummarizeDetailedToolCallDoesNotMisreportOtherIncompleteReasons(t *testing.T) {
	result := testResult{
		info:            &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses},
		responseBody:    []byte(`{"status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[]}`),
		responseEndedAt: time.Now(),
	}
	summary := summarizeDetailedToolCall(result)
	require.Equal(t, detailedTestStatusFailed, summary.Status)
	require.NotEqual(t, detailedTestTruncatedError, summary.Error)
	require.Contains(t, summary.Error, "does not contain a tool call")
}

func TestSummarizeDetailedToolCallReportsTruncatedArguments(t *testing.T) {
	// 截断发生在工具参数中途：参数 JSON 不完整，应归因于 token 上限而非“参数非法”
	result := testResult{
		info:            &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI},
		responseBody:    []byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"get_current_weather","arguments":"{\"location\":"}}]},"finish_reason":"length"}]}`),
		responseEndedAt: time.Now(),
	}
	summary := summarizeDetailedToolCall(result)
	require.Equal(t, detailedTestStatusFailed, summary.Status)
	require.Equal(t, detailedTestTruncatedError, summary.Error)
	require.Equal(t, detailedTestToolName, summary.FunctionName)
	require.False(t, summary.ArgumentsValid)
}

func TestSummarizeDetailedPerformanceReportsChunkErrors(t *testing.T) {
	start := time.Now()
	streamStatus := relaycommon.NewStreamStatus()
	streamStatus.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	streamStatus.RecordError("unexpected end of JSON input")
	observer := newDetailedStreamObserver()
	observer.firstTokenAt = start.Add(100 * time.Millisecond)
	result := testResult{
		info:            &relaycommon.RelayInfo{StartTime: start, StreamStatus: streamStatus},
		responseEndedAt: start.Add(time.Second),
	}

	summary := summarizeDetailedPerformance(result, observer)
	require.Equal(t, detailedTestStatusFailed, summary.Status)
	require.Contains(t, summary.Error, "some chunks failed to process")
	require.Contains(t, summary.Error, "soft_errors=1")
}
