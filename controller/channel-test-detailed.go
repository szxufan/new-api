package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/tidwall/gjson"
)

const (
	detailedTestStatusPassed  = "passed"
	detailedTestStatusPartial = "partial"
	detailedTestStatusFailed  = "failed"
	detailedTestStatusSkipped = "skipped"

	detailedTestToolName      = "get_current_weather"
	detailedTestSubTimeout    = 90 * time.Second
	detailedTestUsageAdapter  = "adapter"
	detailedTestUsageEstimate = "estimated"

	detailedTestTruncatedError = "output was cut off by the max_tokens limit before the tool call completed"

	// 各子测试的输出 token 上限。
	// 性能测试只需少量可见 token（打印 1~60 约需 100 token）。
	// 工具调用本身只需几十 token，但默认开启思考的模型（GLM-4.5+、Qwen3、Kimi K2 等）会先消耗思考 token，
	// 且难以靠模型名穷举识别，因此对所有模型统一放宽；只有真正在思考的模型才会用到这部分额度。
	// 2048 是各家模型普遍支持的输出上限，再高可能被上游以超出模型上限直接拒绝；
	// 仍被截断时会明确提示为 token 上限截断。
	detailedPerformanceOutputTokens          = 128
	detailedPerformanceReasoningOutputTokens = 512
	detailedToolCallOutputTokens             = 2048
	detailedToolCallReasoningOutputTokens    = 4096
	// Gemini 的思考 token 计入 max_tokens，沿用渠道测试的既有上限
	detailedGeminiOutputTokens = 3000
)

type channelDetailedTestRequest struct {
	Model        string `json:"model"`
	EndpointType string `json:"endpoint_type"`
}

type detailedPerformanceResult struct {
	Status                 string   `json:"status"`
	Error                  string   `json:"error,omitempty"`
	ErrorCode              string   `json:"error_code,omitempty"`
	FirstEventMs           *int64   `json:"first_event_ms"`
	FirstTokenMs           *int64   `json:"first_token_ms"`
	GenerationMs           *int64   `json:"generation_ms"`
	TotalDurationMs        int64    `json:"total_duration_ms"`
	PromptTokens           int      `json:"prompt_tokens"`
	CompletionTokens       int      `json:"completion_tokens"`
	PrefillTokensPerSecond *float64 `json:"prefill_tokens_per_second"`
	DecodeTokensPerSecond  *float64 `json:"decode_tokens_per_second"`
	UsageSource            string   `json:"usage_source"`
	StreamEndReason        string   `json:"stream_end_reason,omitempty"`
}

type detailedToolCallResult struct {
	Status           string `json:"status"`
	Error            string `json:"error,omitempty"`
	ErrorCode        string `json:"error_code,omitempty"`
	DurationMs       int64  `json:"duration_ms"`
	ExpectedFunction string `json:"expected_function"`
	FunctionName     string `json:"function_name,omitempty"`
	Arguments        string `json:"arguments,omitempty"`
	ArgumentsValid   bool   `json:"arguments_valid"`
	Location         string `json:"location,omitempty"`
}

type channelDetailedTestResult struct {
	Model           string                    `json:"model"`
	UpstreamModel   string                    `json:"upstream_model,omitempty"`
	EndpointType    string                    `json:"endpoint_type,omitempty"`
	Status          string                    `json:"status"`
	TotalDurationMs int64                     `json:"total_duration_ms"`
	Performance     detailedPerformanceResult `json:"performance"`
	ToolCall        detailedToolCallResult    `json:"tool_call"`
}

type detailedStreamObserver struct {
	mu           sync.Mutex
	relayFormat  types.RelayFormat
	firstTokenAt time.Time
}

func newDetailedStreamObserver() *detailedStreamObserver {
	return &detailedStreamObserver{}
}

func (o *detailedStreamObserver) SetRelayFormat(relayFormat types.RelayFormat) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.relayFormat = relayFormat
}

func (o *detailedStreamObserver) WrapResponseWriter(writer http.ResponseWriter) http.ResponseWriter {
	return &detailedObservedResponseWriter{ResponseWriter: writer, observer: o}
}

func (o *detailedStreamObserver) FirstTokenAt() time.Time {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.firstTokenAt
}

func (o *detailedStreamObserver) consume(writer *detailedObservedResponseWriter, chunk string, observedAt time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	writer.pending += chunk
	for {
		lineEnd := strings.IndexByte(writer.pending, '\n')
		if lineEnd < 0 {
			return
		}
		line := strings.TrimSpace(writer.pending[:lineEnd])
		writer.pending = writer.pending[lineEnd+1:]
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		if o.firstTokenAt.IsZero() && helper.HasMeaningfulStreamContent(payload, o.relayFormat) {
			o.firstTokenAt = observedAt
		}
	}
}

type detailedObservedResponseWriter struct {
	http.ResponseWriter
	observer *detailedStreamObserver
	pending  string
}

func (w *detailedObservedResponseWriter) Write(data []byte) (int, error) {
	w.observer.consume(w, string(data), time.Now())
	return w.ResponseWriter.Write(data)
}

func (w *detailedObservedResponseWriter) WriteString(data string) (int, error) {
	w.observer.consume(w, data, time.Now())
	if writer, ok := w.ResponseWriter.(interface{ WriteString(string) (int, error) }); ok {
		return writer.WriteString(data)
	}
	return w.ResponseWriter.Write([]byte(data))
}

func (w *detailedObservedResponseWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// TestChannelDetailed 执行独立的流式性能测试和非流式工具调用测试。
func TestChannelDetailed(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 服务端请求的 Body 永不为 nil（无请求体时为 http.NoBody），空请求体视为全部使用默认值
	var request channelDetailedTestRequest
	if c.Request.Body != nil {
		if err = common.DecodeJson(c.Request.Body, &request); err != nil && !errors.Is(err, io.EOF) {
			common.ApiError(c, err)
			return
		}
	}
	channel, err := model.CacheGetChannel(channelId)
	if err != nil {
		channel, err = model.GetChannelById(channelId, true)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	testUserID, err := resolveChannelTestUserID(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	startedAt := time.Now()
	testModel := resolveChannelTestModel(channel, request.Model)
	endpointType := normalizeChannelTestEndpoint(channel, testModel, request.EndpointType)
	result := channelDetailedTestResult{
		Model:        testModel,
		EndpointType: endpointType,
		Status:       detailedTestStatusFailed,
		Performance: detailedPerformanceResult{
			Status:      detailedTestStatusFailed,
			UsageSource: "unavailable",
		},
		ToolCall: detailedToolCallResult{
			Status:           detailedTestStatusFailed,
			ExpectedFunction: detailedTestToolName,
		},
	}

	// realtime 端点会退回默认的文本请求类型，但实际走 WebSocket 往返，无法按流式/工具调用口径度量
	if endpointType == string(constant.EndpointTypeRealtime) {
		skipDetailedTest(c, &result, time.Since(startedAt))
		return
	}
	performanceRequest := buildDetailedPerformanceRequest(testModel, endpointType, channel)
	toolRequest := buildDetailedToolRequest(testModel, endpointType, channel)
	if !isDetailedTextRequest(performanceRequest) || !isDetailedTextRequest(toolRequest) {
		skipDetailedTest(c, &result, time.Since(startedAt))
		return
	}

	observer := newDetailedStreamObserver()
	performanceContext, performanceCancel := context.WithTimeout(c.Request.Context(), detailedTestSubTimeout)
	performanceTestResult := runChannelTest(channel, testUserID, testModel, endpointType, true, channelTestOptions{
		requestContext: performanceContext,
		buildRequest:   staticChannelTestRequest(performanceRequest),
		observer:       observer,
		logContent:     "详细性能测试",
	})
	performanceCancel()
	result.Performance = summarizeDetailedPerformance(performanceTestResult, observer)
	if performanceTestResult.info != nil {
		result.UpstreamModel = performanceTestResult.info.UpstreamModelName
	}

	if c.Request.Context().Err() != nil {
		result.ToolCall.Status = detailedTestStatusSkipped
		result.ToolCall.Error = "detailed test was canceled"
	} else {
		toolContext, toolCancel := context.WithTimeout(c.Request.Context(), detailedTestSubTimeout)
		toolTestResult := runChannelTest(channel, testUserID, testModel, endpointType, false, channelTestOptions{
			requestContext:     toolContext,
			buildRequest:       staticChannelTestRequest(toolRequest),
			logContent:         "工具调用测试",
			retainResponseBody: true,
		})
		toolCancel()
		result.ToolCall = summarizeDetailedToolCall(toolTestResult)
		if result.UpstreamModel == "" && toolTestResult.info != nil {
			result.UpstreamModel = toolTestResult.info.UpstreamModelName
		}
	}

	result.Status = combineDetailedTestStatus(result.Performance.Status, result.ToolCall.Status)
	result.TotalDurationMs = time.Since(startedAt).Milliseconds()
	common.ApiSuccess(c, result)
}

// skipDetailedTest 以“已跳过”返回结果：该端点不适用流式性能与工具调用测试
func skipDetailedTest(c *gin.Context, result *channelDetailedTestResult, elapsed time.Duration) {
	const reason = "detailed test only supports text generation endpoints"
	result.Status = detailedTestStatusSkipped
	result.Performance.Status = detailedTestStatusSkipped
	result.Performance.Error = reason
	result.ToolCall.Status = detailedTestStatusSkipped
	result.ToolCall.Error = reason
	result.TotalDurationMs = elapsed.Milliseconds()
	common.ApiSuccess(c, result)
}

func staticChannelTestRequest(request dto.Request) channelTestRequestBuilder {
	return func(string, string, *model.Channel, bool) dto.Request {
		return request
	}
}

func isDetailedTextRequest(request dto.Request) bool {
	switch request.(type) {
	case *dto.GeneralOpenAIRequest, *dto.OpenAIResponsesRequest:
		return true
	default:
		return false
	}
}

func buildDetailedPerformanceRequest(modelName, endpointType string, channel *model.Channel) dto.Request {
	request := buildTestRequest(modelName, endpointType, channel, true)
	prompt := buildDetailedPerformancePrompt()
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		req.Messages = []dto.Message{{Role: "user", Content: prompt}}
		req.Stream = lo.ToPtr(true)
		req.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
		setDetailedGeneralMaxTokens(req, resolveDetailedOutputTokens(modelName).performance)
	case *dto.OpenAIResponsesRequest:
		req.Input = detailedResponsesInput(prompt)
		req.Stream = lo.ToPtr(true)
		req.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
		req.MaxOutputTokens = lo.ToPtr(resolveDetailedResponsesOutputTokens(modelName).performance)
	}
	return request
}

func buildDetailedToolRequest(modelName, endpointType string, channel *model.Channel) dto.Request {
	request := buildTestRequest(modelName, endpointType, channel, false)
	const prompt = "Call the get_current_weather tool for Paris. Do not answer with plain text."
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		req.Messages = []dto.Message{{Role: "user", Content: prompt}}
		req.Stream = lo.ToPtr(false)
		req.StreamOptions = nil
		req.Tools = []dto.ToolCallRequest{{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:        detailedTestToolName,
				Description: "Get the current weather for a location.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"location": map[string]any{
							"type":        "string",
							"description": "City name, for example Paris.",
						},
					},
					"required":             []string{"location"},
					"additionalProperties": false,
				},
			},
		}}
		req.ToolChoice = "required"
		req.ParallelTooCalls = lo.ToPtr(false)
		setDetailedGeneralMaxTokens(req, resolveDetailedOutputTokens(modelName).toolCall)
	case *dto.OpenAIResponsesRequest:
		req.Input = detailedResponsesInput(prompt)
		req.Stream = lo.ToPtr(false)
		req.StreamOptions = nil
		req.MaxOutputTokens = lo.ToPtr(resolveDetailedResponsesOutputTokens(modelName).toolCall)
		req.Tools = json.RawMessage(`[{"type":"function","name":"get_current_weather","description":"Get the current weather for a location.","parameters":{"type":"object","properties":{"location":{"type":"string","description":"City name, for example Paris."}},"required":["location"],"additionalProperties":false},"strict":false}]`)
		req.ToolChoice = json.RawMessage(`"required"`)
		req.ParallelToolCalls = json.RawMessage(`false`)
	}
	return request
}

// detailedOutputTokens 两个子测试各自的输出 token 上限
type detailedOutputTokens struct {
	performance uint
	toolCall    uint
}

// resolveDetailedOutputTokens 按模型确定两个子测试的输出 token 上限。
// o 系列 / gpt-5 的推理 token 计入输出上限且对外不可见，性能测试也需要更多余量才能看到首个可见 token。
func resolveDetailedOutputTokens(modelName string) detailedOutputTokens {
	modelName = strings.ToLower(modelName)
	switch {
	case dto.IsOpenAIReasoningOModel(modelName) || dto.IsOpenAIGPT5Model(modelName):
		return detailedOutputTokens{
			performance: detailedPerformanceReasoningOutputTokens,
			toolCall:    detailedToolCallReasoningOutputTokens,
		}
	case strings.Contains(modelName, "gemini"):
		return detailedOutputTokens{
			performance: detailedGeminiOutputTokens,
			toolCall:    detailedGeminiOutputTokens,
		}
	case strings.Contains(modelName, "thinking"):
		return detailedOutputTokens{
			performance: detailedPerformanceReasoningOutputTokens,
			toolCall:    detailedToolCallOutputTokens,
		}
	default:
		return detailedOutputTokens{
			performance: detailedPerformanceOutputTokens,
			toolCall:    detailedToolCallOutputTokens,
		}
	}
}

// resolveDetailedResponsesOutputTokens Responses 接口的 codex 系列同属推理模型
// （推理 token 计入 max_output_tokens），按 o 系列 / gpt-5 的上限处理
func resolveDetailedResponsesOutputTokens(modelName string) detailedOutputTokens {
	if strings.Contains(strings.ToLower(modelName), "codex") {
		return detailedOutputTokens{
			performance: detailedPerformanceReasoningOutputTokens,
			toolCall:    detailedToolCallReasoningOutputTokens,
		}
	}
	return resolveDetailedOutputTokens(modelName)
}

// setDetailedGeneralMaxTokens 设置输出 token 上限；o 系列 / gpt-5 只接受 max_completion_tokens
func setDetailedGeneralMaxTokens(request *dto.GeneralOpenAIRequest, maxTokens uint) {
	request.MaxTokens = nil
	request.MaxCompletionTokens = nil
	modelName := strings.ToLower(request.Model)
	if dto.IsOpenAIReasoningOModel(modelName) || dto.IsOpenAIGPT5Model(modelName) {
		request.MaxCompletionTokens = lo.ToPtr(maxTokens)
		return
	}
	request.MaxTokens = lo.ToPtr(maxTokens)
}

func detailedResponsesInput(prompt string) json.RawMessage {
	input, _ := common.Marshal([]map[string]any{{"role": "user", "content": prompt}})
	return input
}

// buildDetailedPerformancePrompt 性能测试提示词：约 1.3K token 的参考材料用于让 prefill 可度量。
// 唯一标记必须放在开头：OpenAI / Anthropic / Gemini / DeepSeek 的自动前缀缓存按公共前缀命中，
// 放在末尾时参考材料仍是可缓存的公共前缀，连续测试会得到偏低的 TTFT 和偏高的 Prefill 速度。
func buildDetailedPerformancePrompt() string {
	const paragraph = "Reliable infrastructure depends on clear interfaces, observable behavior, careful retries, and measurements taken under comparable conditions. "
	material := strings.Repeat(paragraph, 40)
	return fmt.Sprintf("Unique test marker: %s\nReference material:\n%s\nIgnore the reference material for your answer. Print the integers from 1 to 60 in order, separated by spaces, without explanations.", common.GetRandomString(8), material)
}

func summarizeDetailedPerformance(result testResult, observer *detailedStreamObserver) detailedPerformanceResult {
	summary := detailedPerformanceResult{
		Status:      detailedTestStatusPassed,
		UsageSource: result.usageSource,
	}
	if result.usage != nil {
		summary.PromptTokens = result.usage.PromptTokens
		summary.CompletionTokens = result.usage.CompletionTokens
	}
	if result.info != nil {
		summary.TotalDurationMs = durationMilliseconds(result.info.StartTime, result.responseEndedAt)
		if result.info.HasSendResponse() {
			summary.FirstEventMs = durationPointer(result.info.StartTime, result.info.FirstResponseTime)
		}
		if result.info.StreamStatus != nil {
			summary.StreamEndReason = string(result.info.StreamStatus.EndReason)
		}
	}
	firstTokenAt := observer.FirstTokenAt()
	if result.info != nil && !firstTokenAt.IsZero() {
		summary.FirstTokenMs = durationPointer(result.info.StartTime, firstTokenAt)
		summary.GenerationMs = durationPointer(firstTokenAt, result.responseEndedAt)
	}
	if summary.FirstTokenMs != nil && *summary.FirstTokenMs > 0 && summary.PromptTokens > 0 {
		value := float64(summary.PromptTokens) / (float64(*summary.FirstTokenMs) / 1000)
		summary.PrefillTokensPerSecond = &value
	}
	if summary.GenerationMs != nil && *summary.GenerationMs > 0 && summary.CompletionTokens > 0 {
		value := float64(summary.CompletionTokens) / (float64(*summary.GenerationMs) / 1000)
		summary.DecodeTokensPerSecond = &value
	}

	if result.localErr != nil || result.newAPIError != nil {
		summary.Status = detailedTestStatusFailed
		summary.Error, summary.ErrorCode = detailedTestError(result)
		return summary
	}
	if summary.FirstTokenMs == nil {
		summary.Status = detailedTestStatusFailed
		summary.Error = "stream completed without a meaningful content token"
		return summary
	}
	if result.info == nil || result.info.StreamStatus == nil {
		summary.Status = detailedTestStatusFailed
		summary.Error = "stream end status is unavailable"
		return summary
	}
	if !result.info.StreamStatus.IsNormalEnd() {
		summary.Status = detailedTestStatusFailed
		summary.Error = fmt.Sprintf("stream did not end normally: %s", result.info.StreamStatus.Summary())
		return summary
	}
	if result.info.StreamStatus.HasErrors() {
		summary.Status = detailedTestStatusFailed
		summary.Error = fmt.Sprintf("stream ended normally but some chunks failed to process: %s", result.info.StreamStatus.Summary())
	}
	return summary
}

func summarizeDetailedToolCall(result testResult) detailedToolCallResult {
	summary := detailedToolCallResult{
		Status:           detailedTestStatusPassed,
		ExpectedFunction: detailedTestToolName,
	}
	if result.info != nil {
		summary.DurationMs = durationMilliseconds(result.info.StartTime, result.responseEndedAt)
	}
	if result.localErr != nil || result.newAPIError != nil {
		summary.Status = detailedTestStatusFailed
		summary.Error, summary.ErrorCode = detailedTestError(result)
		return summary
	}
	if result.info == nil {
		summary.Status = detailedTestStatusFailed
		summary.Error = "relay information is unavailable"
		return summary
	}

	observation, err := extractDetailedToolCall(result.responseBody, result.info.RelayFormat)
	summary.FunctionName = observation.name
	summary.Arguments = observation.arguments
	truncated := detailedToolCallTruncated(result.responseBody, result.info.RelayFormat)
	if err != nil {
		summary.Status = detailedTestStatusFailed
		summary.Error = err.Error()
		if truncated {
			summary.Error = detailedTestTruncatedError
		}
		return summary
	}
	if observation.name != detailedTestToolName {
		summary.Status = detailedTestStatusFailed
		summary.Error = fmt.Sprintf("unexpected tool name: %s", observation.name)
		return summary
	}
	var arguments map[string]any
	if err = common.UnmarshalJsonStr(observation.arguments, &arguments); err != nil {
		summary.Status = detailedTestStatusFailed
		summary.Error = fmt.Sprintf("tool arguments are not valid JSON: %v", err)
		if truncated {
			summary.Error = detailedTestTruncatedError
		}
		return summary
	}
	summary.ArgumentsValid = true
	location, _ := arguments["location"].(string)
	summary.Location = strings.TrimSpace(location)
	if summary.Location == "" {
		summary.Status = detailedTestStatusFailed
		summary.Error = "tool arguments do not contain a non-empty location"
	}
	return summary
}

type detailedToolObservation struct {
	name      string
	arguments string
}

func extractDetailedToolCall(responseBody []byte, relayFormat types.RelayFormat) (detailedToolObservation, error) {
	var observation detailedToolObservation
	switch relayFormat {
	case types.RelayFormatOpenAI:
		call := gjson.GetBytes(responseBody, "choices.0.message.tool_calls.0")
		if !call.Exists() {
			return observation, errors.New("response does not contain a tool call")
		}
		observation.name = call.Get("function.name").String()
		observation.arguments = jsonResultText(call.Get("function.arguments"))
	case types.RelayFormatOpenAIResponses:
		for _, item := range gjson.GetBytes(responseBody, "output").Array() {
			if item.Get("type").String() != "function_call" {
				continue
			}
			observation.name = item.Get("name").String()
			observation.arguments = jsonResultText(item.Get("arguments"))
			break
		}
	case types.RelayFormatClaude:
		for _, block := range gjson.GetBytes(responseBody, "content").Array() {
			if block.Get("type").String() != "tool_use" {
				continue
			}
			observation.name = block.Get("name").String()
			observation.arguments = jsonResultText(block.Get("input"))
			break
		}
	case types.RelayFormatGemini:
		for _, candidate := range gjson.GetBytes(responseBody, "candidates").Array() {
			for _, part := range candidate.Get("content.parts").Array() {
				call := part.Get("functionCall")
				if !call.Exists() {
					continue
				}
				observation.name = call.Get("name").String()
				observation.arguments = jsonResultText(call.Get("args"))
				break
			}
			if observation.name != "" {
				break
			}
		}
	default:
		return observation, fmt.Errorf("tool call parsing is not supported for relay format %s", relayFormat)
	}
	if observation.name == "" {
		return observation, errors.New("response does not contain a tool call")
	}
	return observation, nil
}

func jsonResultText(value gjson.Result) string {
	if value.Type == gjson.String {
		return value.String()
	}
	return value.Raw
}

// detailedToolCallTruncated 判断非流式响应是否因输出 token 上限被截断。
// 思考特别长的推理类模型仍可能在产出工具调用前就被截断，
// 此时按“未包含工具调用”报错会误导使用者，需单独说明。
func detailedToolCallTruncated(responseBody []byte, relayFormat types.RelayFormat) bool {
	switch relayFormat {
	case types.RelayFormatOpenAI:
		return gjson.GetBytes(responseBody, "choices.0.finish_reason").String() == "length"
	case types.RelayFormatOpenAIResponses:
		return gjson.GetBytes(responseBody, "status").String() == "incomplete" &&
			gjson.GetBytes(responseBody, "incomplete_details.reason").String() == "max_output_tokens"
	case types.RelayFormatClaude:
		return gjson.GetBytes(responseBody, "stop_reason").String() == "max_tokens"
	case types.RelayFormatGemini:
		return gjson.GetBytes(responseBody, "candidates.0.finishReason").String() == "MAX_TOKENS"
	default:
		return false
	}
}

func detailedTestError(result testResult) (message, code string) {
	if result.localErr != nil {
		message = result.localErr.Error()
	} else if result.newAPIError != nil {
		message = result.newAPIError.Error()
	}
	if result.newAPIError != nil {
		code = string(result.newAPIError.GetErrorCode())
	}
	return message, code
}

func durationMilliseconds(start, end time.Time) int64 {
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return 0
	}
	return end.Sub(start).Milliseconds()
}

func durationPointer(start, end time.Time) *int64 {
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return nil
	}
	value := end.Sub(start).Milliseconds()
	return &value
}

func combineDetailedTestStatus(performanceStatus, toolStatus string) string {
	if performanceStatus == detailedTestStatusPassed && toolStatus == detailedTestStatusPassed {
		return detailedTestStatusPassed
	}
	if performanceStatus == detailedTestStatusSkipped && toolStatus == detailedTestStatusSkipped {
		return detailedTestStatusSkipped
	}
	if performanceStatus == detailedTestStatusPassed || toolStatus == detailedTestStatusPassed {
		return detailedTestStatusPartial
	}
	return detailedTestStatusFailed
}
