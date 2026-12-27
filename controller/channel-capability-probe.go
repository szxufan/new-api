package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/tidwall/gjson"
)

// 能力探测的步骤名称，同时也是 API 的 step.kind 取值。
// 每个步骤对应一次调用：metadata 读取上游 /models 提示；endpoint / modality / reasoning 各发起若干真实请求；
// max_output 在服务端完成整段搜索；context 只执行一次指定大小的请求，搜索循环由前端驱动以便展示逐步进度。
const (
	capabilityProbeStepMetadata  = "metadata"
	capabilityProbeStepEndpoint  = "endpoint"
	capabilityProbeStepModality  = "modality"
	capabilityProbeStepReasoning = "reasoning"
	capabilityProbeStepMaxOutput = "max_output"
	capabilityProbeStepContext   = "context"
)

const (
	capabilityEndpointSupported    = "supported"
	capabilityEndpointUnsupported  = "unsupported"
	capabilityEndpointInconclusive = "inconclusive"

	capabilityReasoningVerified  = "verified"
	capabilityReasoningNone      = "none"
	capabilityReasoningUncertain = "uncertain"

	capabilitySourceUpstreamMetadata = "upstream_metadata"
	capabilitySourceErrorMessage     = "error_message"
	capabilitySourceBinarySearch     = "binary_search"

	capabilityProbeStepTimeout    = 60 * time.Second
	capabilityProbeContextTimeout = 90 * time.Second

	// 上下文探测提示词：单条消息不超过 80 万字符（OpenAI 单字符串上限 1,048,576），总长不超过 800 万字符
	capabilityContextMessageChars = 800000
	capabilityContextMaxChars     = 8000000
	// 上下文探测只需要请求被接受，输出上限取最小值
	capabilityContextMinOutputTokens = 16
)

// capabilityProbeEndpointTypes 可探测的全部端点类型。
// openai-video 没有默认路径与测试请求体，不在此列。
var capabilityProbeEndpointTypes = []string{
	"openai", "openai-response", "anthropic", "gemini", "embeddings", "jina-rerank",
	"image-generation", "tts", "asr", "systemone", "web-search", "web-fetch", "realtime", "openai-response-compact",
}

// capabilityReasoningLevels 候选推理等级，按强度排序（与前端定价页的等级排序一致）
var capabilityReasoningLevels = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// capabilityProbeParagraph 重复后作为上下文探测的填充文本（约 26 token / 130 字符）。
// 按字符数切片使各次探测互为前缀，可命中上游的前缀缓存以降低费用。
const capabilityProbeParagraph = "Reliable infrastructure depends on clear interfaces, observable behavior, careful retries, and measurements taken under comparable conditions. "

// capabilityReasoningPrompt 让推理模型产生思考 token、非推理模型直接作答，用于判断 reasoning_effort 是否真正生效
const capabilityReasoningPrompt = "What is 17 × 23? Answer with the number only."

// capabilityMaxOutputPrompt 最大输出探测的提示词：回答极短，请求被接受时的费用可忽略
const capabilityMaxOutputPrompt = "Reply with the single word OK."

type channelCapabilityProbeStep struct {
	Kind          string   `json:"kind"`
	EndpointTypes []string `json:"endpoint_types,omitempty"`
	Item          string   `json:"item,omitempty"`
	Levels        []string `json:"levels,omitempty"`
	PromptChars   int      `json:"prompt_chars,omitempty"`
}

type channelCapabilityProbeRequest struct {
	Model        string                     `json:"model"`
	EndpointType string                     `json:"endpoint_type"`
	Step         channelCapabilityProbeStep `json:"step"`
}

// capabilityProbeTrace 搜索过程中的一次请求记录
type capabilityProbeTrace struct {
	Label          string `json:"label"`
	Accepted       bool   `json:"accepted"`
	Tokens         int    `json:"tokens"`
	ReportedTokens int    `json:"reported_tokens,omitempty"`
	ReportedLimit  int    `json:"reported_limit,omitempty"`
	StatusCode     int    `json:"status_code,omitempty"`
	Message        string `json:"message,omitempty"`
	DurationMs     int64  `json:"duration_ms"`
}

type capabilityLimitResult struct {
	// Value 为 nil 表示未能确定上限，此时 LowerBound 表示已验证可用的最小值
	Value      *int                   `json:"value"`
	Source     string                 `json:"source,omitempty"`
	LowerBound int                    `json:"lower_bound,omitempty"`
	Error      string                 `json:"error,omitempty"`
	Trace      []capabilityProbeTrace `json:"trace"`
}

type capabilityContextStepResult struct {
	Accepted       bool `json:"accepted"`
	PromptChars    int  `json:"prompt_chars"`
	PromptTokens   int  `json:"prompt_tokens,omitempty"`
	ReportedTokens int  `json:"reported_tokens,omitempty"`
	ReportedLimit  int  `json:"reported_limit,omitempty"`
	StatusCode     int  `json:"status_code,omitempty"`
	// Inconclusive：失败原因不是上下文超限（如请求体过大、限流、网络错误），调用方应停止搜索
	Inconclusive bool   `json:"inconclusive,omitempty"`
	Message      string `json:"message,omitempty"`
	DurationMs   int64  `json:"duration_ms"`
}

type capabilityEndpointResult struct {
	Type       string `json:"type"`
	Status     string `json:"status"`
	StatusCode int    `json:"status_code,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	Message    string `json:"message,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

type capabilityModalityResult struct {
	Item          string `json:"item"`
	Supported     bool   `json:"supported"`
	Status        string `json:"status"`
	FailureReason string `json:"failure_reason,omitempty"`
	Error         string `json:"error,omitempty"`
	DurationMs    int64  `json:"duration_ms"`
}

type capabilityReasoningLevel struct {
	Level           string `json:"level"`
	Accepted        bool   `json:"accepted"`
	ReasoningTokens int    `json:"reasoning_tokens"`
	Message         string `json:"message,omitempty"`
}

type capabilityReasoningResult struct {
	Levels     []capabilityReasoningLevel `json:"levels"`
	Options    []string                   `json:"options"`
	Confidence string                     `json:"confidence"`
	Error      string                     `json:"error,omitempty"`
}

type capabilityExistingMeta struct {
	ID                int      `json:"id"`
	ContextLength     int      `json:"context_length"`
	MaxOutputTokens   int      `json:"max_output_tokens"`
	SupportImageInput bool     `json:"support_image_input"`
	SupportVideoInput bool     `json:"support_video_input"`
	ReasoningOptions  []string `json:"reasoning_options"`
	Endpoints         []string `json:"endpoints"`
	Status            int      `json:"status"`
	SyncOfficial      int      `json:"sync_official"`
}

// capabilityMatchedRule 是没有精确记录时实际生效的非精确规则（与定价匹配优先级一致）
type capabilityMatchedRule struct {
	ID int `json:"id"`
	// 规则的匹配文本，如前缀规则 "gpt-4o"
	ModelName string `json:"model_name"`
	NameRule  int    `json:"name_rule"`
	// 同样生效到这条规则的启用模型名（含被探测的模型）
	MatchedModels []string `json:"matched_models"`
	// 只覆盖被探测的这一个模型：写入时等同于精确匹配
	OnlyThis bool `json:"only_this"`
}

type capabilityMetadataResult struct {
	Hints         upstreamModelHints      `json:"hints"`
	UpstreamName  string                  `json:"upstream_name,omitempty"`
	UpstreamError string                  `json:"upstream_error,omitempty"`
	Existing      *capabilityExistingMeta `json:"existing,omitempty"`
	ExistingError string                  `json:"existing_error,omitempty"`
	Rule          *capabilityMatchedRule  `json:"rule,omitempty"`
	RuleError     string                  `json:"rule_error,omitempty"`
}

type channelCapabilityProbeResponse struct {
	Model         string                       `json:"model"`
	UpstreamModel string                       `json:"upstream_model,omitempty"`
	Kind          string                       `json:"kind"`
	DurationMs    int64                        `json:"duration_ms"`
	Metadata      *capabilityMetadataResult    `json:"metadata,omitempty"`
	Endpoints     []capabilityEndpointResult   `json:"endpoints,omitempty"`
	Modality      *capabilityModalityResult    `json:"modality,omitempty"`
	Reasoning     *capabilityReasoningResult   `json:"reasoning,omitempty"`
	MaxOutput     *capabilityLimitResult       `json:"max_output,omitempty"`
	Context       *capabilityContextStepResult `json:"context,omitempty"`
}

// TestChannelCapability 对渠道的单个模型执行一步能力探测。
// 所有探测请求都允许模型未配置价格（allowUnpriced），因此新模型在定价之前也能探测。
func TestChannelCapability(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var request channelCapabilityProbeRequest
	if err = common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiError(c, err)
		return
	}
	testModel := strings.TrimSpace(request.Model)
	if testModel == "" {
		common.ApiErrorMsg(c, "model is required")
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

	endpointType := strings.TrimSpace(request.EndpointType)
	if endpointType != "" && !slices.Contains(capabilityProbeEndpointTypes, endpointType) {
		common.ApiErrorMsg(c, "unknown endpoint type "+endpointType)
		return
	}
	prober := capabilityProber{
		ginContext: c,
		channel:    channel,
		userID:     testUserID,
		model:      resolveChannelTestModel(channel, testModel),
		// 空串表示按模型名自动选择端点
		endpoint: endpointType,
	}

	response := channelCapabilityProbeResponse{Model: testModel, Kind: request.Step.Kind}
	startedAt := time.Now()
	switch request.Step.Kind {
	case capabilityProbeStepMetadata:
		response.Metadata = prober.probeMetadata()
	case capabilityProbeStepEndpoint:
		endpoints, err := prober.probeEndpoints(request.Step.EndpointTypes)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		response.Endpoints = endpoints
	case capabilityProbeStepModality:
		modality, err := prober.probeModality(request.Step.Item)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		response.Modality = modality
	case capabilityProbeStepReasoning:
		reasoning, err := prober.probeReasoning(request.Step.Levels)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		response.Reasoning = reasoning
	case capabilityProbeStepMaxOutput:
		response.MaxOutput = prober.probeMaxOutput()
	case capabilityProbeStepContext:
		if request.Step.PromptChars <= 0 || request.Step.PromptChars > capabilityContextMaxChars {
			common.ApiErrorMsg(c, "prompt_chars is out of range")
			return
		}
		contextStep, err := prober.probeContext(request.Step.PromptChars)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		response.Context = contextStep
	default:
		common.ApiErrorMsg(c, "unknown probe step "+request.Step.Kind)
		return
	}
	response.DurationMs = time.Since(startedAt).Milliseconds()
	response.UpstreamModel = prober.upstreamModel
	common.ApiSuccess(c, response)
}

// capabilityProber 顺序执行单个模型的探测请求；统一设置超时、放行未配置价格的模型
type capabilityProber struct {
	ginContext *gin.Context
	channel    *model.Channel
	userID     int
	model      string
	// 文本类步骤使用的端点；空串表示按模型名自动选择
	endpoint string
	// 第一次请求后回填上游模型名
	upstreamModel string
}

// run 发起一次探测请求。logContent 为空表示微小验证请求：不记录消费日志；
// retainResponseBody 为 true 时保留响应体（图片 / 视频探测需要读取回答文本）
func (p *capabilityProber) run(logContent string, request dto.Request, timeout time.Duration, retainResponseBody bool) testResult {
	requestContext, cancel := context.WithTimeout(p.ginContext.Request.Context(), timeout)
	defer cancel()
	result := runChannelTest(p.channel, p.userID, p.model, p.endpoint, false, channelTestOptions{
		requestContext:     requestContext,
		buildRequest:       staticChannelTestRequest(request),
		logContent:         logContent,
		retainResponseBody: retainResponseBody,
		allowUnpriced:      true,
		skipLog:            logContent == "",
		quietErrors:        true,
	})
	if p.upstreamModel == "" && result.info != nil {
		p.upstreamModel = result.info.UpstreamModelName
	}
	return result
}

// buildTextRequest 按文本端点构造请求，并分别设置 chat / responses 两种请求体；
// 当前端点不适用文本请求（如 embedding）时返回 error
func (p *capabilityProber) buildTextRequest(
	setChat func(*dto.GeneralOpenAIRequest),
	setResponses func(*dto.OpenAIResponsesRequest),
) (dto.Request, error) {
	request := buildTestRequest(p.model, p.endpoint, p.channel, false)
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		req.Stream = lo.ToPtr(false)
		req.StreamOptions = nil
		setChat(req)
	case *dto.OpenAIResponsesRequest:
		req.Stream = lo.ToPtr(false)
		req.StreamOptions = nil
		setResponses(req)
	default:
		return nil, fmt.Errorf("endpoint %q does not accept text requests", p.endpoint)
	}
	return request, nil
}

// capabilityTestMessage 提取上游错误信息：优先取上游返回的 message，否则用完整错误文本
func capabilityTestMessage(result testResult) (string, int) {
	if result.newAPIError == nil {
		if result.localErr != nil {
			return result.localErr.Error(), 0
		}
		return "", 0
	}
	message := result.newAPIError.Error()
	if openAIError, ok := result.newAPIError.RelayError.(types.OpenAIError); ok && openAIError.Message != "" {
		message = openAIError.Message
	}
	return message, result.newAPIError.StatusCode
}

// capabilityStatusInconclusive 判断失败是否不能作为「不支持 / 超限」的定论
// （网络错误、鉴权、限流、请求体过大、上游故障）
func capabilityStatusInconclusive(statusCode int) bool {
	switch {
	case statusCode == 0,
		statusCode == http.StatusRequestTimeout,
		statusCode == http.StatusTooManyRequests,
		statusCode == http.StatusRequestEntityTooLarge,
		statusCode == http.StatusInsufficientStorage,
		statusCode == http.StatusUnauthorized,
		statusCode == http.StatusForbidden,
		statusCode >= 500:
		return true
	}
	return false
}

// capabilityProbeOutcome 一次探测请求的归一化结果
type capabilityProbeOutcome struct {
	Accepted        bool
	Inconclusive    bool
	StatusCode      int
	Message         string
	ReportedLimit   int
	ReportedTokens  int
	PromptTokens    int
	ReasoningTokens int
	DurationMs      int64
}

func newCapabilityOutcome(result testResult, startedAt time.Time, parseLimit func(string) int) capabilityProbeOutcome {
	outcome := capabilityProbeOutcome{DurationMs: time.Since(startedAt).Milliseconds()}
	if result.usage != nil {
		outcome.PromptTokens = result.usage.PromptTokens
		outcome.ReasoningTokens = result.usage.CompletionTokenDetails.ReasoningTokens
	}
	if result.localErr == nil && result.newAPIError == nil {
		outcome.Accepted = true
		return outcome
	}
	outcome.Message, outcome.StatusCode = capabilityTestMessage(result)
	outcome.Inconclusive = capabilityStatusInconclusive(outcome.StatusCode)
	if parseLimit != nil {
		outcome.ReportedLimit = parseLimit(outcome.Message)
	}
	outcome.ReportedTokens = parseReportedTokenCount(outcome.Message)
	return outcome
}

// ---- metadata ----

func (p *capabilityProber) probeMetadata() *capabilityMetadataResult {
	result := &capabilityMetadataResult{}
	entries, err := fetchChannelUpstreamModelEntries(p.channel)
	if err != nil {
		result.UpstreamError = err.Error()
	} else {
		for _, name := range p.upstreamCandidateNames() {
			entry, ok := entries[name]
			if !ok {
				continue
			}
			result.UpstreamName = name
			result.Hints = extractUpstreamModelHints(entry)
			break
		}
	}
	existing, err := model.GetModelMetaByName(p.model)
	switch {
	case err != nil:
		result.ExistingError = err.Error()
	case existing != nil:
		result.Existing = newCapabilityExistingMeta(existing)
	default:
		// 没有精确记录时报告实际生效的非精确规则，前端据此决定写入规则还是新建精确记录
		rule, matched, err := model.GetEffectiveModelRule(p.model)
		switch {
		case err != nil:
			result.RuleError = err.Error()
		case rule != nil:
			result.Rule = &capabilityMatchedRule{
				ID:            rule.Id,
				ModelName:     rule.ModelName,
				NameRule:      rule.NameRule,
				MatchedModels: matched,
				OnlyThis:      len(matched) <= 1,
			}
		}
	}
	return result
}

// upstreamCandidateNames 上游 /models 里可能使用的模型名：渠道模型名本身，以及模型映射后的上游名
func (p *capabilityProber) upstreamCandidateNames() []string {
	names := []string{p.model}
	mapping := normalizeChannelModelMapping(p.channel)
	if mapped := strings.TrimSpace(mapping[p.model]); mapped != "" && mapped != p.model {
		names = append(names, mapped)
	}
	return names
}

func newCapabilityExistingMeta(meta *model.Model) *capabilityExistingMeta {
	options := []string{}
	_ = common.UnmarshalJsonStr(meta.ReasoningOptions, &options)
	// 历史值可能是 "null"：解析后会得到 nil，统一成空数组，避免接口返回 null
	if options == nil {
		options = []string{}
	}
	return &capabilityExistingMeta{
		ID:                meta.Id,
		ContextLength:     meta.ContextLength,
		MaxOutputTokens:   meta.MaxOutputTokens,
		SupportImageInput: meta.SupportImageInput,
		SupportVideoInput: meta.SupportVideoInput,
		ReasoningOptions:  options,
		Endpoints:         metadataEndpointKeys(meta.Endpoints),
		Status:            meta.Status,
		SyncOfficial:      meta.SyncOfficial,
	}
}

// ---- endpoint ----

func (p *capabilityProber) probeEndpoints(requested []string) ([]capabilityEndpointResult, error) {
	if len(requested) == 0 {
		requested = capabilityProbeEndpointTypes
	}
	results := make([]capabilityEndpointResult, 0, len(requested))
	for _, endpointType := range requested {
		if !slices.Contains(capabilityProbeEndpointTypes, endpointType) {
			return nil, fmt.Errorf("unknown probe endpoint type %q", endpointType)
		}
		startedAt := time.Now()
		result := capabilityEndpointResult{Type: endpointType}
		requestContext, cancel := context.WithTimeout(p.ginContext.Request.Context(), capabilityProbeStepTimeout)
		testResultValue := runChannelTest(p.channel, p.userID, p.model, endpointType, false, channelTestOptions{
			requestContext: requestContext,
			allowUnpriced:  true,
			skipLog:        true,
			quietErrors:    true,
		})
		cancel()
		result.DurationMs = time.Since(startedAt).Milliseconds()
		if p.upstreamModel == "" && testResultValue.info != nil {
			p.upstreamModel = testResultValue.info.UpstreamModelName
		}
		if testResultValue.localErr == nil && testResultValue.newAPIError == nil {
			result.Status = capabilityEndpointSupported
			results = append(results, result)
			continue
		}
		result.Message, result.StatusCode = capabilityTestMessage(testResultValue)
		if testResultValue.newAPIError != nil {
			result.ErrorCode = string(testResultValue.newAPIError.GetErrorCode())
		}
		result.Status = capabilityEndpointUnsupported
		inconclusive := capabilityStatusInconclusive(result.StatusCode)
		if endpointType == "realtime" {
			// realtime 的失败会以 500/502 的内部错误返回，只有限流 / 超时才视为不确定
			inconclusive = result.StatusCode == http.StatusTooManyRequests || result.StatusCode == http.StatusRequestTimeout
		}
		if inconclusive {
			result.Status = capabilityEndpointInconclusive
		}
		results = append(results, result)
	}
	return results, nil
}

// ---- modality ----

// capabilityModalityLogContent 图像 / 视频探测请求写入消费日志的内容（这类请求有实际费用，保留日志）
func capabilityModalityLogContent(item string) string {
	if item == detailedTestItemImage {
		return "模型能力探测（图片输入）"
	}
	return "模型能力探测（视频输入）"
}

func (p *capabilityProber) probeModality(item string) (*capabilityModalityResult, error) {
	if item != detailedTestItemImage && item != detailedTestItemVideo {
		return nil, fmt.Errorf("unsupported modality probe item %q", item)
	}
	fixture, err := newDetailedModalityFixture(item, newDetailedTestRand())
	if err != nil {
		return nil, err
	}
	request := buildDetailedModalityRequest(fixture, p.model, p.endpoint, p.channel)
	startedAt := time.Now()
	result := p.run(capabilityModalityLogContent(item), request, capabilityProbeStepTimeout, true)
	summary := summarizeDetailedModality(result, fixture)
	probeResult := &capabilityModalityResult{
		Item:          item,
		Supported:     summary.Status == detailedTestStatusPassed,
		Status:        summary.Status,
		FailureReason: summary.FailureReason,
		Error:         summary.Error,
		DurationMs:    time.Since(startedAt).Milliseconds(),
	}
	return probeResult, nil
}

// ---- reasoning ----

func (p *capabilityProber) probeReasoning(levels []string) (*capabilityReasoningResult, error) {
	if len(levels) == 0 {
		levels = capabilityReasoningLevels
	}
	for _, level := range levels {
		if !slices.Contains(capabilityReasoningLevels, level) {
			return nil, fmt.Errorf("unknown reasoning level %q", level)
		}
	}
	result := &capabilityReasoningResult{Confidence: capabilityReasoningUncertain}

	// 基线：不带 reasoning_effort，确认模型可用
	baseline := p.probeReasoningLevel("")
	if !baseline.Accepted {
		result.Error = baseline.Message
		return result, nil
	}

	accepted := make([]bool, len(levels))
	observed, missing := false, false
	for index, level := range levels {
		outcome := p.probeReasoningLevel(level)
		entry := capabilityReasoningLevel{
			Level:           level,
			Accepted:        outcome.Accepted,
			ReasoningTokens: outcome.ReasoningTokens,
			Message:         outcome.Message,
		}
		result.Levels = append(result.Levels, entry)
		if !outcome.Accepted {
			continue
		}
		accepted[index] = true
		if outcome.ReasoningTokens > 0 {
			observed = true
		} else {
			missing = true
		}
	}

	acceptedCount := 0
	for _, isAccepted := range accepted {
		if isAccepted {
			acceptedCount++
		}
	}
	switch {
	case acceptedCount == 0:
		// 模型拒绝 reasoning_effort：没有可配置的推理等级
		result.Options = []string{}
		result.Confidence = capabilityReasoningNone
	case acceptedCount < len(levels), observed && missing:
		// 部分等级被拒绝，或不同等级下推理 token 表现不同：参数确实生效
		result.Options = collectReasoningLevels(levels, accepted)
		result.Confidence = capabilityReasoningVerified
	default:
		// 全部接受但没有证据：上游可能忽略了该参数，不写入
		result.Options = nil
		result.Confidence = capabilityReasoningUncertain
	}
	return result, nil
}

func collectReasoningLevels(levels []string, accepted []bool) []string {
	options := make([]string, 0, len(levels))
	for index, level := range levels {
		if accepted[index] {
			options = append(options, level)
		}
	}
	return options
}

// probeReasoningLevel 发送一次带 reasoning_effort 的请求；level 为空表示不带该参数
func (p *capabilityProber) probeReasoningLevel(level string) capabilityProbeOutcome {
	request, err := p.buildTextRequest(
		func(req *dto.GeneralOpenAIRequest) {
			req.Messages = []dto.Message{{Role: "user", Content: capabilityReasoningPrompt}}
			req.ReasoningEffort = level
			setDetailedGeneralMaxTokens(req, resolveDetailedOutputTokens(req.Model).toolCall)
		},
		func(req *dto.OpenAIResponsesRequest) {
			req.Input = detailedResponsesInput(capabilityReasoningPrompt)
			req.MaxOutputTokens = lo.ToPtr(resolveDetailedResponsesOutputTokens(req.Model).toolCall)
			if level != "" {
				req.Reasoning = &dto.Reasoning{Effort: level}
			}
		},
	)
	if err != nil {
		return capabilityProbeOutcome{Inconclusive: true, Message: err.Error()}
	}
	startedAt := time.Now()
	return newCapabilityOutcome(p.run("", request, capabilityProbeStepTimeout, false), startedAt, nil)
}

// ---- max_output ----

// probeMaxOutput 搜索最大的 max_tokens：倍增直到被拒绝，被拒报错含上限则直接采用；
// 否则在最后接受值与首个拒绝值之间二分，收敛后对齐到 1024 / 1000 的整数倍并确认
func (p *capabilityProber) probeMaxOutput() *capabilityLimitResult {
	result := &capabilityLimitResult{Trace: []capabilityProbeTrace{}}
	lo, hi := 0, 0
	for value := capabilityMaxOutputProbeStart; ; value *= 2 {
		if value > capabilityMaxOutputProbeCap {
			value = capabilityMaxOutputProbeCap
		}
		outcome := p.probeMaxOutputValue(value)
		result.Trace = append(result.Trace, outcome.trace("倍增", value))
		if outcome.Inconclusive {
			result.LowerBound = lo
			result.Error = outcome.Message
			return result
		}
		if outcome.Accepted {
			lo = value
		} else {
			hi = value
			if outcome.ReportedLimit > 0 && outcome.ReportedLimit < value {
				return result.finish(outcome.ReportedLimit, capabilitySourceErrorMessage)
			}
		}
		if hi > 0 || value >= capabilityMaxOutputProbeCap {
			break
		}
	}
	if hi == 0 {
		// 直到上限都被接受：输出上限不低于探测上限
		result.LowerBound = lo
		return result
	}
	for float64(hi-lo) > capabilityProbePrecision*float64(max(lo, 1)) {
		mid := (lo + hi) / 2
		if mid <= lo {
			break
		}
		outcome := p.probeMaxOutputValue(mid)
		result.Trace = append(result.Trace, outcome.trace("二分", mid))
		if outcome.Inconclusive {
			result.LowerBound = lo
			result.Error = outcome.Message
			return result
		}
		if outcome.Accepted {
			lo = mid
			continue
		}
		hi = mid
		if outcome.ReportedLimit > 0 && outcome.ReportedLimit > lo && outcome.ReportedLimit < mid {
			return result.finish(outcome.ReportedLimit, capabilitySourceErrorMessage)
		}
	}
	// 区间中点对齐到 1024 / 1000 的整数倍；对齐值尚未验证时再发一次确认请求
	estimate := lo + (hi-lo)/2
	snapped := snapNice(estimate)
	if snapped > lo && snapped < hi {
		outcome := p.probeMaxOutputValue(snapped)
		result.Trace = append(result.Trace, outcome.trace("确认", snapped))
		if !outcome.Inconclusive && outcome.Accepted {
			return result.finish(snapped, capabilitySourceBinarySearch)
		}
	}
	return result.finish(lo, capabilitySourceBinarySearch)
}

func (r *capabilityLimitResult) finish(value int, source string) *capabilityLimitResult {
	r.Value = &value
	r.Source = source
	r.LowerBound = 0
	return r
}

func (p *capabilityProber) probeMaxOutputValue(value int) capabilityProbeOutcome {
	request, err := p.buildTextRequest(
		func(req *dto.GeneralOpenAIRequest) {
			req.Messages = []dto.Message{{Role: "user", Content: capabilityMaxOutputPrompt}}
			setDetailedGeneralMaxTokens(req, uint(value))
		},
		func(req *dto.OpenAIResponsesRequest) {
			req.Input = detailedResponsesInput(capabilityMaxOutputPrompt)
			req.MaxOutputTokens = lo.ToPtr(uint(value))
		},
	)
	if err != nil {
		return capabilityProbeOutcome{Inconclusive: true, Message: err.Error()}
	}
	startedAt := time.Now()
	outcome := newCapabilityOutcome(p.run("", request, capabilityProbeStepTimeout, false), startedAt, parseMaxOutputLimit)
	// 报错里解析出的数值只有小于请求值时才是上限，否则可能匹配到了请求本身的数值
	if outcome.ReportedLimit >= value {
		outcome.ReportedLimit = 0
	}
	return outcome
}

func (o capabilityProbeOutcome) trace(stage string, value int) capabilityProbeTrace {
	return capabilityProbeTrace{
		Label:          fmt.Sprintf("%s %d", stage, value),
		Accepted:       o.Accepted,
		Tokens:         value,
		ReportedTokens: o.ReportedTokens,
		ReportedLimit:  o.ReportedLimit,
		StatusCode:     o.StatusCode,
		Message:        o.Message,
		DurationMs:     o.DurationMs,
	}
}

// ---- context ----

// probeContext 发送一次指定字符长度的提示词，返回被接受还是被拒绝，以及报错中解析出的上限。
// 搜索循环（倍增 + 二分）由前端驱动，以便逐步展示进度并随时中止。
func (p *capabilityProber) probeContext(promptChars int) (*capabilityContextStepResult, error) {
	request, err := p.buildTextRequest(
		func(req *dto.GeneralOpenAIRequest) {
			req.Messages = capabilityProbeMessages(promptChars)
			setDetailedGeneralMaxTokens(req, capabilityContextMinOutputTokens)
		},
		func(req *dto.OpenAIResponsesRequest) {
			req.Input = capabilityProbeResponsesInput(promptChars)
			req.MaxOutputTokens = lo.ToPtr(uint(capabilityContextMinOutputTokens))
		},
	)
	if err != nil {
		return nil, err
	}
	startedAt := time.Now()
	outcome := newCapabilityOutcome(p.run("模型能力探测（上下文）", request, capabilityProbeContextTimeout, false), startedAt, parseContextLimit)
	step := &capabilityContextStepResult{
		Accepted:       outcome.Accepted,
		PromptChars:    promptChars,
		PromptTokens:   outcome.PromptTokens,
		ReportedTokens: outcome.ReportedTokens,
		ReportedLimit:  outcome.ReportedLimit,
		StatusCode:     outcome.StatusCode,
		Inconclusive:   outcome.Inconclusive,
		Message:        outcome.Message,
		DurationMs:     outcome.DurationMs,
	}
	return step, nil
}

// capabilityProbeText 返回恰好 chars 个字符的填充文本（各长度互为前缀）
func capabilityProbeText(chars int) string {
	repeats := (chars + len(capabilityProbeParagraph) - 1) / len(capabilityProbeParagraph)
	return strings.Repeat(capabilityProbeParagraph, repeats)[:chars]
}

// capabilityProbeMessages 把填充文本拆成多条不超过 capabilityContextMessageChars 的 user 消息
func capabilityProbeMessages(chars int) []dto.Message {
	text := capabilityProbeText(chars)
	messages := make([]dto.Message, 0, len(text)/capabilityContextMessageChars+1)
	for start := 0; start < len(text); start += capabilityContextMessageChars {
		end := min(start+capabilityContextMessageChars, len(text))
		messages = append(messages, dto.Message{Role: "user", Content: text[start:end]})
	}
	return messages
}

// capabilityProbeResponsesInput Responses 接口的 input：多条 user 消息组成的数组
func capabilityProbeResponsesInput(chars int) json.RawMessage {
	messages := make([]map[string]any, 0, 2)
	for _, message := range capabilityProbeMessages(chars) {
		messages = append(messages, map[string]any{"role": "user", "content": message.Content})
	}
	input, _ := common.Marshal(messages)
	return input
}

// ---- upstream model entries ----

// fetchChannelUpstreamModelEntries 拉取上游模型列表的原始条目（按模型名索引），供能力探测读取各家字段。
// Ollama 的 /api/tags 不含能力信息，返回空结果。
func fetchChannelUpstreamModelEntries(channel *model.Channel) (map[string]json.RawMessage, error) {
	baseURL := channel.GetBaseURL()
	if baseURL == "" {
		baseURL = constant.ChannelBaseURLs[channel.Type]
	}
	if channel.Type == constant.ChannelTypeOllama {
		return map[string]json.RawMessage{}, nil
	}
	key, _, apiErr := channel.GetNextEnabledKey()
	if apiErr != nil {
		return nil, fmt.Errorf("获取渠道密钥失败: %w", apiErr)
	}
	key = strings.TrimSpace(key)
	if channel.Type == constant.ChannelTypeGemini {
		return fetchGeminiModelEntries(baseURL, key, channel.GetSetting().Proxy)
	}
	modelsURL, ok := channelUpstreamModelsURL(channel, baseURL)
	if !ok {
		return map[string]json.RawMessage{}, nil
	}
	headers, err := buildFetchModelsHeaders(channel, key)
	if err != nil {
		return nil, err
	}
	body, err := GetResponseBody(http.MethodGet, modelsURL, channel, headers)
	if err != nil {
		return nil, err
	}
	return indexModelEntries(body, "data", "id")
}

// indexModelEntries 把 JSON 数组里的条目按某个字段值索引
func indexModelEntries(body []byte, arrayPath, keyPath string) (map[string]json.RawMessage, error) {
	entries := map[string]json.RawMessage{}
	for _, item := range gjson.GetBytes(body, arrayPath).Array() {
		key := strings.TrimSpace(item.Get(keyPath).String())
		if key == "" {
			continue
		}
		entries[key] = json.RawMessage(item.Raw)
	}
	return entries, nil
}

// fetchGeminiModelEntries 分页拉取 Gemini /v1beta/models 的原始条目，键为去掉 "models/" 前缀的模型名
func fetchGeminiModelEntries(baseURL, apiKey, proxyURL string) (map[string]json.RawMessage, error) {
	client, err := service.GetHttpClientWithProxy(proxyURL)
	if err != nil {
		return nil, fmt.Errorf("创建HTTP客户端失败: %v", err)
	}
	entries := map[string]json.RawMessage{}
	pageToken := ""
	for page := 0; page < 20; page++ {
		endpoint := fmt.Sprintf("%s/v1beta/models", baseURL)
		if pageToken != "" {
			endpoint += "?pageToken=" + url.QueryEscape(pageToken)
		}
		requestContext, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		request, err := http.NewRequestWithContext(requestContext, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("创建请求失败: %v", err)
		}
		request.Header.Set("x-goog-api-key", apiKey)
		response, err := client.Do(request)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("请求失败: %v", err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		cancel()
		if err != nil {
			return nil, fmt.Errorf("读取响应失败: %v", err)
		}
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("服务器返回错误 %d: %s", response.StatusCode, string(body))
		}
		pageEntries, err := indexModelEntries(body, "models", "name")
		if err != nil {
			return nil, err
		}
		for name, entry := range pageEntries {
			entries[strings.TrimPrefix(name, "models/")] = entry
		}
		pageToken = gjson.GetBytes(body, "nextPageToken").String()
		if pageToken == "" {
			break
		}
	}
	return entries, nil
}

// metadataEndpointKeys 解析元数据的 endpoints 对象，返回键列表（数组形式的历史值也兼容）
func metadataEndpointKeys(endpoints string) []string {
	endpoints = strings.TrimSpace(endpoints)
	if endpoints == "" {
		return []string{}
	}
	keys := make([]string, 0)
	var raw map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(endpoints, &raw); err == nil {
		for key := range raw {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		return keys
	}
	var list []string
	if err := common.UnmarshalJsonStr(endpoints, &list); err == nil {
		if list == nil {
			return keys
		}
		return list
	}
	return keys
}
