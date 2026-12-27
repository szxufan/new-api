package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"
	"github.com/tidwall/gjson"

	"github.com/gin-gonic/gin"
)

type testResult struct {
	context         *gin.Context
	localErr        error
	newAPIError     *types.NewAPIError
	info            *relaycommon.RelayInfo
	usage           *dto.Usage
	usageSource     string
	responseBody    []byte
	responseEndedAt time.Time
	// fingerprint 为 embedding 测试结果指纹（MD5 hex），用于人工对比不同 embedding 模型/渠道是否兼容；
	// 仅当 info.RelayMode == RelayModeEmbeddings 且指纹计算成功时填充，其它情况为空。
	fingerprint string
	// embeddingDimension 为 embedding 测试返回的向量维度（data 首项的元素个数；
	// base64 响应按 OpenAI 规范解码为 float32 数组后按 4 字节/元素换算）。
	// 仅当 info.RelayMode == RelayModeEmbeddings 且指纹计算成功时填充，未知为 0。
	embeddingDimension int
}

type channelTestRequestBuilder func(model string, endpointType string, channel *model.Channel, isStream bool) dto.Request

type channelTestResponseObserver interface {
	SetRelayFormat(relayFormat types.RelayFormat)
	WrapResponseWriter(writer http.ResponseWriter) http.ResponseWriter
}

type channelTestOptions struct {
	requestContext     context.Context
	buildRequest       channelTestRequestBuilder
	observer           channelTestResponseObserver
	logContent         string
	retainResponseBody bool
	// allowUnpriced：模型未配置价格时仍继续请求，且不计费、不记录消费日志（供能力探测使用）
	allowUnpriced bool
	// skipLog：请求成功后不记录消费日志（微小验证请求，避免刷日志）
	skipLog bool
	// quietErrors：上游返回非 200 时不写 SysError（预期内的失败，如端点探测）
	quietErrors bool
}

func normalizeChannelTestEndpoint(channel *model.Channel, modelName, endpointType string) string {
	normalized := strings.TrimSpace(endpointType)
	if normalized != "" {
		return normalized
	}
	if strings.HasSuffix(modelName, ratio_setting.CompactModelSuffix) {
		return string(constant.EndpointTypeOpenAIResponseCompact)
	}
	if channel != nil && channel.Type == constant.ChannelTypeCodex {
		return string(constant.EndpointTypeOpenAIResponse)
	}
	if common.IsSystemOneModel(modelName) {
		return string(constant.EndpointTypeSystemOne)
	}
	// 实时模型（gpt-4o-realtime-preview、qwen3.8-omni-flash-realtime 等）：走 WebSocket realtime 测试
	if strings.Contains(strings.ToLower(modelName), "realtime") {
		return string(constant.EndpointTypeRealtime)
	}
	// DeepSeek 渠道的虚拟模型（*-search / *-fetch / *-tts / *-asr）：按对应端点测试
	if channel != nil && channel.Type == constant.ChannelTypeDeepSeek {
		if strings.HasSuffix(modelName, "-search") {
			return string(constant.EndpointTypeWebSearch)
		}
		if strings.HasSuffix(modelName, "-fetch") {
			return string(constant.EndpointTypeWebFetch)
		}
		if strings.HasSuffix(modelName, "-tts") {
			return string(constant.EndpointTypeTTS)
		}
		if strings.HasSuffix(modelName, "-asr") {
			return string(constant.EndpointTypeASR)
		}
	}
	return normalized
}

func resolveChannelTestUserID(c *gin.Context) (int, error) {
	if c != nil {
		if userID := c.GetInt("id"); userID > 0 {
			return userID, nil
		}
	}

	var rootUser model.User
	if err := model.DB.Select("id").Where("role = ?", common.RoleRootUser).First(&rootUser).Error; err != nil {
		return 0, fmt.Errorf("failed to resolve channel test user: %w", err)
	}
	if rootUser.Id == 0 {
		return 0, errors.New("failed to resolve channel test user")
	}
	return rootUser.Id, nil
}

func testChannel(channel *model.Channel, testUserID int, testModel string, endpointType string, isStream bool) testResult {
	return runChannelTest(channel, testUserID, testModel, endpointType, isStream, channelTestOptions{})
}

func resolveChannelTestModel(channel *model.Channel, testModel string) string {
	testModel = strings.TrimSpace(testModel)
	if testModel != "" {
		return testModel
	}
	if channel.TestModel != nil && *channel.TestModel != "" {
		return strings.TrimSpace(*channel.TestModel)
	}
	models := channel.GetModels()
	if len(models) > 0 {
		testModel = strings.TrimSpace(models[0])
	}
	if testModel == "" {
		return "gpt-4o-mini"
	}
	return testModel
}

func runChannelTest(channel *model.Channel, testUserID int, testModel string, endpointType string, isStream bool, options channelTestOptions) (result testResult) {
	tik := time.Now()
	var info *relaycommon.RelayInfo
	var usage *dto.Usage
	var usageSource = "unavailable"
	var respBody []byte
	defer func() {
		result.info = info
		result.usage = usage
		result.usageSource = usageSource
		if options.retainResponseBody {
			result.responseBody = respBody
		}
		if result.responseEndedAt.IsZero() {
			result.responseEndedAt = time.Now()
		}
	}()
	var unsupportedTestChannelTypes = []int{
		constant.ChannelTypeMidjourney,
		constant.ChannelTypeMidjourneyPlus,
		constant.ChannelTypeSunoAPI,
		constant.ChannelTypeKling,
		constant.ChannelTypeJimeng,
		constant.ChannelTypeDoubaoVideo,
		constant.ChannelTypeVidu,
	}
	if lo.Contains(unsupportedTestChannelTypes, channel.Type) {
		channelTypeName := constant.GetChannelTypeName(channel.Type)
		return testResult{
			localErr: fmt.Errorf("%s channel test is not supported", channelTypeName),
		}
	}
	w := httptest.NewRecorder()
	var responseWriter http.ResponseWriter = w
	if options.observer != nil {
		responseWriter = options.observer.WrapResponseWriter(w)
	}
	c, _ := gin.CreateTestContext(responseWriter)

	testModel = resolveChannelTestModel(channel, testModel)

	endpointType = normalizeChannelTestEndpoint(channel, testModel, endpointType)

	requestPath := "/v1/chat/completions"

	// 如果指定了端点类型，使用指定的端点类型
	if endpointType != "" {
		if endpointInfo, ok := common.GetDefaultEndpointInfo(constant.EndpointType(endpointType)); ok {
			requestPath = endpointInfo.Path
		}
	} else {
		// 如果没有指定端点类型，使用原有的自动检测逻辑

		if strings.Contains(strings.ToLower(testModel), "rerank") {
			requestPath = "/v1/rerank"
		}

		// 先判断是否为 Embedding 模型
		if strings.Contains(strings.ToLower(testModel), "embedding") ||
			strings.HasPrefix(testModel, "m3e") || // m3e 系列模型
			strings.Contains(testModel, "bge-") || // bge 系列模型
			strings.Contains(testModel, "embed") ||
			channel.Type == constant.ChannelTypeMokaAI { // 其他 embedding 模型
			requestPath = "/v1/embeddings" // 修改请求路径
		}

		// VolcEngine 图像生成模型
		if channel.Type == constant.ChannelTypeVolcEngine && strings.Contains(testModel, "seedream") {
			requestPath = "/v1/images/generations"
		}

		// responses-only models
		if strings.Contains(strings.ToLower(testModel), "codex") {
			requestPath = "/v1/responses"
		}

		// responses compaction models (must use /v1/responses/compact)
		if strings.HasSuffix(testModel, ratio_setting.CompactModelSuffix) {
			requestPath = "/v1/responses/compact"
		}
	}
	if strings.HasPrefix(requestPath, "/v1/responses/compact") {
		testModel = ratio_setting.WithCompactModelSuffix(testModel)
	}

	c.Request = &http.Request{
		Method: "POST",
		URL:    &url.URL{Path: requestPath}, // 使用动态路径
		Body:   nil,
		Header: make(http.Header),
	}
	if options.requestContext != nil {
		c.Request = c.Request.WithContext(options.requestContext)
	}

	cache, err := model.GetUserCache(testUserID)
	if err != nil {
		return testResult{
			localErr:    err,
			newAPIError: nil,
		}
	}
	cache.WriteContext(c)
	c.Set("id", testUserID)

	//c.Request.Header.Set("Authorization", "Bearer "+channel.Key)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("channel", channel.Type)
	c.Set("base_url", channel.GetBaseURL())
	group, _ := model.GetUserGroup(testUserID, false)
	c.Set("group", group)

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, testModel)
	if newAPIError != nil {
		return testResult{
			context:     c,
			localErr:    newAPIError,
			newAPIError: newAPIError,
		}
	}

	// Determine relay format based on endpoint type or request path
	var relayFormat types.RelayFormat
	if endpointType != "" {
		// 根据指定的端点类型设置 relayFormat
		switch constant.EndpointType(endpointType) {
		case constant.EndpointTypeOpenAI:
			relayFormat = types.RelayFormatOpenAI
		case constant.EndpointTypeOpenAIResponse:
			relayFormat = types.RelayFormatOpenAIResponses
		case constant.EndpointTypeOpenAIResponseCompact:
			relayFormat = types.RelayFormatOpenAIResponsesCompaction
		case constant.EndpointTypeAnthropic:
			relayFormat = types.RelayFormatClaude
		case constant.EndpointTypeGemini:
			relayFormat = types.RelayFormatGemini
		case constant.EndpointTypeJinaRerank:
			relayFormat = types.RelayFormatRerank
		case constant.EndpointTypeSystemOne:
			relayFormat = types.RelayFormatSystemOne
		case constant.EndpointTypeWebSearch, constant.EndpointTypeWebFetch:
			relayFormat = types.RelayFormatWebTools
		case constant.EndpointTypeImageGeneration:
			relayFormat = types.RelayFormatOpenAIImage
		case constant.EndpointTypeEmbeddings:
			relayFormat = types.RelayFormatEmbedding
		case constant.EndpointTypeTTS, constant.EndpointTypeASR:
			relayFormat = types.RelayFormatOpenAIAudio
		case constant.EndpointTypeRealtime:
			relayFormat = types.RelayFormatOpenAIRealtime
		default:
			relayFormat = types.RelayFormatOpenAI
		}
	} else {
		// 根据请求路径自动检测
		relayFormat = types.RelayFormatOpenAI
		if c.Request.URL.Path == "/v1/embeddings" {
			relayFormat = types.RelayFormatEmbedding
		}
		if c.Request.URL.Path == "/v1/images/generations" {
			relayFormat = types.RelayFormatOpenAIImage
		}
		if c.Request.URL.Path == "/v1/messages" {
			relayFormat = types.RelayFormatClaude
		}
		if strings.Contains(c.Request.URL.Path, "/v1beta/models") {
			relayFormat = types.RelayFormatGemini
		}
		if c.Request.URL.Path == "/v1/rerank" || c.Request.URL.Path == "/rerank" {
			relayFormat = types.RelayFormatRerank
		}
		if c.Request.URL.Path == "/v1/responses" {
			relayFormat = types.RelayFormatOpenAIResponses
		}
		if strings.HasPrefix(c.Request.URL.Path, "/v1/responses/compact") {
			relayFormat = types.RelayFormatOpenAIResponsesCompaction
		}
	}

	// Realtime 端点走独立的 WebSocket 测试分支（纯文本往返），不复用 HTTP 请求/响应流水线
	if options.observer != nil {
		options.observer.SetRelayFormat(relayFormat)
	}
	if relayFormat == types.RelayFormatOpenAIRealtime {
		return testRealtimeChannel(c, channel, testModel)
	}

	requestBuilder := options.buildRequest
	if requestBuilder == nil {
		requestBuilder = buildTestRequest
	}
	request := requestBuilder(testModel, endpointType, channel, isStream)
	// 渠道测试防缓存：开启后在文本类提示词追加当前时间，绕过上游缓存
	request = applyAntiCache(request, channel.GetSetting().AntiCacheTest)

	// 语音识别渠道测试：适配器转换依赖 multipart 请求体（model + 音频文件），
	// 需在 ConvertAudioRequest 之前准备
	if relayFormat == types.RelayFormatOpenAIAudio && requestPath == "/v1/audio/transcriptions" {
		body, contentType, bodyErr := buildTestAudioTranscriptionBody(testModel)
		if bodyErr != nil {
			return testResult{
				context:     c,
				localErr:    bodyErr,
				newAPIError: types.NewError(bodyErr, types.ErrorCodeInvalidRequest),
			}
		}
		c.Request.Header.Set("Content-Type", contentType)
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
	}

	info, err = relaycommon.GenRelayInfo(c, relayFormat, request, nil)

	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeGenRelayInfoFailed),
		}
	}

	info.IsChannelTest = true
	info.InitChannelMeta(c)

	err = attachTestBillingRequestInput(info, request)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeJsonMarshalFailed),
		}
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeChannelModelMappedError),
		}
	}

	testModel = info.UpstreamModelName
	// 更新请求中的模型名称
	request.SetModelName(testModel)

	apiType, _ := common.ChannelType2APIType(channel.Type)
	if info.RelayMode == relayconstant.RelayModeResponsesCompact &&
		apiType != constant.APITypeOpenAI &&
		apiType != constant.APITypeCodex {
		return testResult{
			context:     c,
			localErr:    fmt.Errorf("responses compaction test only supports openai/codex channels, got api type %d", apiType),
			newAPIError: types.NewError(fmt.Errorf("unsupported api type: %d", apiType), types.ErrorCodeInvalidApiType),
		}
	}
	adaptor := relay.GetAdaptor(apiType)
	if adaptor == nil {
		return testResult{
			context:     c,
			localErr:    fmt.Errorf("invalid api type: %d, adaptor is nil", apiType),
			newAPIError: types.NewError(fmt.Errorf("invalid api type: %d, adaptor is nil", apiType), types.ErrorCodeInvalidApiType),
		}
	}

	//// 创建一个用于日志的 info 副本，移除 ApiKey
	//logInfo := info
	//logInfo.ApiKey = ""
	common.SysLog(fmt.Sprintf("testing channel %d with model %s , info %+v ", channel.Id, testModel, info.ToString()))

	priceData, priceErr := helper.ModelPriceHelper(c, info, 0, request.GetTokenCountMeta())
	unpriced := false
	if priceErr != nil {
		// 能力探测允许在模型未配置价格时继续：不计费、不记录消费日志
		if options.allowUnpriced && errors.Is(priceErr, helper.ErrModelPriceNotConfigured) {
			unpriced = true
			common.SysLog(fmt.Sprintf("channel test continues without price for model %s (allowUnpriced)", testModel))
		} else {
			return testResult{
				context:     c,
				localErr:    priceErr,
				newAPIError: types.NewError(priceErr, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest)),
			}
		}
	}

	adaptor.Init(info)

	var convertedRequest any
	// 音频请求体由适配器直接转换为上游格式（TTS: JSON / ASR: multipart），不做 JSON 序列化
	var convertedAudioBody io.Reader
	// 根据 RelayMode 选择正确的转换函数
	switch info.RelayMode {
	case relayconstant.RelayModeEmbeddings:
		// Embedding 请求 - request 已经是正确的类型
		if embeddingReq, ok := request.(*dto.EmbeddingRequest); ok {
			convertedRequest, err = adaptor.ConvertEmbeddingRequest(c, info, *embeddingReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid embedding request type"),
				newAPIError: types.NewError(errors.New("invalid embedding request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeAudioSpeech, relayconstant.RelayModeAudioTranscription:
		// 音频请求 - request 已经是正确的类型
		if audioReq, ok := request.(*dto.AudioRequest); ok {
			convertedAudioBody, err = adaptor.ConvertAudioRequest(c, info, *audioReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid audio request type"),
				newAPIError: types.NewError(errors.New("invalid audio request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeImagesGenerations:
		// 图像生成请求 - request 已经是正确的类型
		if imageReq, ok := request.(*dto.ImageRequest); ok {
			convertedRequest, err = adaptor.ConvertImageRequest(c, info, *imageReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid image request type"),
				newAPIError: types.NewError(errors.New("invalid image request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeRerank:
		// Rerank 请求 - request 已经是正确的类型
		if rerankReq, ok := request.(*dto.RerankRequest); ok {
			convertedRequest, err = adaptor.ConvertRerankRequest(c, info.RelayMode, *rerankReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid rerank request type"),
				newAPIError: types.NewError(errors.New("invalid rerank request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeSystemOne:
		// SystemOne 决策模型请求 - request 已经是正确的类型
		if systemOneReq, ok := request.(*dto.SystemOneRequest); ok {
			convertedRequest, err = adaptor.ConvertSystemOneRequest(c, info, *systemOneReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid systemone request type"),
				newAPIError: types.NewError(errors.New("invalid systemone request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeWebSearch, relayconstant.RelayModeWebFetch:
		// 网页工具请求：DTO 即上游格式，无需适配器转换
		switch request.(type) {
		case *dto.WebSearchRequest, *dto.WebFetchRequest:
			convertedRequest = request
		default:
			return testResult{
				context:     c,
				localErr:    errors.New("invalid web tools request type"),
				newAPIError: types.NewError(errors.New("invalid web tools request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeResponses:
		// Response 请求 - request 已经是正确的类型
		if responseReq, ok := request.(*dto.OpenAIResponsesRequest); ok {
			convertedRequest, err = adaptor.ConvertOpenAIResponsesRequest(c, info, *responseReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid response request type"),
				newAPIError: types.NewError(errors.New("invalid response request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeResponsesCompact:
		// Response compaction request - convert to OpenAIResponsesRequest before adapting
		switch req := request.(type) {
		case *dto.OpenAIResponsesCompactionRequest:
			convertedRequest, err = adaptor.ConvertOpenAIResponsesRequest(c, info, dto.OpenAIResponsesRequest{
				Model:              req.Model,
				Input:              req.Input,
				Instructions:       req.Instructions,
				PreviousResponseID: req.PreviousResponseID,
			})
		case *dto.OpenAIResponsesRequest:
			convertedRequest, err = adaptor.ConvertOpenAIResponsesRequest(c, info, *req)
		default:
			return testResult{
				context:     c,
				localErr:    errors.New("invalid response compaction request type"),
				newAPIError: types.NewError(errors.New("invalid response compaction request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	default:
		// Chat/Completion 等其他请求类型
		if generalReq, ok := request.(*dto.GeneralOpenAIRequest); ok {
			convertedRequest, err = adaptor.ConvertOpenAIRequest(c, info, generalReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid general request type"),
				newAPIError: types.NewError(errors.New("invalid general request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	}

	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeConvertRequestFailed),
		}
	}

	var requestBody io.Reader
	if convertedAudioBody != nil {
		// 音频请求体已由适配器重建（Content-Type 亦已在转换过程中写入），
		// 不做 JSON 序列化与参数覆盖；入口请求体已被适配器读取，这里兜底为非 nil
		requestBody = convertedAudioBody
		c.Request.Body = io.NopCloser(bytes.NewReader(nil))
	} else {
		jsonData, err := common.Marshal(convertedRequest)
		if err != nil {
			return testResult{
				context:     c,
				localErr:    err,
				newAPIError: types.NewError(err, types.ErrorCodeJsonMarshalFailed),
			}
		}

		//jsonData, err = relaycommon.RemoveDisabledFields(jsonData, info.ChannelOtherSettings)
		//if err != nil {
		//	return testResult{
		//		context:     c,
		//		localErr:    err,
		//		newAPIError: types.NewError(err, types.ErrorCodeConvertRequestFailed),
		//	}
		//}

		if len(info.ParamOverride) > 0 {
			jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
			if err != nil {
				if fixedErr, ok := relaycommon.AsParamOverrideReturnError(err); ok {
					return testResult{
						context:     c,
						localErr:    fixedErr,
						newAPIError: relaycommon.NewAPIErrorFromParamOverride(fixedErr),
					}
				}
				return testResult{
					context:     c,
					localErr:    err,
					newAPIError: types.NewError(err, types.ErrorCodeChannelParamOverrideInvalid),
				}
			}
		}

		requestBody = bytes.NewBuffer(jsonData)
		c.Request.Body = io.NopCloser(bytes.NewBuffer(jsonData))
	}
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError),
		}
	}
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		if httpResp.StatusCode != http.StatusOK {
			err := service.RelayErrorHandler(c.Request.Context(), httpResp, true)
			// 预期内的失败（如端点探测）不写错误日志
			if !options.quietErrors {
				requestURL, _ := adaptor.GetRequestURL(info)
				common.SysError(fmt.Sprintf(
					"channel test bad response: channel_id=%d name=%s type=%d model=%s endpoint_type=%s base_url=%s request_url=%s status=%d err=%v",
					channel.Id,
					channel.Name,
					channel.Type,
					testModel,
					endpointType,
					info.ChannelBaseUrl,
					requestURL,
					httpResp.StatusCode,
					err,
				))
			}
			return testResult{
				context:     c,
				localErr:    err,
				newAPIError: types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError),
			}
		}
	}
	var usageA any
	var respErr *types.NewAPIError
	if info.RelayMode == relayconstant.RelayModeWebSearch || info.RelayMode == relayconstant.RelayModeWebFetch {
		// 网页工具响应无统一 DoResponse 实现：直接解析校验并透传给测试结果
		usageA, respErr = webToolsTestResponse(c, httpResp, info)
	} else {
		usageA, respErr = adaptor.DoResponse(c, httpResp, info)
	}
	result.responseEndedAt = time.Now()
	if respErr != nil {
		return testResult{
			context:     c,
			localErr:    respErr,
			newAPIError: respErr,
		}
	}
	usage, usageErr := coerceTestUsage(usageA, isStream, info.GetEstimatePromptTokens())
	if usageErr != nil {
		return testResult{
			context:     c,
			localErr:    usageErr,
			newAPIError: types.NewOpenAIError(usageErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError),
		}
	}
	usageSource = "adapter"
	switch usageA.(type) {
	case *dto.Usage, dto.Usage:
	default:
		usageSource = "estimated"
	}
	if common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens) {
		usageSource = "estimated"
	}
	recorderResult := w.Result()
	respBody, err = readTestResponseBody(recorderResult.Body, isStream)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError),
		}
	}
	if bodyErr := validateTestResponseBody(respBody, isStream); bodyErr != nil {
		return testResult{
			context:     c,
			localErr:    bodyErr,
			newAPIError: types.NewOpenAIError(bodyErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError),
		}
	}
	// Embedding 测试：对响应向量计算 MD5 指纹与向量维度，用于人工对比不同 embedding 模型/渠道的兼容性。
	// 指纹失败不阻断测试，仅记录日志（含 endpoint_type 与 relay_mode，便于排查自动检测路径）。
	var fingerprint string
	var embeddingDimension int
	if info.RelayMode == relayconstant.RelayModeEmbeddings {
		fp, dim, fpErr := computeEmbeddingFingerprint(respBody)
		if fpErr != nil {
			common.SysError(fmt.Sprintf("channel test embedding fingerprint failed: channel_id=%d model=%s endpoint_type=%s relay_mode=%d err=%v", channel.Id, testModel, endpointType, info.RelayMode, fpErr))
		} else {
			fingerprint = fp
			embeddingDimension = dim
		}
	}
	info.SetEstimatePromptTokens(usage.PromptTokens)

	if unpriced || options.skipLog {
		// 不计费、不记录消费日志（未配置价格的探测请求 / 微小验证请求）
		return testResult{
			context:            c,
			fingerprint:        fingerprint,
			embeddingDimension: embeddingDimension,
		}
	}

	quota, tieredResult := settleTestQuota(info, priceData, usage)
	tok := time.Now()
	milliseconds := tok.Sub(tik).Milliseconds()
	consumedTime := float64(milliseconds) / 1000.0
	other := buildTestLogOther(c, info, priceData, usage, tieredResult)
	// 数据看板缓存命中率：与 PostTextConsumeQuota 同口径——OpenAI 语义日志 prompt 已含缓存读；
	// Claude 语义（含最终上游请求格式为 Claude Messages）日志 prompt 为纯 input，分母需加回 cache_read
	promptTokensWithCache := usage.PromptTokens
	if usage.UsageSemantic == "anthropic" || info.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		promptTokensWithCache += usage.PromptTokensDetails.CachedTokens
	}
	logContent := options.logContent
	if logContent == "" {
		logContent = "模型测试"
	}
	model.RecordConsumeLog(c, testUserID, model.RecordConsumeLogParams{
		ChannelId:             channel.Id,
		PromptTokens:          usage.PromptTokens,
		CompletionTokens:      usage.CompletionTokens,
		ModelName:             info.OriginModelName,
		TokenName:             "模型测试",
		Quota:                 quota,
		Content:               logContent,
		UseTimeSeconds:        int(consumedTime),
		IsStream:              info.IsStream,
		Group:                 info.UsingGroup,
		Other:                 other,
		CacheTokens:           usage.PromptTokensDetails.CachedTokens,
		CacheCreationTokens:   usage.PromptTokensDetails.CachedCreationTokens,
		PromptTokensWithCache: promptTokensWithCache,
	})
	common.SysLog(fmt.Sprintf("testing channel #%d, response: \n%s", channel.Id, string(respBody)))
	return testResult{
		context:            c,
		localErr:           nil,
		newAPIError:        nil,
		fingerprint:        fingerprint,
		embeddingDimension: embeddingDimension,
	}
}

func attachTestBillingRequestInput(info *relaycommon.RelayInfo, request dto.Request) error {
	if info == nil {
		return nil
	}

	input, err := helper.BuildBillingExprRequestInputFromRequest(request, info.RequestHeaders)
	if err != nil {
		return err
	}
	info.BillingRequestInput = &input
	return nil
}

func settleTestQuota(info *relaycommon.RelayInfo, priceData types.PriceData, usage *dto.Usage) (int, *billingexpr.TieredResult) {
	if usage != nil && info != nil && info.TieredBillingSnapshot != nil {
		isClaudeUsageSemantic := usage.UsageSemantic == "anthropic" || info.GetFinalRequestRelayFormat() == types.RelayFormatClaude
		usedVars := billingexpr.UsedVars(info.TieredBillingSnapshot.ExprString)
		if ok, quota, result := service.TryTieredSettle(info, service.BuildTieredTokenParams(usage, isClaudeUsageSemantic, usedVars)); ok {
			return quota, result
		}
	}

	quota := 0
	if !priceData.UsePrice {
		quota = usage.PromptTokens + int(math.Round(float64(usage.CompletionTokens)*priceData.CompletionRatio))
		quota = int(math.Round(float64(quota) * priceData.ModelRatio))
		if priceData.ModelRatio != 0 && quota <= 0 {
			quota = 1
		}
		return quota, nil
	}

	return int(priceData.ModelPrice * common.QuotaPerUnit), nil
}

func buildTestLogOther(c *gin.Context, info *relaycommon.RelayInfo, priceData types.PriceData, usage *dto.Usage, tieredResult *billingexpr.TieredResult) map[string]interface{} {
	other := service.GenerateTextOtherInfo(c, info, priceData.ModelRatio, priceData.GroupRatioInfo.GroupRatio, priceData.CompletionRatio,
		usage.PromptTokensDetails.CachedTokens, priceData.CacheRatio, priceData.ModelPrice, priceData.GroupRatioInfo.GroupSpecialRatio)
	// 与 PostTextConsumeQuota 保持一致：Claude 语义日志 prompt 为纯 input，
	// 重建时需凭该标记把 cache_read 加回命中率分母。
	if usage.UsageSemantic == "anthropic" || info.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		other["usage_semantic"] = "anthropic"
	}
	if tieredResult != nil {
		service.InjectTieredBillingInfo(other, info, tieredResult)
	}
	return other
}

func coerceTestUsage(usageAny any, isStream bool, estimatePromptTokens int) (*dto.Usage, error) {
	switch u := usageAny.(type) {
	case *dto.Usage:
		return u, nil
	case dto.Usage:
		return &u, nil
	case nil:
		if !isStream {
			return nil, errors.New("usage is nil")
		}
		usage := &dto.Usage{
			PromptTokens: estimatePromptTokens,
		}
		usage.TotalTokens = usage.PromptTokens
		return usage, nil
	default:
		if !isStream {
			return nil, fmt.Errorf("invalid usage type: %T", usageAny)
		}
		usage := &dto.Usage{
			PromptTokens: estimatePromptTokens,
		}
		usage.TotalTokens = usage.PromptTokens
		return usage, nil
	}
}

func readTestResponseBody(body io.ReadCloser, isStream bool) ([]byte, error) {
	defer func() { _ = body.Close() }()
	const maxStreamLogBytes = 8 << 10
	if isStream {
		return io.ReadAll(io.LimitReader(body, maxStreamLogBytes))
	}
	return io.ReadAll(body)
}

// computeEmbeddingFingerprint 计算渠道测试 embedding 响应的 MD5 指纹与向量维度。
//
// 指纹算法约定（外部按此约定可复算出相同指纹）：
//   - 固定输入文本：渠道测试 embedding 请求使用 "hello world"（见 buildTestRequest）。
//   - 向量序列化（[]float64 路径）：按响应 data 数组顺序，对每个 float64 取
//     math.Float64bits(v) 得到 IEEE 754 原始位模式，以小端序 8 字节写入 buffer，
//     全部拼接后对 buffer 计算 MD5，输出 32 位 hex 字符串。
//   - 保持 +0 / -0 的位模式区分，禁止做零值归一化（防止指纹漂移）。
//   - 上游返回 NaN/±Inf 时，JSON 无对应字面量，encoding/json 解析必然失败 →
//     本函数返回 error，调用方仅记录日志，不阻断测试。
//   - base64 字符串路径（上游返回字符串形式 embedding）：按 data 数组顺序拼接各字符串，
//     每个字符串末尾追加一个 0x00 分隔符（消除 "ab"+"c" 与 "a"+"bc" 的拼接歧义），
//     对拼接结果计算 MD5，输出 32 位 hex 字符串。
//
// 维度（第二个返回值）取 data 首项的向量维度：float 数组即元素个数；
// base64 字符串按 OpenAI 规范（encoding_format=base64）为 float32 小端数组，
// 维度 = 解码字节数 / 4。解码失败或字节数非 4 的倍数时维度返回 0（未知），
// 指纹不受影响、仍正常返回。
//
// 解析优先级：先尝试 dto.EmbeddingResponse（[]float64 向量）；若 json.Unmarshal
// 失败（常见于上游返回 base64 字符串），再 fallback 按 dto.FlexibleEmbeddingResponse
// （Embedding any）解析，用 type switch 区分 []interface{}（复用向量路径）与 string
// （走 base64 路径）。data 为空或均无法解析 → 返回 error。
func computeEmbeddingFingerprint(respBody []byte) (string, int, error) {
	var embeddingResp dto.EmbeddingResponse
	if err := json.Unmarshal(respBody, &embeddingResp); err == nil {
		if len(embeddingResp.Data) == 0 {
			return "", 0, errors.New("embedding response has empty data")
		}
		buf := make([]byte, 0, len(embeddingResp.Data)*8)
		for _, item := range embeddingResp.Data {
			for _, v := range item.Embedding {
				var b [8]byte
				binary.LittleEndian.PutUint64(b[:], math.Float64bits(v))
				buf = append(buf, b[:]...)
			}
		}
		return common.Md5(buf), len(embeddingResp.Data[0].Embedding), nil
	}

	var flexResp dto.FlexibleEmbeddingResponse
	if err := json.Unmarshal(respBody, &flexResp); err != nil {
		return "", 0, fmt.Errorf("failed to unmarshal embedding response: %w", err)
	}
	if len(flexResp.Data) == 0 {
		return "", 0, errors.New("embedding response has empty data")
	}

	// 探测首项类型，决定走向量路径还是字符串路径。
	// 混合类型（部分数组、部分字符串）视为非法，返回 error。
	hasFloatArr, hasStr := false, false
	for _, item := range flexResp.Data {
		switch item.Embedding.(type) {
		case []interface{}:
			hasFloatArr = true
		case string:
			hasStr = true
		default:
			return "", 0, fmt.Errorf("unsupported embedding type: %T", item.Embedding)
		}
	}
	if hasFloatArr && hasStr {
		return "", 0, errors.New("mixed embedding types in response data")
	}

	if hasFloatArr {
		buf := make([]byte, 0, len(flexResp.Data)*8)
		for _, item := range flexResp.Data {
			arr, ok := item.Embedding.([]interface{})
			if !ok {
				return "", 0, fmt.Errorf("embedding is not []interface{}: %T", item.Embedding)
			}
			for _, e := range arr {
				v, ok := e.(float64)
				if !ok {
					return "", 0, fmt.Errorf("embedding element is not float64: %T", e)
				}
				var b [8]byte
				binary.LittleEndian.PutUint64(b[:], math.Float64bits(v))
				buf = append(buf, b[:]...)
			}
		}
		dimension := 0
		if first, ok := flexResp.Data[0].Embedding.([]interface{}); ok {
			dimension = len(first)
		}
		return common.Md5(buf), dimension, nil
	}

	// base64 字符串路径：每个字符串后追加 0x00 分隔符。
	var buf bytes.Buffer
	for _, item := range flexResp.Data {
		s, ok := item.Embedding.(string)
		if !ok {
			return "", 0, fmt.Errorf("embedding is not string: %T", item.Embedding)
		}
		buf.WriteString(s)
		buf.WriteByte(0x00)
	}
	firstStr, _ := flexResp.Data[0].Embedding.(string)
	return common.Md5(buf.Bytes()), base64EmbeddingDimension(firstStr), nil
}

// base64EmbeddingDimension 解码 base64 embedding 并按 float32（4 字节）换算维度。
// 解码失败或字节数非 4 的倍数时返回 0（未知）；依次尝试标准与无填充两种字母表。
func base64EmbeddingDimension(encoded string) int {
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(encoded)
		if err != nil {
			return 0
		}
	}
	// 非 float32 数组的整数倍时无法确定维度，按未知处理
	if len(decoded)%4 != 0 {
		return 0
	}
	return len(decoded) / 4
}

func detectErrorFromTestResponseBody(respBody []byte) error {
	b := bytes.TrimSpace(respBody)
	if len(b) == 0 {
		return nil
	}
	if message := detectErrorMessageFromJSONBytes(b); message != "" {
		return fmt.Errorf("upstream error: %s", message)
	}

	for _, line := range bytes.Split(b, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}
		if message := detectErrorMessageFromJSONBytes(payload); message != "" {
			return fmt.Errorf("upstream error: %s", message)
		}
	}

	return nil
}

func validateStreamTestResponseBody(respBody []byte) error {
	b := bytes.TrimSpace(respBody)
	if len(b) == 0 {
		return errors.New("stream response body is empty")
	}

	for _, line := range bytes.Split(b, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}

		return nil
	}

	return errors.New("stream response body does not contain a valid stream event")
}

func validateTestResponseBody(respBody []byte, isStream bool) error {
	if bodyErr := detectErrorFromTestResponseBody(respBody); bodyErr != nil {
		return bodyErr
	}
	if isStream {
		return validateStreamTestResponseBody(respBody)
	}
	return nil
}

func shouldUseStreamForAutomaticChannelTest(channel *model.Channel) bool {
	return channel != nil && channel.Type == constant.ChannelTypeCodex
}

func detectErrorMessageFromJSONBytes(jsonBytes []byte) string {
	if len(jsonBytes) == 0 {
		return ""
	}
	if jsonBytes[0] != '{' && jsonBytes[0] != '[' {
		return ""
	}
	errVal := gjson.GetBytes(jsonBytes, "error")
	if !errVal.Exists() || errVal.Type == gjson.Null {
		return ""
	}

	message := gjson.GetBytes(jsonBytes, "error.message").String()
	if message == "" {
		message = gjson.GetBytes(jsonBytes, "error.error.message").String()
	}
	if message == "" && errVal.Type == gjson.String {
		message = errVal.String()
	}
	if message == "" {
		message = errVal.Raw
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return "upstream returned error payload"
	}
	return message
}

// antiCacheSuffix 返回用于防止缓存命中的当前时间后缀。
// 格式： "[2026-07-21 14:30:05.123 +08:00]"（本地时区，毫秒精度）。
func antiCacheSuffix() string {
	return "[" + time.Now().Format("2006-01-02 15:04:05.000 -07:00") + "]"
}

// applyAntiCache 为文本类测试请求注入时间后缀，防止上游缓存命中导致无法诊断可用性。
// 仅处理 chat / responses 类请求；embedding/rerank/image/compaction 返回原请求不变。
// 该函数仅在渠道测试路径调用，不影响正式业务请求。
func applyAntiCache(req dto.Request, enabled bool) dto.Request {
	if !enabled {
		return req
	}
	suffix := antiCacheSuffix()

	switch r := req.(type) {
	case *dto.GeneralOpenAIRequest:
		// chat / openai / anthropic / gemini
		if len(r.Messages) > 0 {
			// 只改写最后一条 user 消息，避免改动 system 消息
			for i := len(r.Messages) - 1; i >= 0; i-- {
				if r.Messages[i].Role != "user" {
					continue
				}
				// 仅处理字符串型 content；数组型 content 不注入（避免破坏多模态结构）
				if content, ok := r.Messages[i].Content.(string); ok {
					r.Messages[i].Content = content + " " + suffix
				}
				break
			}
		}
		return r
	case *dto.OpenAIResponsesRequest:
		// OpenAI Responses (/v1/responses)，Input 是 json.RawMessage
		// 解析后改写最后一条 user content，再序列化回去
		if len(r.Input) > 0 {
			var msgs []map[string]interface{}
			if err := json.Unmarshal(r.Input, &msgs); err == nil {
				for i := len(msgs) - 1; i >= 0; i-- {
					if role, _ := msgs[i]["role"].(string); role == "user" {
						if content, _ := msgs[i]["content"].(string); content != "" {
							msgs[i]["content"] = content + " " + suffix
							break
						}
					}
				}
				if b, err := json.Marshal(msgs); err == nil {
					r.Input = json.RawMessage(b)
				}
			}
		}
		return r
	}
	return req
}

// webToolsTestResponse 处理网页工具端点的渠道测试响应：
// 读取上游响应体、按端点校验 JSON 结构、原样写入测试记录器（供测试结果展示），
// 返回按次计费 usage（与正式链路一致按 1 次计）。
func webToolsTestResponse(c *gin.Context, httpResp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	if httpResp == nil || httpResp.Body == nil {
		return nil, types.NewOpenAIError(errors.New("empty web tools test response"), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	defer httpResp.Body.Close()
	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	switch info.RelayMode {
	case relayconstant.RelayModeWebSearch:
		var parsed dto.WebSearchResponse
		if err := common.Unmarshal(respBody, &parsed); err != nil {
			return nil, types.NewOpenAIError(fmt.Errorf("invalid web search response: %w", err), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	default:
		var parsed dto.WebFetchResponse
		if err := common.Unmarshal(respBody, &parsed); err != nil {
			return nil, types.NewOpenAIError(fmt.Errorf("invalid web fetch response: %w", err), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}
	c.Data(http.StatusOK, "application/json", respBody)
	usage := &dto.Usage{
		TotalTokens:      1,
		PromptTokens:     1,
		CompletionTokens: 0,
	}
	return usage, nil
}

func buildTestRequest(model string, endpointType string, _ *model.Channel, isStream bool) dto.Request {
	testResponsesInput := json.RawMessage(`[{"role":"user","content":"hi"}]`)

	// 根据端点类型构建不同的测试请求
	if endpointType != "" {
		switch constant.EndpointType(endpointType) {
		case constant.EndpointTypeEmbeddings:
			// 返回 EmbeddingRequest
			return &dto.EmbeddingRequest{
				Model: model,
				Input: []any{"hello world"},
			}
		case constant.EndpointTypeTTS:
			// 语音合成测试请求（上游无 model 参数，声音/格式由适配器补默认值）
			return &dto.AudioRequest{
				Model:          model,
				Input:          "DeepSeek",
				ResponseFormat: "wav",
			}
		case constant.EndpointTypeASR:
			// 语音识别测试请求，音频文件由 multipart 请求体提供
			return &dto.AudioRequest{
				Model:          model,
				ResponseFormat: "json",
			}
		case constant.EndpointTypeImageGeneration:
			// 返回 ImageRequest
			return &dto.ImageRequest{
				Model:  model,
				Prompt: "a cute cat",
				N:      lo.ToPtr(uint(1)),
				Size:   "1024x1024",
			}
		case constant.EndpointTypeJinaRerank:
			// 返回 RerankRequest
			return &dto.RerankRequest{
				Model:     model,
				Query:     "What is Deep Learning?",
				Documents: []any{"Deep Learning is a subset of machine learning.", "Machine learning is a field of artificial intelligence."},
				TopN:      lo.ToPtr(2),
			}
		case constant.EndpointTypeSystemOne:
			// 返回 SystemOneRequest（决策模型，非流式）
			return &dto.SystemOneRequest{
				Model: model,
				State: json.RawMessage(`"A customer submitted a support ticket asking for a refund because the product arrived damaged."`),
				Questions: map[string]dto.SystemOneQuestion{
					"category": {
						Type:         dto.SystemOneQuestionTypeChoice,
						Instructions: "Classify the support ticket",
						Criteria:     json.RawMessage(`{"billing":"Refund or charge related issues","quality":"Product defect or damage","other":"Anything else"}`),
					},
				},
			}
		case constant.EndpointTypeWebSearch:
			// 网页搜索端点测试请求（按次计费，count 不影响价格）
			return &dto.WebSearchRequest{
				Model: model,
				Query: "DeepSeek",
				Count: lo.ToPtr(3),
			}
		case constant.EndpointTypeWebFetch:
			// 网页抓取端点测试请求（目标选择稳定的小型页面）
			return &dto.WebFetchRequest{
				Model: model,
				Url:   "https://example.com",
			}
		case constant.EndpointTypeOpenAIResponse:
			// 返回 OpenAIResponsesRequest
			return &dto.OpenAIResponsesRequest{
				Model:  model,
				Input:  json.RawMessage(`[{"role":"user","content":"hi"}]`),
				Stream: lo.ToPtr(isStream),
			}
		case constant.EndpointTypeOpenAIResponseCompact:
			// 返回 OpenAIResponsesCompactionRequest
			return &dto.OpenAIResponsesCompactionRequest{
				Model: model,
				Input: testResponsesInput,
			}
		case constant.EndpointTypeAnthropic, constant.EndpointTypeGemini, constant.EndpointTypeOpenAI:
			// 返回 GeneralOpenAIRequest
			maxTokens := uint(16)
			if constant.EndpointType(endpointType) == constant.EndpointTypeGemini {
				maxTokens = 3000
			}
			req := &dto.GeneralOpenAIRequest{
				Model:  model,
				Stream: lo.ToPtr(isStream),
				Messages: []dto.Message{
					{
						Role:    "user",
						Content: "hi",
					},
				},
				MaxTokens: lo.ToPtr(maxTokens),
			}
			if isStream {
				req.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
			}
			return req
		}
	}

	// 自动检测逻辑（保持原有行为）
	if strings.Contains(strings.ToLower(model), "rerank") {
		return &dto.RerankRequest{
			Model:     model,
			Query:     "What is Deep Learning?",
			Documents: []any{"Deep Learning is a subset of machine learning.", "Machine learning is a field of artificial intelligence."},
			TopN:      lo.ToPtr(2),
		}
	}

	// 先判断是否为 Embedding 模型
	if strings.Contains(strings.ToLower(model), "embedding") ||
		strings.HasPrefix(model, "m3e") ||
		strings.Contains(model, "bge-") {
		// 返回 EmbeddingRequest
		return &dto.EmbeddingRequest{
			Model: model,
			Input: []any{"hello world"},
		}
	}

	// Responses compaction models (must use /v1/responses/compact)
	if strings.HasSuffix(model, ratio_setting.CompactModelSuffix) {
		return &dto.OpenAIResponsesCompactionRequest{
			Model: model,
			Input: testResponsesInput,
		}
	}

	// Responses-only models (e.g. codex series)
	if strings.Contains(strings.ToLower(model), "codex") {
		return &dto.OpenAIResponsesRequest{
			Model:  model,
			Input:  json.RawMessage(`[{"role":"user","content":"hi"}]`),
			Stream: lo.ToPtr(isStream),
		}
	}

	// Chat/Completion 请求 - 返回 GeneralOpenAIRequest
	testRequest := &dto.GeneralOpenAIRequest{
		Model:  model,
		Stream: lo.ToPtr(isStream),
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: "hi",
			},
		},
	}
	if isStream {
		testRequest.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
	}

	if dto.IsOpenAIReasoningOModel(model) {
		testRequest.MaxCompletionTokens = lo.ToPtr(uint(16))
	} else if strings.Contains(model, "thinking") {
		if !strings.Contains(model, "claude") {
			testRequest.MaxTokens = lo.ToPtr(uint(50))
		}
	} else if strings.Contains(model, "gemini") {
		testRequest.MaxTokens = lo.ToPtr(uint(3000))
	} else {
		testRequest.MaxTokens = lo.ToPtr(uint(16))
	}

	return testRequest
}

// buildTestAudioTranscriptionBody 构造渠道测试用的语音识别 multipart 请求体：
// 含 model 字段与一段 1 秒静音 WAV（16kHz/16bit/单声道），
// 供适配器按真实转写请求路径完成文件解析与上游转发
func buildTestAudioTranscriptionBody(modelName string) ([]byte, string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("model", modelName); err != nil {
		return nil, "", err
	}
	part, err := writer.CreateFormFile("file", "channel_test.wav")
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(buildTestWAV()); err != nil {
		return nil, "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}

// buildTestWAV 生成 1 秒 16kHz/16bit/单声道静音 WAV，用于语音识别渠道测试
func buildTestWAV() []byte {
	return encodeTestWAV(make([]byte, detailedTestAudioSampleRate*2))
}

func TestChannel(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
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
	//defer func() {
	//	if channel.ChannelInfo.IsMultiKey {
	//		go func() { _ = channel.SaveChannelInfo() }()
	//	}
	//}()
	testModel := c.Query("model")
	endpointType := c.Query("endpoint_type")
	isStream, _ := strconv.ParseBool(c.Query("stream"))
	testUserID, err := resolveChannelTestUserID(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	tik := time.Now()
	result := testChannel(channel, testUserID, testModel, endpointType, isStream)
	if result.localErr != nil {
		resp := gin.H{
			"success": false,
			"message": result.localErr.Error(),
			"time":    0.0,
		}
		if result.newAPIError != nil {
			resp["error_code"] = result.newAPIError.GetErrorCode()
		}
		c.JSON(http.StatusOK, resp)
		return
	}
	tok := time.Now()
	milliseconds := tok.Sub(tik).Milliseconds()
	go channel.UpdateResponseTime(milliseconds)
	consumedTime := float64(milliseconds) / 1000.0
	if result.newAPIError != nil {
		c.JSON(http.StatusOK, gin.H{
			"success":    false,
			"message":    result.newAPIError.Error(),
			"time":       consumedTime,
			"error_code": result.newAPIError.GetErrorCode(),
		})
		return
	}
	successResp := gin.H{
		"success": true,
		"message": "",
		"time":    consumedTime,
	}
	if result.fingerprint != "" {
		successResp["fingerprint"] = result.fingerprint
	}
	// embedding 测试额外返回向量维度；0 表示未知（base64 无法按 float32 解码等场景）
	if result.embeddingDimension > 0 {
		successResp["dimension"] = result.embeddingDimension
	}
	c.JSON(http.StatusOK, successResp)
}

var testAllChannelsLock sync.Mutex
var testAllChannelsRunning bool = false

func testAllChannels(notify bool) error {
	testUserID, err := resolveChannelTestUserID(nil)
	if err != nil {
		return err
	}

	testAllChannelsLock.Lock()
	if testAllChannelsRunning {
		testAllChannelsLock.Unlock()
		return errors.New("测试已在运行中")
	}
	testAllChannelsRunning = true
	testAllChannelsLock.Unlock()
	channels, getChannelErr := model.GetAllChannels(0, 0, true, false)
	if getChannelErr != nil {
		return getChannelErr
	}
	var disableThreshold = int64(common.ChannelDisableThreshold * 1000)
	if disableThreshold == 0 {
		disableThreshold = 10000000 // a impossible value
	}
	gopool.Go(func() {
		// 使用 defer 确保无论如何都会重置运行状态，防止死锁
		defer func() {
			testAllChannelsLock.Lock()
			testAllChannelsRunning = false
			testAllChannelsLock.Unlock()
		}()

		for _, channel := range channels {
			// 定时关闭的渠道同样跳过测试，避免测试失败把定时关闭状态覆写为自动禁用
			if channel.Status == common.ChannelStatusManuallyDisabled || channel.Status == common.ChannelStatusScheduledDisabled {
				continue
			}
			isChannelEnabled := channel.Status == common.ChannelStatusEnabled
			tik := time.Now()
			result := testChannel(channel, testUserID, "", "", shouldUseStreamForAutomaticChannelTest(channel))
			tok := time.Now()
			milliseconds := tok.Sub(tik).Milliseconds()

			shouldBanChannel := false
			newAPIError := result.newAPIError
			// request error disables the channel
			if newAPIError != nil {
				shouldBanChannel = service.ShouldDisableChannel(result.newAPIError)
			}

			// 当错误检查通过，才检查响应时间
			if common.AutomaticDisableChannelEnabled && !shouldBanChannel {
				if milliseconds > disableThreshold {
					err := fmt.Errorf("响应时间 %.2fs 超过阈值 %.2fs", float64(milliseconds)/1000.0, float64(disableThreshold)/1000.0)
					newAPIError = types.NewOpenAIError(err, types.ErrorCodeChannelResponseTimeExceeded, http.StatusRequestTimeout)
					shouldBanChannel = true
				}
			}

			// disable channel
			if isChannelEnabled && shouldBanChannel && channel.GetAutoBan() {
				processChannelError(result.context, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(result.context, constant.ContextKeyChannelKey), channel.GetAutoBan(), channel.GetDisable429Ban()), newAPIError)
			}

			// enable channel
			if !isChannelEnabled && service.ShouldEnableChannel(newAPIError, channel.Status) {
				service.EnableChannel(channel.Id, common.GetContextKeyString(result.context, constant.ContextKeyChannelKey), channel.Name)
			}

			channel.UpdateResponseTime(milliseconds)
			time.Sleep(common.RequestInterval)
		}

		if notify {
			service.NotifyRootUser(dto.NotifyTypeChannelTest, "通道测试完成", "所有通道测试已完成")
		}
	})
	return nil
}

func TestAllChannels(c *gin.Context) {
	err := testAllChannels(true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

var autoTestChannelsOnce sync.Once

func AutomaticallyTestChannels() {
	// 只在Master节点定时测试渠道
	if !common.IsMasterNode {
		return
	}
	autoTestChannelsOnce.Do(func() {
		for {
			if !operation_setting.GetMonitorSetting().AutoTestChannelEnabled {
				time.Sleep(1 * time.Minute)
				continue
			}
			for {
				frequency := operation_setting.GetMonitorSetting().AutoTestChannelMinutes
				time.Sleep(time.Duration(int(math.Round(frequency))) * time.Minute)
				common.SysLog(fmt.Sprintf("automatically test channels with interval %f minutes", frequency))
				common.SysLog("automatically testing all channels")
				_ = testAllChannels(false)
				common.SysLog("automatically channel test finished")
				if !operation_setting.GetMonitorSetting().AutoTestChannelEnabled {
					break
				}
			}
		}
	})
}
