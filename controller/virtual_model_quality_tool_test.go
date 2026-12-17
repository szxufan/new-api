package controller

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 质量模式虚拟模型的工具调用端到端测试：
// 子模型返回工具调用 → 以"未执行的提案"进入聚合提示词 → 由聚合模型发起真正的工具调用返回客户端。

const (
	vmQualityToolUserID   = 9301
	vmQualityVirtualModel = "vm-quality-tools"
	vmQualitySubA         = "sub-a"
	vmQualitySubB         = "sub-b"
	vmQualityAgg          = "agg"
	vmQualityParser       = "parser-model"
	vmQualityToolName     = "get_weather"
	vmQualityToolArgs     = `{"location":"Beijing"}`
	vmQualityProposalNote = "proposed the following tool call(s) (not executed)"
)

type vmQualityUpstreamRequest struct {
	Model      string
	Stream     bool
	ToolChoice any
	ToolNames  []string
	Messages   []map[string]any
}

func (r vmQualityUpstreamRequest) lastMessageText() string {
	if len(r.Messages) == 0 {
		return ""
	}
	content, _ := r.Messages[len(r.Messages)-1]["content"].(string)
	return content
}

func (r vmQualityUpstreamRequest) allMessageText() string {
	parts := make([]string, 0, len(r.Messages))
	for _, msg := range r.Messages {
		if content, ok := msg["content"].(string); ok {
			parts = append(parts, content)
		}
	}
	return strings.Join(parts, "\n")
}

// newVmQualityUpstream 启动假上游：记录每个请求的关键字段，响应内容交给 respond
func newVmQualityUpstream(t *testing.T, respond func(w http.ResponseWriter, body map[string]any)) (*httptest.Server, func() []vmQualityUpstreamRequest) {
	t.Helper()
	var mutex sync.Mutex
	var requests []vmQualityUpstreamRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := common.DecodeJson(r.Body, &body); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		req := vmQualityUpstreamRequest{ToolChoice: body["tool_choice"]}
		req.Model, _ = body["model"].(string)
		req.Stream, _ = body["stream"].(bool)
		if tools, ok := body["tools"].([]any); ok {
			for _, tool := range tools {
				fn, _ := tool.(map[string]any)["function"].(map[string]any)
				if name, ok := fn["name"].(string); ok {
					req.ToolNames = append(req.ToolNames, name)
				}
			}
		}
		if messages, ok := body["messages"].([]any); ok {
			for _, message := range messages {
				if msg, ok := message.(map[string]any); ok {
					req.Messages = append(req.Messages, msg)
				}
			}
		}
		mutex.Lock()
		requests = append(requests, req)
		mutex.Unlock()
		respond(w, body)
	}))
	t.Cleanup(server.Close)
	return server, func() []vmQualityUpstreamRequest {
		mutex.Lock()
		defer mutex.Unlock()
		return append([]vmQualityUpstreamRequest(nil), requests...)
	}
}

func vmQualityRespondJSON(w http.ResponseWriter, payload string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(payload))
}

// vmQualityToolCallJSON 构造带原生 tool_calls 的非流式响应；content 为 nil 时表示仅工具调用
func vmQualityToolCallJSON(t *testing.T, content any, name, args string) string {
	t.Helper()
	choice := dto.OpenAITextResponseChoice{Index: 0, FinishReason: "tool_calls"}
	choice.Role = "assistant"
	choice.Content = content
	choice.SetToolCalls([]dto.ToolCallResponse{{
		ID:       "call_up_1",
		Type:     "function",
		Function: dto.FunctionResponse{Name: name, Arguments: args},
	}})
	return vmQualityChatCompletionJSON(t, choice)
}

func vmQualityTextJSON(t *testing.T, content string) string {
	t.Helper()
	choice := dto.OpenAITextResponseChoice{Index: 0, FinishReason: "stop"}
	choice.Role = "assistant"
	choice.Content = content
	return vmQualityChatCompletionJSON(t, choice)
}

// vmQualityParserJSON 构造解析模型被强制调用的元函数结果（extract_tool_calls）
func vmQualityParserJSON(t *testing.T) string {
	t.Helper()
	choice := dto.OpenAITextResponseChoice{Index: 0, FinishReason: "tool_calls"}
	choice.Role = "assistant"
	choice.SetToolCalls([]dto.ToolCallResponse{{
		ID:   "call_parser_1",
		Type: "function",
		Function: dto.FunctionResponse{
			Name:      "extract_tool_calls",
			Arguments: fmt.Sprintf(`{"calls":[{"name":%q,"arguments":%s}]}`, vmQualityToolName, vmQualityToolArgs),
		},
	}})
	return vmQualityChatCompletionJSON(t, choice)
}

func vmQualityChatCompletionJSON(t *testing.T, choice dto.OpenAITextResponseChoice) string {
	t.Helper()
	resp := dto.OpenAITextResponse{
		Id:      "chatcmpl-upstream",
		Model:   "upstream",
		Object:  "chat.completion",
		Created: 1,
		Usage:   dto.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		Choices: []dto.OpenAITextResponseChoice{choice},
	}
	data, err := common.Marshal(resp)
	require.NoError(t, err)
	return string(data)
}

// vmQualityRespondToolCallStream 以 SSE 返回工具调用增量（名称与参数分两个 chunk）
func vmQualityRespondToolCallStream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	chunks := []string{
		`{"id":"chatcmpl-agg","object":"chat.completion.chunk","created":1,"model":"agg","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_agg_1","type":"function","function":{"name":"get_weather","arguments":""}}]},"finish_reason":null}]}`,
		`{"id":"chatcmpl-agg","object":"chat.completion.chunk","created":1,"model":"agg","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"location\":\"Beijing\"}"}}]},"finish_reason":null}]}`,
		`{"id":"chatcmpl-agg","object":"chat.completion.chunk","created":1,"model":"agg","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`,
	}
	for _, chunk := range chunks {
		_, _ = w.Write([]byte("data: " + chunk + "\n\n"))
	}
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
}

// newVmQualityContext 构造主请求上下文（参照渠道测试的最小上下文），
// 主上下文带虚拟分支标记：统一结算时只记录 usage，不执行真实扣费
func newVmQualityContext(t *testing.T, testReq *dto.GeneralOpenAIRequest) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	body, err := common.Marshal(testReq)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")

	cache, err := model.GetUserCache(vmQualityToolUserID)
	require.NoError(t, err)
	cache.WriteContext(c)
	c.Set("id", vmQualityToolUserID)
	group, err := model.GetUserGroup(vmQualityToolUserID, false)
	require.NoError(t, err)
	c.Set("group", group)
	common.SetContextKey(c, constant.ContextKeyVirtualBranch, true)
	return c, recorder
}

func vmQualityCreateChannel(t *testing.T, db *gorm.DB, id int, name, modelName, baseURL, parserMapping string) {
	t.Helper()
	channel := &model.Channel{
		Id:      id,
		Name:    name,
		Type:    constant.ChannelTypeOpenAI,
		Key:     "sk-test",
		Status:  common.ChannelStatusEnabled,
		BaseURL: lo.ToPtr(baseURL),
		Models:  modelName,
		Group:   "default",
	}
	if parserMapping != "" {
		channel.ModelParserMapping = lo.ToPtr(parserMapping)
	}
	require.NoError(t, db.Create(channel).Error)
}

type vmQualityScenario struct {
	stream          bool                        // 客户端流式请求：聚合分支以 SSE 返回工具调用增量
	parserMapping   string                      // 聚合渠道 model_parser_mapping，空 = 不启用工具调用降级 shim
	withParserModel bool                        // 注册 parser-model（shim 需要解析模型裁决时使用）
	aggRespond      func(w http.ResponseWriter) // 聚合上游响应
}

// vmQualityToolEnv 场景就绪后的环境：假上游请求记录、主请求与虚拟模型配置
type vmQualityToolEnv struct {
	getRequests func() []vmQualityUpstreamRequest
	testReq     *dto.GeneralOpenAIRequest
	vm          *model.VirtualModel
}

// setupVmQualityToolScenario 准备数据库、假上游、渠道与虚拟模型配置（不发起请求）
func setupVmQualityToolScenario(t *testing.T, sc vmQualityScenario) *vmQualityToolEnv {
	t.Helper()
	db := setupEndpointFilterTestDB(t)
	// 未开内存缓存时 CacheGetChannel 直接查库，分支按固定 ChannelId 即可选中渠道
	origMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = origMemoryCacheEnabled })
	origStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() { constant.StreamingTimeout = origStreamingTimeout })
	service.InitHttpClient()

	require.NoError(t, db.Create(&model.User{
		Id:       vmQualityToolUserID,
		Username: "vm-quality-test-admin",
		Role:     common.RoleRootUser,
		Group:    "default",
		Status:   common.UserStatusEnabled,
		Quota:    1000000,
	}).Error)

	respond := func(w http.ResponseWriter, body map[string]any) {
		switch body["model"] {
		case vmQualitySubA:
			// 仅工具调用（content 为 null）：历史实现会把它当作空答案丢弃
			vmQualityRespondJSON(w, vmQualityToolCallJSON(t, nil, vmQualityToolName, vmQualityToolArgs))
		case vmQualitySubB:
			// 文本 + 工具调用
			vmQualityRespondJSON(w, vmQualityToolCallJSON(t, "Let me check the weather.", vmQualityToolName, vmQualityToolArgs))
		case vmQualityAgg:
			sc.aggRespond(w)
		case vmQualityParser:
			// 解析模型只有拿到原生 tools 才能调用元函数；tools 被 shim 剥离时只能回复纯文本，
			// 以此检验解析器自身不叠加 shim 的递归守卫
			if _, ok := body["tools"]; ok {
				vmQualityRespondJSON(w, vmQualityParserJSON(t))
			} else {
				vmQualityRespondJSON(w, vmQualityTextJSON(t, "no tools available"))
			}
		default:
			http.Error(w, fmt.Sprintf("unexpected model: %v", body["model"]), http.StatusBadRequest)
		}
	}
	server, getRequests := newVmQualityUpstream(t, respond)

	vmQualityCreateChannel(t, db, 1, "vm-quality-sub-a", vmQualitySubA, server.URL, "")
	vmQualityCreateChannel(t, db, 2, "vm-quality-sub-b", vmQualitySubB, server.URL, "")
	aggModels := vmQualityAgg
	if sc.withParserModel {
		aggModels += "," + vmQualityParser
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     vmQualityParser,
			ChannelId: 3,
			Enabled:   true,
		}).Error)
	}
	vmQualityCreateChannel(t, db, 3, "vm-quality-agg", aggModels, server.URL, sc.parserMapping)

	testReq := &dto.GeneralOpenAIRequest{
		Model: vmQualityVirtualModel,
		Messages: []dto.Message{
			{Role: "user", Content: "What is the weather in Beijing?"},
		},
		Tools: []dto.ToolCallRequest{{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:        vmQualityToolName,
				Description: "Get current weather for a city",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"location": map[string]any{"type": "string"}},
				},
			},
		}},
		ToolChoice: "required",
	}
	if sc.stream {
		testReq.Stream = lo.ToPtr(true)
	}
	vm := &model.VirtualModel{
		Name:   vmQualityVirtualModel,
		Mode:   model.VirtualModelModeQuality,
		Status: common.ChannelStatusEnabled,
	}
	require.NoError(t, vm.SetTargets([]model.VirtualModelTarget{
		{Model: vmQualitySubA, ChannelId: 1},
		{Model: vmQualitySubB, ChannelId: 2},
	}))
	require.NoError(t, vm.SetAggregator(&model.VirtualModelAggregator{Model: vmQualityAgg, ChannelId: 3}))

	return &vmQualityToolEnv{getRequests: getRequests, testReq: testReq, vm: vm}
}

// runVmQualityToolScenario 完整执行一次质量模式请求并返回假上游收到的请求与客户端响应体
func runVmQualityToolScenario(t *testing.T, sc vmQualityScenario) ([]vmQualityUpstreamRequest, string) {
	t.Helper()
	env := setupVmQualityToolScenario(t, sc)
	c, recorder := newVmQualityContext(t, env.testReq)

	info := relaycommon.GenRelayInfoOpenAI(c, env.testReq)
	if apiErr := relay.VirtualModelHandler(c, info, env.vm); apiErr != nil {
		t.Fatalf("VirtualModelHandler failed: %s", apiErr.Error())
	}
	return env.getRequests(), recorder.Body.String()
}

func vmQualityFindRequest(t *testing.T, requests []vmQualityUpstreamRequest, modelName string) vmQualityUpstreamRequest {
	t.Helper()
	for _, req := range requests {
		if req.Model == modelName {
			return req
		}
	}
	t.Fatalf("upstream never received a request for model %q", modelName)
	return vmQualityUpstreamRequest{}
}

func vmQualityFindRequests(requests []vmQualityUpstreamRequest, modelName string) []vmQualityUpstreamRequest {
	matched := make([]vmQualityUpstreamRequest, 0, 1)
	for _, req := range requests {
		if req.Model == modelName {
			matched = append(matched, req)
		}
	}
	return matched
}

// requireVmQualitySubModelRequests 子模型分支：强制非流式，tools 与 tool_choice 原样透传
func requireVmQualitySubModelRequests(t *testing.T, requests []vmQualityUpstreamRequest) {
	t.Helper()
	for _, modelName := range []string{vmQualitySubA, vmQualitySubB} {
		req := vmQualityFindRequest(t, requests, modelName)
		require.False(t, req.Stream, "%s should be forced non-stream", modelName)
		require.Equal(t, "required", req.ToolChoice, "%s should keep the client tool_choice", modelName)
		require.Equal(t, []string{vmQualityToolName}, req.ToolNames, "%s should keep the client tools", modelName)
	}
}

// requireVmQualityClientToolCall 客户端拿到聚合模型发起的工具调用
func requireVmQualityClientToolCall(t *testing.T, body string) {
	t.Helper()
	var resp dto.OpenAITextResponse
	require.NoError(t, common.Unmarshal([]byte(body), &resp))
	require.Len(t, resp.Choices, 1, body)
	calls := resp.Choices[0].Message.ParseToolCalls()
	require.Len(t, calls, 1, body)
	require.Equal(t, vmQualityToolName, calls[0].Function.Name, body)
	require.Contains(t, calls[0].Function.Arguments, "Beijing", body)
	require.Equal(t, "tool_calls", resp.Choices[0].FinishReason, body)
}

func TestVirtualModelQualityToolCalls(t *testing.T) {
	t.Run("native function calling", func(t *testing.T) {
		requests, body := runVmQualityToolScenario(t, vmQualityScenario{
			aggRespond: func(w http.ResponseWriter) {
				vmQualityRespondJSON(w, vmQualityToolCallJSON(t, nil, vmQualityToolName, vmQualityToolArgs))
			},
		})

		requireVmQualitySubModelRequests(t, requests)
		agg := vmQualityFindRequest(t, requests, vmQualityAgg)
		// 聚合模型拿到客户端原始 tools / tool_choice，并看到两个子模型的工具调用提案
		require.Equal(t, "required", agg.ToolChoice)
		require.Equal(t, []string{vmQualityToolName}, agg.ToolNames)
		require.False(t, agg.Stream)
		instruction := agg.lastMessageText()
		require.Contains(t, instruction, "[Model sub-a]:\nThis model gave no text answer. It proposed the following tool call(s) (not executed):\n1. Tool: get_weather\n   Arguments: {\"location\":\"Beijing\"}")
		require.Contains(t, instruction, "[Model sub-b]:\nLet me check the weather.\n\nThis model also proposed the following tool call(s) (not executed):\n1. Tool: get_weather")
		requireVmQualityClientToolCall(t, body)
	})

	t.Run("streaming aggregator", func(t *testing.T) {
		requests, body := runVmQualityToolScenario(t, vmQualityScenario{
			stream: true,
			aggRespond: func(w http.ResponseWriter) {
				vmQualityRespondToolCallStream(w)
			},
		})

		// 子模型仍强制非流式；聚合分支沿用客户端流式设置，工具调用增量原样下发
		requireVmQualitySubModelRequests(t, requests)
		agg := vmQualityFindRequest(t, requests, vmQualityAgg)
		require.True(t, agg.Stream)
		require.Equal(t, "required", agg.ToolChoice)
		require.Contains(t, agg.lastMessageText(), vmQualityProposalNote)
		require.Contains(t, body, "data: ")
		require.Contains(t, body, `"tool_calls"`)
		require.Contains(t, body, vmQualityToolName)
		require.Contains(t, body, "data: [DONE]")
	})

	t.Run("shim fast path", func(t *testing.T) {
		// 聚合渠道配置了 model_parser_mapping：shim 在虚拟模型分支内启用，
		// 上游用 <tool_call> 文本表达的工具调用被改写为标准 tool_calls
		requests, body := runVmQualityToolScenario(t, vmQualityScenario{
			parserMapping: fmt.Sprintf(`{%q:%q}`, vmQualityAgg, vmQualityParser),
			aggRespond: func(w http.ResponseWriter) {
				vmQualityRespondJSON(w, vmQualityTextJSON(t, "<tool_call>\n{\"name\": \"get_weather\", \"arguments\": {\"location\": \"Beijing\"}}\n</tool_call>"))
			},
		})

		agg := vmQualityFindRequest(t, requests, vmQualityAgg)
		require.Empty(t, agg.ToolNames, "shim should strip native tools from the aggregator request")
		require.Nil(t, agg.ToolChoice)
		require.NotEmpty(t, agg.Messages)
		role, _ := agg.Messages[0]["role"].(string)
		require.Equal(t, "system", role)
		require.Contains(t, agg.allMessageText(), "You can call tools.")
		require.Contains(t, agg.allMessageText(), vmQualityProposalNote)
		requireVmQualityClientToolCall(t, body)
	})

	t.Run("shim parser decision", func(t *testing.T) {
		// 上游标签格式漂移 → 快速路径无法判定 → 调用解析模型裁决。
		// 映射里 parser-model 也指向自身：若解析器分支未被打上标记，其 tools 会被 shim 剥离，
		// 假上游即不会返回元函数调用，最终客户端拿不到 tool_calls
		requests, body := runVmQualityToolScenario(t, vmQualityScenario{
			parserMapping:   fmt.Sprintf(`{%q:%q,%q:%q}`, vmQualityAgg, vmQualityParser, vmQualityParser, vmQualityParser),
			withParserModel: true,
			aggRespond: func(w http.ResponseWriter) {
				vmQualityRespondJSON(w, vmQualityTextJSON(t, "<toolcall>\n{\"name\": \"get_weather\", \"arguments\": {\"location\": \"Beijing\"}}\n</toolcall>"))
			},
		})

		parserRequests := vmQualityFindRequests(requests, vmQualityParser)
		require.Len(t, parserRequests, 1, "parser model should be invoked exactly once")
		require.Equal(t, []string{"extract_tool_calls"}, parserRequests[0].ToolNames, "parser request must keep its native tools")
		requireVmQualityClientToolCall(t, body)
	})
}

// 测试弹窗路径（RunVirtualModelTest）与生产路径保持一致：仅工具调用的子模型分支参与聚合
func TestVirtualModelQualityToolCallsTestPath(t *testing.T) {
	env := setupVmQualityToolScenario(t, vmQualityScenario{
		aggRespond: func(w http.ResponseWriter) {
			vmQualityRespondJSON(w, vmQualityToolCallJSON(t, nil, vmQualityToolName, vmQualityToolArgs))
		},
	})
	c, _ := newVmQualityContext(t, env.testReq)

	result := relay.RunVirtualModelTest(c, env.vm, env.testReq)

	requireVmQualitySubModelRequests(t, env.getRequests())
	require.Equal(t, model.VirtualModelModeQuality, result.Mode)
	require.Len(t, result.Targets, 2)
	// 仅工具调用的分支：不再报"空回答"，成功并参与聚合，Answer 展示提案
	require.True(t, result.Targets[0].Success, result.Targets[0].Error)
	require.Empty(t, result.Targets[0].Error)
	require.Equal(t, 1, result.Targets[0].ChannelId)
	require.Equal(t, `get_weather({"location":"Beijing"})`, result.Targets[0].Answer)
	// 文本 + 工具调用的分支：成功，且提案附在文字后面一并展示
	require.True(t, result.Targets[1].Success, result.Targets[1].Error)
	require.Equal(t, 2, result.Targets[1].ChannelId)
	require.Equal(t, "Let me check the weather.\n\nget_weather({\"location\":\"Beijing\"})", result.Targets[1].Answer)
	// 聚合分支强制非流式，且看到两个子模型的提案
	require.NotNil(t, result.Aggregator)
	require.True(t, result.Aggregator.Success, result.Aggregator.Error)
	require.Equal(t, 3, result.Aggregator.ChannelId)
	// 聚合模型只返回工具调用时，测试结果同样展示提案而不是空白
	require.Equal(t, `get_weather({"location":"Beijing"})`, result.Aggregator.Answer)
	agg := vmQualityFindRequest(t, env.getRequests(), vmQualityAgg)
	require.False(t, agg.Stream, "test path should force the aggregator branch non-stream")
	require.Contains(t, agg.lastMessageText(), "[Model sub-a]:\nThis model gave no text answer. It proposed the following tool call(s) (not executed):\n1. Tool: get_weather")
	require.Contains(t, agg.lastMessageText(), "[Model sub-b]:\nLet me check the weather.\n\nThis model also proposed the following tool call(s) (not executed):\n1. Tool: get_weather")
}

// 速度模式测试路径：分支回答同样展示工具调用提案
func TestVirtualModelSpeedToolCallsTestPath(t *testing.T) {
	env := setupVmQualityToolScenario(t, vmQualityScenario{
		aggRespond: func(w http.ResponseWriter) {
			t.Errorf("speed mode test should not call the aggregator")
			http.Error(w, "unexpected aggregator call", http.StatusBadRequest)
		},
	})
	speedVM := &model.VirtualModel{
		Name:   vmQualityVirtualModel,
		Mode:   model.VirtualModelModeSpeed,
		Status: common.ChannelStatusEnabled,
	}
	require.NoError(t, speedVM.SetTargets([]model.VirtualModelTarget{
		{Model: vmQualitySubA, ChannelId: 1},
		{Model: vmQualitySubB, ChannelId: 2},
	}))
	c, _ := newVmQualityContext(t, env.testReq)

	result := relay.RunVirtualModelTest(c, speedVM, env.testReq)

	require.Equal(t, model.VirtualModelModeSpeed, result.Mode)
	require.Nil(t, result.Aggregator)
	require.Len(t, result.Targets, 2)
	require.True(t, result.Targets[0].Success, result.Targets[0].Error)
	require.Equal(t, `get_weather({"location":"Beijing"})`, result.Targets[0].Answer)
	require.True(t, result.Targets[1].Success, result.Targets[1].Error)
	require.Equal(t, "Let me check the weather.\n\nget_weather({\"location\":\"Beijing\"})", result.Targets[1].Answer)
}
