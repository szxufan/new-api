package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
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

	detailedTestNotSelectedMessage = "detailed test item was not selected"
	detailedTestCanceledMessage    = "detailed test was canceled"

	// 模型回答在结果中保留的最大字符数
	detailedTestResponseTextLimit = 500
)

// 详细测试的子项名称，同时也是 API 的 tests 取值
const (
	detailedTestItemPerformance = "performance"
	detailedTestItemToolCall    = "tool_call"
	detailedTestItemImage       = "image"
	detailedTestItemPDF         = "pdf"
	detailedTestItemAudio       = "audio"
	detailedTestItemVideo       = "video"
)

// detailedTestItems 全部子项及其执行顺序
var detailedTestItems = []string{
	detailedTestItemPerformance,
	detailedTestItemToolCall,
	detailedTestItemImage,
	detailedTestItemPDF,
	detailedTestItemAudio,
	detailedTestItemVideo,
}

// detailedTestDefaultItems 未指定 tests 时执行的子项。
// PDF / 音频 / 视频只有少数模型支持，默认不勾选，避免总体状态恒为“部分通过”。
var detailedTestDefaultItems = []string{
	detailedTestItemPerformance,
	detailedTestItemToolCall,
	detailedTestItemImage,
}

// detailedTestModalityItems 多模态子项（按执行顺序）
var detailedTestModalityItems = []string{
	detailedTestItemImage,
	detailedTestItemPDF,
	detailedTestItemAudio,
	detailedTestItemVideo,
}

// failure_reason：子项未通过或被跳过的归类，供前端给出针对性说明
const (
	detailedReasonNotSelected         = "not_selected"
	detailedReasonUnsupportedEndpoint = "unsupported_endpoint"
	detailedReasonCanceled            = "canceled"
	detailedReasonUpstreamError       = "upstream_error"
	detailedReasonAnswerMismatch      = "answer_mismatch"
	detailedReasonEmptyResponse       = "empty_response"
	detailedReasonTruncated           = "truncated"
)

type channelDetailedTestRequest struct {
	Model        string `json:"model"`
	EndpointType string `json:"endpoint_type"`
	// Tests 选中的子项；省略时执行 detailedTestDefaultItems
	Tests []string `json:"tests"`
}

type detailedPerformanceResult struct {
	Status                 string   `json:"status"`
	Error                  string   `json:"error,omitempty"`
	ErrorCode              string   `json:"error_code,omitempty"`
	FailureReason          string   `json:"failure_reason,omitempty"`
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
	FailureReason    string `json:"failure_reason,omitempty"`
	DurationMs       int64  `json:"duration_ms"`
	ExpectedFunction string `json:"expected_function"`
	FunctionName     string `json:"function_name,omitempty"`
	Arguments        string `json:"arguments,omitempty"`
	ArgumentsValid   bool   `json:"arguments_valid"`
	Location         string `json:"location,omitempty"`
}

// detailedModalityResult 多模态子项的结果：一次非流式请求，校验模型是否真正读取了媒体内容
type detailedModalityResult struct {
	Status        string `json:"status"`
	Error         string `json:"error,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	FailureReason string `json:"failure_reason,omitempty"`
	DurationMs    int64  `json:"duration_ms"`
	Question      string `json:"question,omitempty"`
	Expected      string `json:"expected,omitempty"`
	ResponseText  string `json:"response_text,omitempty"`
	// ImageURL 仅图片子项：发给模型的测试图片（data URL），供前端预览
	ImageURL string `json:"image_url,omitempty"`
}

type detailedMultimodalResult struct {
	Image detailedModalityResult `json:"image"`
	PDF   detailedModalityResult `json:"pdf"`
	Audio detailedModalityResult `json:"audio"`
	Video detailedModalityResult `json:"video"`
}

// item 按子项名称返回对应结果；名称非法时返回 nil
func (m *detailedMultimodalResult) item(item string) *detailedModalityResult {
	switch item {
	case detailedTestItemImage:
		return &m.Image
	case detailedTestItemPDF:
		return &m.PDF
	case detailedTestItemAudio:
		return &m.Audio
	case detailedTestItemVideo:
		return &m.Video
	}
	return nil
}

func (m *detailedMultimodalResult) statuses() []string {
	return []string{m.Image.Status, m.PDF.Status, m.Audio.Status, m.Video.Status}
}

type channelDetailedTestResult struct {
	Model           string                    `json:"model"`
	UpstreamModel   string                    `json:"upstream_model,omitempty"`
	EndpointType    string                    `json:"endpoint_type,omitempty"`
	Status          string                    `json:"status"`
	TotalDurationMs int64                     `json:"total_duration_ms"`
	Performance     detailedPerformanceResult `json:"performance"`
	ToolCall        detailedToolCallResult    `json:"tool_call"`
	Multimodal      detailedMultimodalResult  `json:"multimodal"`
}

// markSkipped 把子项标记为跳过并记录原因
func (r *detailedPerformanceResult) markSkipped(reason, message string) {
	r.Status = detailedTestStatusSkipped
	r.FailureReason = reason
	r.Error = message
}

func (r *detailedToolCallResult) markSkipped(reason, message string) {
	r.Status = detailedTestStatusSkipped
	r.FailureReason = reason
	r.Error = message
}

func (r *detailedModalityResult) markSkipped(reason, message string) {
	r.Status = detailedTestStatusSkipped
	r.FailureReason = reason
	r.Error = message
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

// TestChannelDetailed 按请求的 tests 顺序执行各子项：流式性能、非流式工具调用、
// 图片 / PDF / 音频 / 视频输入。各子项相互独立，某一项失败不会阻止后续子项；
// 客户端取消后，剩余子项标记为已取消而不再发起上游请求。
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
	selected, err := normalizeDetailedTestItems(request.Tests)
	if err != nil {
		common.ApiError(c, err)
		return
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
	result := newChannelDetailedTestResult(testModel, endpointType, selected)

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

	runner := detailedTestRunner{
		ginContext: c,
		channel:    channel,
		userID:     testUserID,
		model:      testModel,
		endpoint:   endpointType,
		result:     &result,
	}
	if selected[detailedTestItemPerformance] {
		if runner.canceled() {
			result.Performance.markSkipped(detailedReasonCanceled, detailedTestCanceledMessage)
		} else {
			observer := newDetailedStreamObserver()
			performanceTestResult := runner.run(true, "详细性能测试", performanceRequest, channelTestOptions{observer: observer})
			result.Performance = summarizeDetailedPerformance(performanceTestResult, observer)
		}
	}
	if selected[detailedTestItemToolCall] {
		if runner.canceled() {
			result.ToolCall.markSkipped(detailedReasonCanceled, detailedTestCanceledMessage)
		} else {
			toolTestResult := runner.run(false, "工具调用测试", toolRequest, channelTestOptions{retainResponseBody: true})
			result.ToolCall = summarizeDetailedToolCall(toolTestResult)
		}
	}
	for _, item := range detailedTestModalityItems {
		// 未勾选的子项在初始化时已标记为 not_selected
		if !selected[item] {
			continue
		}
		summary := result.Multimodal.item(item)
		if runner.canceled() {
			summary.markSkipped(detailedReasonCanceled, detailedTestCanceledMessage)
			continue
		}
		fixture, err := newDetailedModalityFixture(item, newDetailedTestRand())
		if err != nil {
			summary.Status = detailedTestStatusFailed
			summary.Error = err.Error()
			continue
		}
		modalityRequest := buildDetailedModalityRequest(fixture, testModel, endpointType, channel)
		modalityTestResult := runner.run(false, detailedModalityLogContent(item), modalityRequest, channelTestOptions{retainResponseBody: true})
		*summary = summarizeDetailedModality(modalityTestResult, fixture)
	}

	result.Status = combineDetailedTestStatus(append([]string{result.Performance.Status, result.ToolCall.Status}, result.Multimodal.statuses()...)...)
	result.TotalDurationMs = time.Since(startedAt).Milliseconds()
	common.ApiSuccess(c, result)
}

// newChannelDetailedTestResult 初始化全部子项：已勾选的子项在执行前记为 failed，未勾选的标记为 not_selected
func newChannelDetailedTestResult(testModel, endpointType string, selected map[string]bool) channelDetailedTestResult {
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
		Multimodal: detailedMultimodalResult{
			Image: detailedModalityResult{Status: detailedTestStatusFailed},
			PDF:   detailedModalityResult{Status: detailedTestStatusFailed},
			Audio: detailedModalityResult{Status: detailedTestStatusFailed},
			Video: detailedModalityResult{Status: detailedTestStatusFailed},
		},
	}
	markNotSelected := func(selected bool, markSkipped func(string, string)) {
		if !selected {
			markSkipped(detailedReasonNotSelected, detailedTestNotSelectedMessage)
		}
	}
	markNotSelected(selected[detailedTestItemPerformance], result.Performance.markSkipped)
	markNotSelected(selected[detailedTestItemToolCall], result.ToolCall.markSkipped)
	for _, item := range detailedTestModalityItems {
		markNotSelected(selected[item], result.Multimodal.item(item).markSkipped)
	}
	return result
}

// normalizeDetailedTestItems 解析请求的 tests：省略时使用默认子项；
// 显式传入时去重并只接受合法名称，空数组视为客户端错误。
func normalizeDetailedTestItems(requested []string) (map[string]bool, error) {
	if requested == nil {
		requested = detailedTestDefaultItems
	}
	if len(requested) == 0 {
		return nil, errors.New("at least one detailed test item is required")
	}
	selected := make(map[string]bool, len(requested))
	for _, item := range requested {
		if !slices.Contains(detailedTestItems, item) {
			return nil, fmt.Errorf("unknown detailed test item %q, supported items: %s", item, strings.Join(detailedTestItems, ", "))
		}
		selected[item] = true
	}
	return selected, nil
}

// detailedTestRunner 顺序执行子项：统一设置单项超时并回填上游模型名
type detailedTestRunner struct {
	ginContext *gin.Context
	channel    *model.Channel
	userID     int
	model      string
	endpoint   string
	result     *channelDetailedTestResult
}

// canceled 父请求是否已取消（客户端断开）；取消后不再发起上游请求
func (r *detailedTestRunner) canceled() bool {
	return r.ginContext.Request.Context().Err() != nil
}

func (r *detailedTestRunner) run(isStream bool, logContent string, request dto.Request, options channelTestOptions) testResult {
	requestContext, cancel := context.WithTimeout(r.ginContext.Request.Context(), detailedTestSubTimeout)
	defer cancel()
	options.requestContext = requestContext
	options.buildRequest = staticChannelTestRequest(request)
	options.logContent = logContent
	testResult := runChannelTest(r.channel, r.userID, r.model, r.endpoint, isStream, options)
	if r.result.UpstreamModel == "" && testResult.info != nil {
		r.result.UpstreamModel = testResult.info.UpstreamModelName
	}
	return testResult
}

// skipDetailedTest 以“已跳过”返回结果：该端点不适用详细测试的任何子项
func skipDetailedTest(c *gin.Context, result *channelDetailedTestResult, elapsed time.Duration) {
	const reason = "detailed test only supports text generation endpoints"
	result.Status = detailedTestStatusSkipped
	result.Performance.markSkipped(detailedReasonUnsupportedEndpoint, reason)
	result.ToolCall.markSkipped(detailedReasonUnsupportedEndpoint, reason)
	for _, item := range detailedTestModalityItems {
		result.Multimodal.item(item).markSkipped(detailedReasonUnsupportedEndpoint, reason)
	}
	result.TotalDurationMs = elapsed.Milliseconds()
	common.ApiSuccess(c, result)
}

// detailedModalityLogContent 多模态子项写入消费日志的内容
func detailedModalityLogContent(item string) string {
	switch item {
	case detailedTestItemImage:
		return "详细多模态测试（图片）"
	case detailedTestItemPDF:
		return "详细多模态测试（PDF）"
	case detailedTestItemAudio:
		return "详细多模态测试（音频）"
	default:
		return "详细多模态测试（视频）"
	}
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

// buildDetailedModalityRequest 构造多模态子项的非流式请求：提示词 + 一个媒体部件。
// anthropic / gemini 端点同样构造 OpenAI 格式，由适配器转换为对应原生格式（与性能、工具子测试一致）。
func buildDetailedModalityRequest(fixture detailedModalityFixture, modelName, endpointType string, channel *model.Channel) dto.Request {
	request := buildTestRequest(modelName, endpointType, channel, false)
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		req.Messages = []dto.Message{{Role: "user", Content: []dto.MediaContent{
			{Type: dto.ContentTypeText, Text: fixture.prompt},
			fixture.media,
		}}}
		req.Stream = lo.ToPtr(false)
		req.StreamOptions = nil
		setDetailedGeneralMaxTokens(req, resolveDetailedOutputTokens(modelName).modality)
	case *dto.OpenAIResponsesRequest:
		req.Input, _ = common.Marshal([]map[string]any{{
			"role": "user",
			"content": []map[string]any{
				{"type": "input_text", "text": fixture.prompt},
				fixture.responsesPart,
			},
		}})
		req.Stream = lo.ToPtr(false)
		req.StreamOptions = nil
		req.MaxOutputTokens = lo.ToPtr(resolveDetailedResponsesOutputTokens(modelName).modality)
	}
	return request
}

// detailedOutputTokens 各子测试的输出 token 上限
type detailedOutputTokens struct {
	performance uint
	toolCall    uint
	modality    uint
}

// withModality 多模态子测试与工具调用同属需要完整可见回答的非流式请求，输出上限相同
func (t detailedOutputTokens) withModality() detailedOutputTokens {
	t.modality = t.toolCall
	return t
}

// resolveDetailedOutputTokens 按模型确定各子测试的输出 token 上限。
// o 系列 / gpt-5 的推理 token 计入输出上限且对外不可见，性能测试也需要更多余量才能看到首个可见 token。
func resolveDetailedOutputTokens(modelName string) detailedOutputTokens {
	return resolveDetailedBaseOutputTokens(modelName).withModality()
}

func resolveDetailedBaseOutputTokens(modelName string) detailedOutputTokens {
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
		}.withModality()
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
		summary.FailureReason = detailedReasonUpstreamError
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
		summary.FailureReason = detailedReasonUpstreamError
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
	truncated := detailedOutputTruncated(result.responseBody, result.info.RelayFormat)
	if err != nil {
		summary.Status = detailedTestStatusFailed
		summary.Error = err.Error()
		if truncated {
			summary.FailureReason = detailedReasonTruncated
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
			summary.FailureReason = detailedReasonTruncated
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

// detailedOutputTruncated 判断非流式响应是否因输出 token 上限被截断。
// 思考特别长的推理类模型仍可能在产出工具调用或回答之前就被截断，
// 此时按“未包含工具调用 / 未识别内容”报错会误导使用者，需单独说明。
func detailedOutputTruncated(responseBody []byte, relayFormat types.RelayFormat) bool {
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

// combineDetailedTestStatus 汇总各子项状态。skipped（未勾选 / 端点不适用 / 已取消）不参与统计：
// 有通过也有失败为 partial，只有失败为 failed，只有通过为 passed，没有可统计的子项为 skipped。
func combineDetailedTestStatus(statuses ...string) string {
	var passed, failed int
	for _, status := range statuses {
		switch status {
		case detailedTestStatusPassed:
			passed++
		case detailedTestStatusFailed:
			failed++
		}
	}
	switch {
	case failed > 0 && passed > 0:
		return detailedTestStatusPartial
	case failed > 0:
		return detailedTestStatusFailed
	case passed > 0:
		return detailedTestStatusPassed
	default:
		return detailedTestStatusSkipped
	}
}

// summarizeDetailedModality 判定多模态子项：请求本身失败归为上游错误；
// 请求成功但回答中没有期望内容，说明媒体很可能在转换中被丢弃或被模型忽略。
func summarizeDetailedModality(result testResult, fixture detailedModalityFixture) detailedModalityResult {
	summary := detailedModalityResult{
		Status:   detailedTestStatusPassed,
		Question: fixture.prompt,
		Expected: fixture.expected,
		ImageURL: fixture.imageURL,
	}
	if result.info != nil {
		summary.DurationMs = durationMilliseconds(result.info.StartTime, result.responseEndedAt)
	}
	if result.localErr != nil || result.newAPIError != nil {
		summary.Status = detailedTestStatusFailed
		summary.FailureReason = detailedReasonUpstreamError
		summary.Error, summary.ErrorCode = detailedTestError(result)
		return summary
	}
	if result.info == nil {
		summary.Status = detailedTestStatusFailed
		summary.Error = "relay information is unavailable"
		return summary
	}

	response := extractDetailedResponseText(result.responseBody, result.info.RelayFormat)
	summary.ResponseText = truncateDetailedTestText(response, detailedTestResponseTextLimit)
	switch {
	case response != "" && fixture.verify(response):
		return summary
	case detailedOutputTruncated(result.responseBody, result.info.RelayFormat):
		summary.Status = detailedTestStatusFailed
		summary.FailureReason = detailedReasonTruncated
		summary.Error = "the output was cut off by the max_tokens limit before the answer completed"
	case response == "":
		summary.Status = detailedTestStatusFailed
		summary.FailureReason = detailedReasonEmptyResponse
		summary.Error = "the response does not contain any text"
	default:
		summary.Status = detailedTestStatusFailed
		summary.FailureReason = detailedReasonAnswerMismatch
		summary.Error = fmt.Sprintf("the answer does not contain the expected content: %s", fixture.expected)
	}
	return summary
}

// extractDetailedResponseText 从各协议的非流式响应中提取模型的最终文本回答（不含推理 / 思考内容）。
// 不复用 relay/helper.ExtractFullTextFromResponse：它把 Responses 响应也按 choices.* 读取。
func extractDetailedResponseText(responseBody []byte, relayFormat types.RelayFormat) string {
	var parts []string
	var appendText func(value gjson.Result)
	appendText = func(value gjson.Result) {
		switch {
		case value.Type == gjson.String:
			if text := strings.TrimSpace(value.String()); text != "" {
				parts = append(parts, text)
			}
		case value.IsArray():
			// content 为分段数组时取各段的 text
			for _, item := range value.Array() {
				appendText(item.Get("text"))
			}
		}
	}
	switch relayFormat {
	case types.RelayFormatOpenAI:
		for _, choice := range gjson.GetBytes(responseBody, "choices").Array() {
			appendText(choice.Get("message.content"))
		}
	case types.RelayFormatOpenAIResponses:
		for _, item := range gjson.GetBytes(responseBody, "output").Array() {
			if item.Get("type").String() != "message" {
				continue
			}
			for _, content := range item.Get("content").Array() {
				if content.Get("type").String() == "output_text" {
					appendText(content.Get("text"))
				}
			}
		}
	case types.RelayFormatClaude:
		for _, block := range gjson.GetBytes(responseBody, "content").Array() {
			if block.Get("type").String() == "text" {
				appendText(block.Get("text"))
			}
		}
	case types.RelayFormatGemini:
		for _, candidate := range gjson.GetBytes(responseBody, "candidates").Array() {
			for _, part := range candidate.Get("content.parts").Array() {
				// thought = true 的 part 是思考内容
				if part.Get("thought").Bool() {
					continue
				}
				appendText(part.Get("text"))
			}
		}
	}
	return strings.Join(parts, "\n")
}

// truncateDetailedTestText 截断过长的模型回答；按 rune 截断，避免破坏多字节字符
func truncateDetailedTestText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
