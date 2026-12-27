package controller

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// capabilityFakeUpstream 是按请求内容回应的假上游：只实现 /v1/models 与 /v1/chat/completions，
// 其余路径一律 404
type capabilityFakeUpstream struct {
	url    string
	models string
	chat   func(body []byte, writer http.ResponseWriter)
	calls  atomic.Int32
	mutex  sync.Mutex
	bodies [][]byte
}

func newCapabilityFakeUpstream(t *testing.T, models string, chat func(body []byte, writer http.ResponseWriter)) *capabilityFakeUpstream {
	t.Helper()
	upstream := &capabilityFakeUpstream{models: models, chat: chat}
	server := httptest.NewServer(http.HandlerFunc(upstream.serve))
	upstream.url = server.URL
	t.Cleanup(server.Close)
	return upstream
}

func (u *capabilityFakeUpstream) serve(writer http.ResponseWriter, request *http.Request) {
	body, err := io.ReadAll(request.Body)
	u.calls.Add(1)
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	u.mutex.Lock()
	u.bodies = append(u.bodies, body)
	u.mutex.Unlock()
	switch request.URL.Path {
	case "/v1/models":
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(u.models))
	case "/v1/chat/completions":
		u.chat(body, writer)
	default:
		writeCapabilityOpenAIError(writer, http.StatusNotFound, "Not Found")
	}
}

func (u *capabilityFakeUpstream) chatBodies() [][]byte {
	u.mutex.Lock()
	defer u.mutex.Unlock()
	bodies := make([][]byte, 0, len(u.bodies))
	for _, body := range u.bodies {
		if len(body) > 0 && gjson.GetBytes(body, "messages").Exists() {
			bodies = append(bodies, body)
		}
	}
	return bodies
}

// setupCapabilityHandlerTest 准备管理员、日志表与指定类型的渠道（指向假上游）
func setupCapabilityHandlerTest(t *testing.T, userID, channelID, channelType int, models, baseURL string) *model.Channel {
	t.Helper()
	db := setupEndpointFilterTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	require.NoError(t, db.Create(&model.User{
		Id:       userID,
		Username: fmt.Sprintf("capability-test-admin-%d", userID),
		Role:     common.RoleRootUser,
		Group:    "default",
		Status:   common.UserStatusEnabled,
		Quota:    1000000,
	}).Error)
	channel := &model.Channel{
		Id:      channelID,
		Name:    "capability-fake-upstream",
		Type:    channelType,
		Key:     "test-key",
		BaseURL: lo.ToPtr(baseURL),
		Models:  models,
		Group:   "default",
		Status:  common.ChannelStatusEnabled,
	}
	require.NoError(t, db.Create(channel).Error)
	service.InitHttpClient()
	return channel
}

// newCapabilityTestContext 构造带管理员身份的 gin 上下文，供直接调用 prober 的测试使用
func newCapabilityTestContext(userID int) *gin.Context {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test/0/capability", nil)
	ginContext.Set("id", userID)
	return ginContext
}

func postCapabilityHandler(t *testing.T, userID, channelID int, body string) (channelCapabilityProbeResponse, string, bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/channel/test/%d/capability", channelID), strings.NewReader(body))
	ginContext.Request.Header.Set("Content-Type", "application/json")
	ginContext.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channelID)}}
	ginContext.Set("id", userID)
	TestChannelCapability(ginContext)

	var response struct {
		Success bool                           `json:"success"`
		Message string                         `json:"message"`
		Data    channelCapabilityProbeResponse `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	assertNoGoFieldNames(t, recorder.Body.Bytes())
	return response.Data, response.Message, response.Success
}

// assertNoGoFieldNames 接口响应以 snake_case 键交给前端：出现以大写字母开头的键，
// 说明某个结构体漏了 json 标签、字段按 Go 字段名序列化了（前端按 snake_case 读取会得到 undefined）
func assertNoGoFieldNames(t *testing.T, body []byte) {
	t.Helper()
	var decoded any
	require.NoError(t, common.Unmarshal(body, &decoded))
	var walk func(value any)
	walk = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			for key, child := range typed {
				if key != "" {
					require.False(t, key[0] >= 'A' && key[0] <= 'Z', "response key %q looks like a Go field name: %s", key, body)
				}
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		}
	}
	walk(decoded)
}

func postApplyHandler(t *testing.T, userID, channelID int, body string) ([]channelCapabilityApplyResult, string, bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/channel/test/%d/capability/apply", channelID), strings.NewReader(body))
	ginContext.Request.Header.Set("Content-Type", "application/json")
	ginContext.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channelID)}}
	ginContext.Set("id", userID)
	ApplyChannelCapabilityProbe(ginContext)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			Results []channelCapabilityApplyResult `json:"results"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	assertNoGoFieldNames(t, recorder.Body.Bytes())
	return response.Data.Results, response.Message, response.Success
}

// ---- 假上游的应答 ----

func writeCapabilityChatCompletion(writer http.ResponseWriter, content string, promptTokens, completionTokens, reasoningTokens int) {
	usage := map[string]any{"prompt_tokens": promptTokens, "completion_tokens": completionTokens, "total_tokens": promptTokens + completionTokens}
	if reasoningTokens > 0 {
		usage["completion_tokens_details"] = map[string]any{"reasoning_tokens": reasoningTokens}
	}
	writeDetailedFakeJSON(writer, map[string]any{
		"id": "chatcmpl-capability", "object": "chat.completion", "created": 1, "model": "capability-probe-model",
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"}},
		"usage":   usage,
	})
}

func writeCapabilityOpenAIError(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	data, _ := common.Marshal(map[string]any{
		"error": map[string]any{"message": message, "type": "invalid_request_error", "code": "invalid_request_error"},
	})
	_, _ = writer.Write(data)
}

// capabilityMessageChars 统计请求体里所有消息的字符数
func capabilityMessageChars(body []byte) int {
	total := 0
	for _, message := range gjson.GetBytes(body, "messages").Array() {
		content := message.Get("content")
		if content.Type == gjson.String {
			total += len(content.String())
			continue
		}
		for _, part := range content.Array() {
			total += len(part.Get("text").String())
		}
	}
	return total
}

func TestCapabilityProbeHandlerRunsEveryStepAgainstFakeOpenAIUpstream(t *testing.T) {
	// 不开启自用模式：模型保持「未配置价格」，验证 allowUnpriced 放行且不计费
	withFixedDetailedTestRand(t)
	fixture, err := newDetailedModalityFixture(detailedTestItemImage, fixedDetailedTestRand())
	require.NoError(t, err)

	upstream := newCapabilityFakeUpstream(t,
		`{"object":"list","data":[{"id":"capability-probe-model","context_length":200000,"top_provider":{"max_completion_tokens":8192}}]}`,
		func(body []byte, writer http.ResponseWriter) {
			for _, part := range gjson.GetBytes(body, "messages.0.content").Array() {
				switch part.Get("type").String() {
				case "image_url":
					writeCapabilityChatCompletion(writer, fixture.expected, 100, 5, 0)
					return
				case "video_url":
					writeCapabilityOpenAIError(writer, http.StatusBadRequest, "video input is not supported by this model")
					return
				}
			}
			writeCapabilityChatCompletion(writer, "OK", 100, 5, 0)
		})
	setupCapabilityHandlerTest(t, 9301, 9401, constant.ChannelTypeOpenAI, "capability-probe-model", upstream.url)

	// 元数据：上游 /models 给出提示，本地尚无记录
	data, message, success := postCapabilityHandler(t, 9301, 9401, `{"model":"capability-probe-model","step":{"kind":"metadata"}}`)
	require.True(t, success, message)
	require.Equal(t, capabilityProbeStepMetadata, data.Kind)
	require.Equal(t, 200000, data.Metadata.Hints.ContextLength)
	require.Equal(t, 8192, data.Metadata.Hints.MaxOutputTokens)
	require.Equal(t, "capability-probe-model", data.Metadata.UpstreamName)
	require.Empty(t, data.Metadata.UpstreamError)
	require.Nil(t, data.Metadata.Existing)

	// 端点：openai 可用；anthropic / gemini 经网关格式转换后走同一个聊天接口，同样可用；
	// 其余路径 404 视为不支持；realtime 握手失败也记为不支持
	data, message, success = postCapabilityHandler(t, 9301, 9401, `{"model":"capability-probe-model","step":{"kind":"endpoint"}}`)
	require.True(t, success, message)
	require.Len(t, data.Endpoints, len(capabilityProbeEndpointTypes))
	statusByType := map[string]string{}
	for _, endpoint := range data.Endpoints {
		statusByType[endpoint.Type] = endpoint.Status
	}
	for _, endpointType := range capabilityProbeEndpointTypes {
		expected := capabilityEndpointUnsupported
		if endpointType == "openai" || endpointType == "anthropic" || endpointType == "gemini" {
			expected = capabilityEndpointSupported
		}
		require.Equal(t, expected, statusByType[endpointType], endpointType)
	}

	// 图片输入：上游按素材回答 → 支持；视频输入：上游明确拒绝 → 不支持
	data, message, success = postCapabilityHandler(t, 9301, 9401, `{"model":"capability-probe-model","step":{"kind":"modality","item":"image"}}`)
	require.True(t, success, message)
	require.True(t, data.Modality.Supported, data.Modality.Error)
	require.Equal(t, detailedTestStatusPassed, data.Modality.Status)
	data, message, success = postCapabilityHandler(t, 9301, 9401, `{"model":"capability-probe-model","step":{"kind":"modality","item":"video"}}`)
	require.True(t, success, message)
	require.False(t, data.Modality.Supported)
	require.Equal(t, detailedTestStatusFailed, data.Modality.Status)

	// 非法参数：不发起上游请求
	calls := upstream.calls.Load()
	for _, body := range []string{
		`{"model":"capability-probe-model","step":{"kind":"endpoint","endpoint_types":["hologram"]}}`,
		`{"model":"capability-probe-model","step":{"kind":"context","prompt_chars":0}}`,
		`{"model":"capability-probe-model","step":{"kind":"context","prompt_chars":` + fmt.Sprint(capabilityContextMaxChars+1) + `}}`,
		`{"model":"capability-probe-model","step":{"kind":"teleport"}}`,
		`{"model":"capability-probe-model","step":{"kind":"modality","item":"pdf"}}`,
		`{"step":{"kind":"metadata"}}`,
	} {
		_, message, success = postCapabilityHandler(t, 9301, 9401, body)
		require.False(t, success, body)
	}
	require.Equal(t, calls, upstream.calls.Load())

	// 模型未配置价格：全部请求放行，且不记录消费日志
	var logCount int64
	require.NoError(t, model.DB.Model(&model.Log{}).Count(&logCount).Error)
	require.Zero(t, logCount, "未配置价格的探测请求不应写入消费日志")
}

func TestCapabilityProbeContextStepReportsAcceptedRejectedAndInconclusive(t *testing.T) {
	withSelfUseModeEnabled(t)
	upstream := newCapabilityFakeUpstream(t, `{"object":"list","data":[]}`, func(body []byte, writer http.ResponseWriter) {
		chars := capabilityMessageChars(body)
		switch {
		case chars > 2000000:
			writeCapabilityOpenAIError(writer, http.StatusRequestEntityTooLarge, "request body too large")
		case chars > 200000:
			writeCapabilityOpenAIError(writer, http.StatusBadRequest, "This model's maximum context length is 50000 tokens. However, your messages resulted in 62000 tokens.")
		default:
			writeCapabilityChatCompletion(writer, "OK", chars/4, 5, 0)
		}
	})
	setupCapabilityHandlerTest(t, 9302, 9402, constant.ChannelTypeOpenAI, "capability-probe-model", upstream.url)

	accepted, message, success := postCapabilityHandler(t, 9302, 9402, `{"model":"capability-probe-model","step":{"kind":"context","prompt_chars":100000}}`)
	require.True(t, success, message)
	require.True(t, accepted.Context.Accepted)
	require.Equal(t, 100000, accepted.Context.PromptChars)
	require.Equal(t, 25000, accepted.Context.PromptTokens)
	require.False(t, accepted.Context.Inconclusive)
	require.Zero(t, accepted.Context.StatusCode)

	rejected, message, success := postCapabilityHandler(t, 9302, 9402, `{"model":"capability-probe-model","step":{"kind":"context","prompt_chars":400000}}`)
	require.True(t, success, message)
	require.False(t, rejected.Context.Accepted)
	require.Equal(t, http.StatusBadRequest, rejected.Context.StatusCode)
	require.Equal(t, 50000, rejected.Context.ReportedLimit)
	require.Equal(t, 62000, rejected.Context.ReportedTokens)
	require.False(t, rejected.Context.Inconclusive)

	tooLarge, message, success := postCapabilityHandler(t, 9302, 9402, `{"model":"capability-probe-model","step":{"kind":"context","prompt_chars":3000000}}`)
	require.True(t, success, message)
	require.False(t, tooLarge.Context.Accepted)
	require.True(t, tooLarge.Context.Inconclusive, "请求体过大不是上下文超限的定论")
	require.Equal(t, http.StatusRequestEntityTooLarge, tooLarge.Context.StatusCode)

	// 请求体按 80 万字符拆成多条 user 消息，总长等于请求长度
	bodies := upstream.chatBodies()
	require.Len(t, bodies, 3)
	require.Equal(t, 4, len(gjson.GetBytes(bodies[2], "messages").Array()))
	require.Equal(t, 3000000, capabilityMessageChars(bodies[2]))
	for _, messagePart := range gjson.GetBytes(bodies[2], "messages").Array() {
		require.Equal(t, "user", messagePart.Get("role").String())
		require.LessOrEqual(t, len(messagePart.Get("content").String()), capabilityContextMessageChars)
	}
	require.Equal(t, "capability-probe-model", gjson.GetBytes(bodies[2], "model").String())
	// 三次请求的文本互为前缀
	first := gjson.GetBytes(bodies[0], "messages.0.content").String()
	require.Equal(t, first, gjson.GetBytes(bodies[1], "messages.0.content").String()[:len(first)])
}

func TestCapabilityProbeMaxOutputSearch(t *testing.T) {
	withSelfUseModeEnabled(t)
	newProber := func(t *testing.T, limit int, rejectMessage string, alwaysFail bool) *capabilityProber {
		t.Helper()
		upstream := newCapabilityFakeUpstream(t, `{"object":"list","data":[]}`, func(body []byte, writer http.ResponseWriter) {
			if alwaysFail {
				writeCapabilityOpenAIError(writer, http.StatusInternalServerError, "upstream exploded")
				return
			}
			requested := int(gjson.GetBytes(body, "max_tokens").Int())
			if limit > 0 && requested > limit {
				writeCapabilityOpenAIError(writer, http.StatusBadRequest, rejectMessage)
				return
			}
			writeCapabilityChatCompletion(writer, "OK", 10, 5, 0)
		})
		channel := setupCapabilityHandlerTest(t, 9303, 9403, constant.ChannelTypeOpenAI, "capability-probe-model", upstream.url)
		return &capabilityProber{ginContext: newCapabilityTestContext(9303), channel: channel, userID: 9303, model: "capability-probe-model", endpoint: "openai"}
	}

	t.Run("reported limit short-circuits", func(t *testing.T) {
		prober := newProber(t, 8192, "max_tokens must be between 1 and 8192", false)
		result := prober.probeMaxOutput()
		require.NotNil(t, result.Value)
		require.Equal(t, 8192, *result.Value)
		require.Equal(t, capabilitySourceErrorMessage, result.Source)
		// 1024 → 2048 → 4096 → 8192 接受，16384 被拒且报错含上限，不再二分
		require.Len(t, result.Trace, 5)
		require.Equal(t, "倍增 16384", result.Trace[4].Label)
		require.False(t, result.Trace[4].Accepted)
		require.Equal(t, 8192, result.Trace[4].ReportedLimit)
	})

	t.Run("binary search converges within one percent", func(t *testing.T) {
		prober := newProber(t, 5000, "max_tokens is too large for this model", false)
		result := prober.probeMaxOutput()
		require.NotNil(t, result.Value)
		require.Equal(t, capabilitySourceBinarySearch, result.Source)
		require.GreaterOrEqual(t, *result.Value, 4950)
		require.LessOrEqual(t, *result.Value, 5000)
		for _, trace := range result.Trace {
			if trace.Accepted {
				require.LessOrEqual(t, trace.Tokens, 5000, trace.Label)
			} else {
				require.Greater(t, trace.Tokens, 5000, trace.Label)
			}
		}
	})

	t.Run("upstream failure is inconclusive", func(t *testing.T) {
		prober := newProber(t, 0, "", true)
		result := prober.probeMaxOutput()
		require.Nil(t, result.Value)
		require.NotEmpty(t, result.Error)
	})

	t.Run("accepted up to the cap", func(t *testing.T) {
		prober := newProber(t, 0, "", false)
		result := prober.probeMaxOutput()
		require.Nil(t, result.Value)
		require.Empty(t, result.Error)
		require.Equal(t, capabilityMaxOutputProbeCap, result.LowerBound)
		require.Len(t, result.Trace, 11)
	})
}

func TestCapabilityProbeReasoningEvidencePolicy(t *testing.T) {
	withSelfUseModeEnabled(t)
	newProber := func(t *testing.T, chat func(body []byte, writer http.ResponseWriter)) (*capabilityProber, *capabilityFakeUpstream) {
		t.Helper()
		upstream := newCapabilityFakeUpstream(t, `{"object":"list","data":[]}`, chat)
		channel := setupCapabilityHandlerTest(t, 9304, 9404, constant.ChannelTypeOpenAI, "capability-probe-model", upstream.url)
		return &capabilityProber{ginContext: newCapabilityTestContext(9304), channel: channel, userID: 9304, model: "capability-probe-model", endpoint: "openai"}, upstream
	}

	t.Run("partial acceptance is verified", func(t *testing.T) {
		prober, upstream := newProber(t, func(body []byte, writer http.ResponseWriter) {
			level := gjson.GetBytes(body, "reasoning_effort").String()
			switch level {
			case "low", "medium", "high":
				writeCapabilityChatCompletion(writer, "391", 10, 5, 10)
			case "":
				writeCapabilityChatCompletion(writer, "391", 10, 5, 0)
			default:
				writeCapabilityOpenAIError(writer, http.StatusBadRequest, "unsupported value: '"+level+"'")
			}
		})
		result, err := prober.probeReasoning(nil)
		require.NoError(t, err)
		require.Equal(t, capabilityReasoningVerified, result.Confidence)
		require.Equal(t, []string{"low", "medium", "high"}, result.Options)
		require.Len(t, result.Levels, len(capabilityReasoningLevels))
		for _, level := range result.Levels {
			require.Equal(t, level.Level == "low" || level.Level == "medium" || level.Level == "high", level.Accepted, level.Level)
		}
		// 上游收到一次基线请求与每个等级各一次请求
		efforts := map[string]int{}
		for _, body := range upstream.chatBodies() {
			efforts[gjson.GetBytes(body, "reasoning_effort").String()]++
		}
		require.Len(t, efforts, len(capabilityReasoningLevels)+1)
		for _, level := range capabilityReasoningLevels {
			require.Equal(t, 1, efforts[level], level)
		}
	})

	t.Run("all accepted without evidence is uncertain", func(t *testing.T) {
		prober, _ := newProber(t, func(body []byte, writer http.ResponseWriter) {
			writeCapabilityChatCompletion(writer, "391", 10, 5, 0)
		})
		result, err := prober.probeReasoning(nil)
		require.NoError(t, err)
		require.Equal(t, capabilityReasoningUncertain, result.Confidence)
		require.Nil(t, result.Options)
	})

	t.Run("all rejected is none", func(t *testing.T) {
		prober, _ := newProber(t, func(body []byte, writer http.ResponseWriter) {
			if gjson.GetBytes(body, "reasoning_effort").String() == "" {
				writeCapabilityChatCompletion(writer, "391", 10, 5, 0)
				return
			}
			writeCapabilityOpenAIError(writer, http.StatusBadRequest, "Unrecognized request argument supplied: reasoning_effort")
		})
		result, err := prober.probeReasoning(nil)
		require.NoError(t, err)
		require.Equal(t, capabilityReasoningNone, result.Confidence)
		require.Equal(t, []string{}, result.Options)
	})

	t.Run("baseline failure reports the error", func(t *testing.T) {
		prober, _ := newProber(t, func(body []byte, writer http.ResponseWriter) {
			writeCapabilityOpenAIError(writer, http.StatusUnauthorized, "Incorrect API key provided")
		})
		result, err := prober.probeReasoning(nil)
		require.NoError(t, err)
		require.Equal(t, capabilityReasoningUncertain, result.Confidence)
		require.Empty(t, result.Levels)
		require.Contains(t, result.Error, "Incorrect API key")
	})

	t.Run("unknown level is rejected before any request", func(t *testing.T) {
		prober, _ := newProber(t, func(body []byte, writer http.ResponseWriter) {
			writeCapabilityChatCompletion(writer, "391", 10, 5, 0)
		})
		_, err := prober.probeReasoning([]string{"ultra"})
		require.Error(t, err)
	})
}

func TestApplyChannelCapabilityProbeCreatesUpdatesAndUnionsEndpoints(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupEndpointFilterTestDB(t)
	setupCapabilityHandlerTest(t, 9305, 9405, constant.ChannelTypeAnthropic, "existing-model,new-model", "http://127.0.0.1:1")
	require.NoError(t, db.Create(&model.Model{
		ModelName:    "existing-model",
		NameRule:     model.NameRuleExact,
		Status:       1,
		SyncOfficial: 1,
		Endpoints:    `{"openai":"/custom/chat"}`,
	}).Error)
	model.RefreshPricing()

	results, message, success := postApplyHandler(t, 9305, 9405, `{"models":[
		{"model_name":"existing-model","fields":{"context_length":200000,"support_image_input":true,"reasoning_options":["high","Low","low","bogus"],"endpoints":["openai-response"]}},
		{"model_name":"new-model","create_if_missing":true,"fields":{"max_output_tokens":8192,"support_video_input":false,"endpoints":["openai-response"]}},
		{"model_name":"missing-model","fields":{"context_length":1000}},
		{"model_name":"  ","fields":{}},
		{"model_name":"existing-model","fields":{"endpoints":["hologram"]}},
		{"model_name":"existing-model","fields":{"context_length":-1}}
	]}`)
	require.True(t, success, message)
	require.Len(t, results, 6)

	// 已存在：只更新传入的字段，端点与已有配置取并集（已有自定义配置不再并入原生端点）
	require.Equal(t, capabilityApplyUpdated, results[0].Action, results[0].Message)
	require.Equal(t, []any{"openai", "openai-response"}, results[0].Changes["endpoints"].To)
	require.Equal(t, []any{"openai"}, results[0].Changes["endpoints"].From)
	require.Equal(t, []any{"low", "high"}, results[0].Changes["reasoning_options"].To)
	require.NotContains(t, results[0].Changes, "max_output_tokens")
	existing, err := model.GetModelMetaByName("existing-model")
	require.NoError(t, err)
	require.NotNil(t, existing)
	require.Equal(t, results[0].ID, existing.Id)
	require.Equal(t, 200000, existing.ContextLength)
	require.True(t, existing.SupportImageInput)
	require.Zero(t, existing.MaxOutputTokens)
	require.False(t, existing.SupportVideoInput)
	require.Equal(t, `["low","high"]`, existing.ReasoningOptions)
	endpoints := map[string]json.RawMessage{}
	require.NoError(t, common.UnmarshalJsonStr(existing.Endpoints, &endpoints))
	require.Equal(t, []string{"openai", "openai-response"}, metadataEndpointKeys(existing.Endpoints))
	require.JSONEq(t, `"/custom/chat"`, string(endpoints["openai"]), "已有端点的自定义路径必须保留")
	require.Equal(t, "/v1/responses", gjson.GetBytes(endpoints["openai-response"], "path").String())

	// 新建：精确匹配、启用、同步官方，端点 = 探测结果 ∪ 渠道原生端点
	require.Equal(t, capabilityApplyCreated, results[1].Action, results[1].Message)
	created, err := model.GetModelMetaByName("new-model")
	require.NoError(t, err)
	require.NotNil(t, created)
	require.Equal(t, results[1].ID, created.Id)
	require.Equal(t, model.NameRuleExact, created.NameRule)
	require.Equal(t, 1, created.Status)
	require.Equal(t, 1, created.SyncOfficial)
	require.Equal(t, 8192, created.MaxOutputTokens)
	require.False(t, created.SupportVideoInput)
	require.Zero(t, created.ContextLength)
	require.Equal(t, "", created.ReasoningOptions)
	require.Equal(t, []string{"anthropic", "openai", "openai-response"}, metadataEndpointKeys(created.Endpoints))

	// 不存在且未允许新建：跳过；参数非法：报错且不影响其他模型
	require.Equal(t, capabilityApplySkipped, results[2].Action)
	missing, err := model.GetModelMetaByName("missing-model")
	require.NoError(t, err)
	require.Nil(t, missing)
	require.Equal(t, capabilityApplyError, results[3].Action)
	require.Equal(t, capabilityApplyError, results[4].Action)
	require.Contains(t, results[4].Message, "hologram")
	require.Equal(t, capabilityApplyError, results[5].Action)

	// 写入后定价缓存已刷新
	capabilities := model.GetModelCapabilities("existing-model")
	require.Equal(t, 200000, capabilities.ContextLength)
	require.True(t, capabilities.SupportImageInput)
	require.Equal(t, []string{"low", "high"}, capabilities.ReasoningOptions)
	require.ElementsMatch(t,
		[]constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse},
		model.GetModelSupportEndpointTypes("new-model"))

	// 相同内容再次写入：unchanged；同一批里第二条清空等级后为 updated
	results, message, success = postApplyHandler(t, 9305, 9405, `{"models":[
		{"model_name":"existing-model","fields":{"context_length":200000,"support_image_input":true,"reasoning_options":["high","low"],"endpoints":["openai-response"]}},
		{"model_name":"existing-model","fields":{"reasoning_options":[]}}
	]}`)
	require.True(t, success, message)
	require.Equal(t, capabilityApplyUnchanged, results[0].Action)
	require.Equal(t, capabilityApplyUpdated, results[1].Action)
	existing, err = model.GetModelMetaByName("existing-model")
	require.NoError(t, err)
	require.Equal(t, "", existing.ReasoningOptions)
	require.Equal(t, []string{"openai", "openai-response"}, metadataEndpointKeys(existing.Endpoints), "清空等级不应影响端点")

	// 空列表与非法请求体被拒绝
	_, message, success = postApplyHandler(t, 9305, 9405, `{"models":[]}`)
	require.False(t, success)
	_, message, success = postApplyHandler(t, 9305, 9405, `{"model":"existing-model"}`)
	require.False(t, success)
	_, message, success = postApplyHandler(t, 9305, 9405, `not json`)
	require.False(t, success)
}

func TestMergeEndpointConfig(t *testing.T) {
	// 已有配置为空：并入渠道原生端点
	merged, keys, err := mergeEndpointConfig("", []string{"openai-response"}, constant.ChannelTypeAnthropic, "claude")
	require.NoError(t, err)
	require.Equal(t, []string{"anthropic", "openai", "openai-response"}, keys)
	require.JSONEq(t, `{"anthropic":{"path":"/v1/messages","method":"POST"},"openai":{"path":"/v1/chat/completions","method":"POST"},"openai-response":{"path":"/v1/responses","method":"POST"}}`, merged)

	// 已有自定义配置：保留原值，不并入原生端点，新增端点取默认信息
	merged, keys, err = mergeEndpointConfig(`{"openai":"/custom/chat","realtime":{"path":"/ws","method":"GET"}}`, []string{"openai", "embeddings"}, constant.ChannelTypeAnthropic, "claude")
	require.NoError(t, err)
	require.Equal(t, []string{"embeddings", "openai", "realtime"}, keys)
	require.JSONEq(t, `{"embeddings":{"path":"/v1/embeddings","method":"POST"},"openai":"/custom/chat","realtime":{"path":"/ws","method":"GET"}}`, merged)

	// 数组形式的历史值：补成默认端点信息；没有默认信息的键丢弃
	merged, keys, err = mergeEndpointConfig(`["openai","openai-video"]`, nil, 0, "")
	require.NoError(t, err)
	require.Equal(t, []string{"openai"}, keys)
	require.JSONEq(t, `{"openai":{"path":"/v1/chat/completions","method":"POST"}}`, merged)

	// 无法解析的历史值报错
	_, _, err = mergeEndpointConfig(`"openai"`, nil, 0, "")
	require.Error(t, err)
}

// seedCapabilityAbilities 登记启用中的渠道模型，规则覆盖范围据此统计
func seedCapabilityAbilities(t *testing.T, channelID int, models ...string) {
	t.Helper()
	for _, name := range models {
		require.NoError(t, model.DB.Create(&model.Ability{
			Group: "default", Model: name, ChannelId: channelID, Enabled: true,
		}).Error)
	}
}

// capabilityContextLengthOf 读取指定元数据记录的上下文长度
func capabilityContextLengthOf(t *testing.T, name string) int {
	t.Helper()
	meta, err := model.GetModelMetaByName(name)
	require.NoError(t, err)
	require.NotNil(t, meta)
	return meta.ContextLength
}

func TestGetEffectiveModelRuleFollowsPricingPrecedence(t *testing.T) {
	db := setupEndpointFilterTestDB(t)
	for _, meta := range []model.Model{
		{ModelName: "gpt-", NameRule: model.NameRulePrefix},
		{ModelName: "mini", NameRule: model.NameRuleSuffix},
		{ModelName: "turbo", NameRule: model.NameRuleContains},
		{ModelName: "gpt-turbo", NameRule: model.NameRuleExact},
		{ModelName: "gpt-pro", NameRule: model.NameRuleExact},
		{ModelName: "gpt-mini-", NameRule: model.NameRulePrefix},
	} {
		copyOfMeta := meta
		require.NoError(t, db.Create(&copyOfMeta).Error)
	}
	seedCapabilityAbilities(t, 9501, "gpt-a", "gpt-mini", "gpt-turbo", "gpt-pro", "custom-mini", "turbo-x")

	rule, matched, err := model.GetEffectiveModelRule("gpt-a")
	require.NoError(t, err)
	require.NotNil(t, rule)
	require.Equal(t, "gpt-", rule.ModelName)
	require.Equal(t, model.NameRulePrefix, rule.NameRule)
	// gpt-mini 同样先命中更早的 gpt- 规则，所以算在它的覆盖范围里；gpt-turbo / gpt-pro 有精确记录，不计入
	require.Equal(t, []string{"gpt-a", "gpt-mini"}, matched)

	// 同类规则之间按 id 升序：先命中更早的 gpt-，而不是更晚的 gpt-mini-
	rule, matched, err = model.GetEffectiveModelRule("gpt-mini-1")
	require.NoError(t, err)
	require.NotNil(t, rule)
	require.Equal(t, "gpt-", rule.ModelName)
	require.Equal(t, []string{"gpt-a", "gpt-mini", "gpt-mini-1"}, matched)

	// 没有前缀规则命中时依次看后缀、包含
	rule, _, err = model.GetEffectiveModelRule("custom-mini")
	require.NoError(t, err)
	require.NotNil(t, rule)
	require.Equal(t, "mini", rule.ModelName)
	rule, matched, err = model.GetEffectiveModelRule("turbo-x")
	require.NoError(t, err)
	require.NotNil(t, rule)
	require.Equal(t, "turbo", rule.ModelName)
	require.Equal(t, []string{"turbo-x"}, matched)

	// 精确记录优先于任何规则；什么都没命中与空名都返回 nil
	rule, _, err = model.GetEffectiveModelRule("gpt-turbo")
	require.NoError(t, err)
	require.Nil(t, rule)
	rule, _, err = model.GetEffectiveModelRule("claude")
	require.NoError(t, err)
	require.Nil(t, rule)
	rule, _, err = model.GetEffectiveModelRule("")
	require.NoError(t, err)
	require.Nil(t, rule)
}

func TestApplyChannelCapabilityProbeRespectsRuleTargets(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupEndpointFilterTestDB(t)
	setupCapabilityHandlerTest(t, 9307, 9407, constant.ChannelTypeOpenAI, "solo-one,gpt-a", "http://127.0.0.1:1")
	for _, meta := range []model.Model{
		{ModelName: "solo-", NameRule: model.NameRulePrefix, Status: 1, SyncOfficial: 1},
		{ModelName: "gpt-", NameRule: model.NameRulePrefix, Status: 1, SyncOfficial: 1, ContextLength: 1000},
		{ModelName: "pinned", NameRule: model.NameRuleExact, Status: 1, SyncOfficial: 1},
	} {
		copyOfMeta := meta
		require.NoError(t, db.Create(&copyOfMeta).Error)
	}
	seedCapabilityAbilities(t, 9407, "solo-one", "gpt-a", "gpt-b", "gpt-c", "pinned")

	// metadata 步骤报告实际生效的规则：只覆盖本模型的规则标记 only_this
	data, message, success := postCapabilityHandler(t, 9307, 9407, `{"model":"solo-one","step":{"kind":"metadata"}}`)
	require.True(t, success, message)
	require.Nil(t, data.Metadata.Existing)
	require.NotNil(t, data.Metadata.Rule, data.Metadata.RuleError)
	require.Equal(t, "solo-", data.Metadata.Rule.ModelName)
	require.Equal(t, []string{"solo-one"}, data.Metadata.Rule.MatchedModels)
	require.True(t, data.Metadata.Rule.OnlyThis)

	data, message, success = postCapabilityHandler(t, 9307, 9407, `{"model":"gpt-a","step":{"kind":"metadata"}}`)
	require.True(t, success, message)
	require.NotNil(t, data.Metadata.Rule)
	require.Equal(t, "gpt-", data.Metadata.Rule.ModelName)
	require.Equal(t, []string{"gpt-a", "gpt-b", "gpt-c"}, data.Metadata.Rule.MatchedModels)
	require.False(t, data.Metadata.Rule.OnlyThis)

	// 有精确记录时不报告规则
	data, message, success = postCapabilityHandler(t, 9307, 9407, `{"model":"pinned","step":{"kind":"metadata"}}`)
	require.True(t, success, message)
	require.NotNil(t, data.Metadata.Existing)
	require.Nil(t, data.Metadata.Rule)

	results, message, success := postApplyHandler(t, 9307, 9407, `{"models":[
		{"model_name":"solo-one","create_if_missing":true,"fields":{"context_length":111111}},
		{"model_name":"gpt-a","create_if_missing":true,"fields":{"context_length":222222}}
	]}`)
	require.True(t, success, message)
	require.Len(t, results, 2)

	// 规则只覆盖本模型：auto 等同精确匹配，直接更新规则，不新建精确记录
	require.Equal(t, capabilityApplyUpdated, results[0].Action, results[0].Message)
	require.Equal(t, capabilityApplyTargetRule, results[0].Target)
	require.Equal(t, "solo-one", results[0].ModelName)
	require.Equal(t, 111111, capabilityContextLengthOf(t, "solo-"))
	soloExact, err := model.GetModelMetaByName("solo-one")
	require.NoError(t, err)
	require.Nil(t, soloExact)

	// 规则覆盖多个模型：auto 默认新建精确记录，规则不受影响
	require.Equal(t, capabilityApplyCreated, results[1].Action, results[1].Message)
	require.Equal(t, capabilityApplyTargetExact, results[1].Target)
	require.Equal(t, 222222, capabilityContextLengthOf(t, "gpt-a"))
	require.Equal(t, 1000, capabilityContextLengthOf(t, "gpt-"))

	results, message, success = postApplyHandler(t, 9307, 9407, `{"models":[
		{"model_name":"gpt-b","create_if_missing":true,"target":"rule","fields":{"context_length":333333}},
		{"model_name":"gpt-c","create_if_missing":true,"target":"exact","fields":{"context_length":444444}},
		{"model_name":"pinned","create_if_missing":true,"target":"rule","fields":{"context_length":555555}},
		{"model_name":"nomatch","create_if_missing":true,"target":"rule","fields":{"context_length":1}},
		{"model_name":"gpt-a","target":"hologram","fields":{}}
	]}`)
	require.True(t, success, message)
	require.Len(t, results, 5)

	// 明确指定更新规则：写入规则记录，结果仍以被探测的模型名回报
	require.Equal(t, capabilityApplyUpdated, results[0].Action, results[0].Message)
	require.Equal(t, capabilityApplyTargetRule, results[0].Target)
	require.Equal(t, "gpt-b", results[0].ModelName)
	require.Equal(t, 333333, capabilityContextLengthOf(t, "gpt-"))

	// 明确指定新建：即使规则已被更新过也新建精确记录
	require.Equal(t, capabilityApplyCreated, results[1].Action, results[1].Message)
	require.Equal(t, capabilityApplyTargetExact, results[1].Target)

	// 已有精确记录时 target=rule 仍然更新精确记录
	require.Equal(t, capabilityApplyUpdated, results[2].Action, results[2].Message)
	require.Equal(t, capabilityApplyTargetExact, results[2].Target)

	// 没有规则却要求更新规则 / 非法 target：报错
	require.Equal(t, capabilityApplyError, results[3].Action)
	require.Contains(t, results[3].Message, "no matching rule")
	require.Equal(t, capabilityApplyError, results[4].Action)
	require.Contains(t, results[4].Message, "target")
}

func TestApplyChannelCapabilityProbeRuleInfersEndpointsFromProbedModel(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupEndpointFilterTestDB(t)
	setupCapabilityHandlerTest(t, 9308, 9408, constant.ChannelTypeOpenAI, "o3-pro", "http://127.0.0.1:1")
	require.NoError(t, db.Create(&model.Model{
		ModelName: "o3-", NameRule: model.NameRulePrefix, Status: 1, SyncOfficial: 1,
	}).Error)
	seedCapabilityAbilities(t, 9408, "o3-pro")

	results, message, success := postApplyHandler(t, 9308, 9408, `{"models":[
		{"model_name":"o3-pro","create_if_missing":true,"target":"rule","fields":{"endpoints":["openai"]}}
	]}`)
	require.True(t, success, message)
	require.Len(t, results, 1)
	require.Equal(t, capabilityApplyUpdated, results[0].Action, results[0].Message)
	require.Equal(t, capabilityApplyTargetRule, results[0].Target)

	// 首次写入规则端点时按被探测的模型名推断原生端点：o3-pro 只支持 openai-response，
	// 规则文本 "o3-" 推断不出这一端点
	rule, err := model.GetModelMetaByName("o3-")
	require.NoError(t, err)
	require.NotNil(t, rule)
	require.Equal(t, []string{"openai", "openai-response"}, metadataEndpointKeys(rule.Endpoints))
}
