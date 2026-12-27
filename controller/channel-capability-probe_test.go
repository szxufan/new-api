package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/require"
)

func TestCapabilityParseContextLimit(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    int
	}{
		{"openai", "This model's maximum context length is 128000 tokens. However, your messages resulted in 250000 tokens. Please reduce the length of the messages.", 128000},
		{"anthropic", "prompt is too long: 300000 tokens > 200000 maximum", 200000},
		{"gemini", "The input token count (1100000) exceeds the maximum number of tokens allowed (1048576).", 1048576},
		{"dashscope chinese", "请求的 token 数超过模型上限 129024，请减少输入长度", 129024},
		{"dashscope parenthesized", "Range of input length should be [1, 31744]. Request exceeds the maximum context length of this model (31744).", 31744},
		{"dashscope range", "Range of input length should be [1, 31744]", 31744},
		{"mistral", "The maximum context length for this model is 131072 tokens. However, you requested 140000 tokens.", 131072},
		{"vllm", "This model's maximum context length is 32768 tokens. However, you requested 40000 tokens (40000 in the messages, 0 in the completion).", 32768},
		{"azure content filter policy", "The prompt (100000 tokens) exceeds the maximum context length (128000)", 128000},
		{"max output only", "max_tokens is too large: 500000. This model supports at most 16384 completion tokens", 0},
		{"max tokens range only", "max_tokens must be between 1 and 8192", 0},
		{"status code noise", "Error code: 400 - {'error': {'message': 'Invalid request', 'type': 'invalid_request_error'}}", 0},
		{"too small number", "maximum context length is 900 tokens", 0},
		{"quota error", "You exceeded your current quota, please check your plan and billing details.", 0},
		{"empty", "", 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.want, parseContextLimit(testCase.message))
		})
	}
}

func TestCapabilityParseMaxOutputLimit(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    int
	}{
		{"openai", "max_tokens is too large: 500000. This model supports at most 16384 completion tokens, whereas you provided 500000.", 16384},
		{"anthropic", "max_tokens: 500000 > 64000, which is the maximum allowed number of output tokens for claude-3-5-sonnet-20241022.", 64000},
		{"gemini between", "max_tokens must be between 1 and 8192", 8192},
		{"gemini at most", "The input token count (100) and requested output token count (200000) exceed the model limit. Use a smaller value. Use at most 65536 output tokens", 65536},
		{"less than or equal", "max_output_tokens must be less than or equal to 65536", 65536},
		{"openai o-series", "Invalid 'max_output_tokens': integer below minimum value. Expected a value >= 16", 0},
		{"openai unsupported param", "Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead.", 0},
		{"chinese range", "max_tokens 取值范围为 [1, 8192]", 8192},
		{"chinese maximum output", "该模型最大输出 token 数为 4096，请调整", 4096},
		{"context message is not output limit", "This model's maximum context length is 128000 tokens. However, your messages resulted in 250000 tokens.", 0},
		{"rate limit", "Rate limit reached for gpt-4o in organization org-xxx on requests per min (RPM)", 0},
		{"empty", "", 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.want, parseMaxOutputLimit(testCase.message))
		})
	}
}

func TestCapabilityParseReportedTokenCount(t *testing.T) {
	require.Equal(t, 250000, parseReportedTokenCount("This model's maximum context length is 128000 tokens. However, your messages resulted in 250000 tokens."))
	require.Equal(t, 300000, parseReportedTokenCount("prompt is too long: 300000 tokens > 200000 maximum"))
	require.Equal(t, 1100000, parseReportedTokenCount("The input token count (1100000) exceeds the maximum number of tokens allowed (1048576)."))
	require.Equal(t, 0, parseReportedTokenCount("Something went wrong"))
}

func TestCapabilitySnapNice(t *testing.T) {
	cases := []struct {
		value int
		want  int
	}{
		{131072, 131072},
		// 真实上限 131072，二分落点略低：2 的幂次 × 1024 优先于 1000 的整数倍
		{131000, 131072},
		// 真实上限 200000：二分落点略低 / 略高时都按 1000 的整数倍对齐（195 × 1024 不是常见形态）
		{199700, 200000},
		{200150, 200000},
		// 落点高于真实上限时由调用方的确认请求回退到已验证值
		{200600, 201000},
		// 距离相同取较小值（更保守）
		{199500, 199000},
		// 真实上限 128000：125 × 1024 不是 2 的幂次，按 1000 的整数倍对齐
		{128500, 128000},
		{127900, 128000},
		{1048576, 1048576},
		{1048500, 1048576},
		{1000400, 1000000},
		{32768, 32768},
		{16384, 16384},
		{8192, 8192},
		{4096, 4096},
		{150000, 150000},
		{12345, 12288},
		{999, 999},
		{100, 100},
	}
	for _, testCase := range cases {
		require.Equal(t, testCase.want, snapNice(testCase.value), "value %d", testCase.value)
	}
}

func TestCapabilityExtractUpstreamModelHints(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		want  upstreamModelHints
	}{
		{"openrouter", `{"id":"anthropic/claude-3.5-sonnet","context_length":200000,"top_provider":{"max_completion_tokens":8192}}`, upstreamModelHints{ContextLength: 200000, MaxOutputTokens: 8192}},
		{"vllm", `{"id":"qwen","max_model_len":32768,"permission":[...]}`, upstreamModelHints{ContextLength: 32768}},
		{"gemini", `{"name":"models/gemini","inputTokenLimit":1048576,"outputTokenLimit":8192}`, upstreamModelHints{ContextLength: 1048576, MaxOutputTokens: 8192}},
		{"litellm", `{"model_name":"gpt-4o","model_info":{"max_input_tokens":128000,"max_tokens":16384}}`, upstreamModelHints{ContextLength: 128000, MaxOutputTokens: 16384}},
		{"ambiguous max_tokens without context", `{"id":"m","max_tokens":4096}`, upstreamModelHints{}},
		{"ambiguous max_tokens with context", `{"id":"m","context_length":32768,"max_tokens":4096}`, upstreamModelHints{ContextLength: 32768, MaxOutputTokens: 4096}},
		{"max_tokens above context is ignored", `{"id":"m","context_length":8192,"max_tokens":32000}`, upstreamModelHints{ContextLength: 8192}},
		{"string numbers are ignored", `{"id":"m","context_length":"128000"}`, upstreamModelHints{}},
		{"empty", `{}`, upstreamModelHints{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.want, extractUpstreamModelHints([]byte(testCase.entry)))
		})
	}
}

func TestCapabilityProbeMessagesArePrefixPreserving(t *testing.T) {
	text := capabilityProbeText(capabilityContextMessageChars*2 + 12345)
	require.Len(t, text, capabilityContextMessageChars*2+12345)
	// 任意长度互为前缀
	for _, chars := range []int{1, 100, 4096, capabilityContextMessageChars, capabilityContextMessageChars + 1, 2 * capabilityContextMessageChars} {
		require.Equal(t, text[:chars], capabilityProbeText(chars), "chars %d", chars)
	}
	messages := capabilityProbeMessages(capabilityContextMessageChars*2 + 12345)
	require.Len(t, messages, 3)
	total := 0
	for _, message := range messages {
		require.Equal(t, "user", message.Role)
		content, ok := message.Content.(string)
		require.True(t, ok)
		require.LessOrEqual(t, len(content), capabilityContextMessageChars)
		total += len(content)
	}
	require.Equal(t, capabilityContextMessageChars*2+12345, total)

	input := capabilityProbeResponsesInput(capabilityContextMessageChars + 10)
	require.Equal(t, "[", string(input[:1]))
	require.Equal(t, 2, len(capabilityProbeMessages(capabilityContextMessageChars+10)))
}

func TestCapabilityMetadataEndpointKeysNeverNil(t *testing.T) {
	require.Equal(t, []string{"anthropic", "openai"}, metadataEndpointKeys(`{"openai":"/v1/chat","anthropic":"/v1/messages"}`))
	require.Equal(t, []string{"openai"}, metadataEndpointKeys(`["openai"]`))
	// 空值 / 历史 null / 非法 JSON 统一返回空数组，避免接口序列化成 null
	for _, raw := range []string{"", "null", "not json"} {
		keys := metadataEndpointKeys(raw)
		require.NotNil(t, keys, raw)
		require.Empty(t, keys, raw)
	}
}

func TestCapabilityExistingMetaReasoningOptionsNeverNil(t *testing.T) {
	meta := newCapabilityExistingMeta(&model.Model{ModelName: "m", ReasoningOptions: "null"})
	require.NotNil(t, meta.ReasoningOptions)
	require.Empty(t, meta.ReasoningOptions)
	require.NotNil(t, meta.Endpoints)
}

func TestCapabilityNormalizeReasoningOptions(t *testing.T) {
	require.Equal(t, []string{"low", "medium", "high"}, normalizeReasoningOptions([]string{"High", "low", "medium", "low"}))
	require.Equal(t, []string{"none"}, normalizeReasoningOptions([]string{"NONE"}))
	require.Equal(t, []string{}, normalizeReasoningOptions([]string{"ultra", "", "thinking"}))
	require.Equal(t, []string{}, normalizeReasoningOptions(nil))
	require.Equal(t, "", formatReasoningOptions([]string{}))
	require.Equal(t, `["low","high"]`, formatReasoningOptions([]string{"low", "high"}))
}
