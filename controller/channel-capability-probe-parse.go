package controller

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

// 能力探测的搜索参数：倍增到上限为止，二分收敛到 1% 精度后对齐到「好看的」整数
const (
	// 上下文探测：起始 16K token，倍增到 1M（1024 × 1024）为止
	capabilityContextProbeStart = 16384
	capabilityContextProbeCap   = 1048576
	// 最大输出探测：起始 1K token，同样倍增到 1M 为止（每步请求极小，成本可忽略）
	capabilityMaxOutputProbeStart = 1024
	capabilityMaxOutputProbeCap   = 1048576
	// 二分收敛的相对精度
	capabilityProbePrecision = 0.01

	// 报错里出现的数字至少要达到这些量级，才认为是上限而不是状态码、参数位置之类的杂讯
	capabilityMinContextLimit = 1000
	capabilityMinOutputLimit  = 128
)

// limitPattern 是预先编译好的报错解析模式（首个捕获组为数值）
type limitPattern struct {
	re *regexp.Regexp
}

func compileLimitPatterns(patterns ...string) []limitPattern {
	compiled := make([]limitPattern, 0, len(patterns))
	for _, pattern := range patterns {
		compiled = append(compiled, limitPattern{re: regexp.MustCompile(pattern)})
	}
	return compiled
}

// parseLimitNumber 解析报错中的数字（去掉千分位逗号）；非数字返回 0
func parseLimitNumber(text string) int {
	value, err := strconv.Atoi(strings.ReplaceAll(text, ",", ""))
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

// firstLimit 依次尝试各模式，返回第一个达到最小量级的数值（取模式的最后一个捕获组）；没有则返回 0
func firstLimit(message string, patterns []limitPattern, minimum int) int {
	message = strings.TrimSpace(message)
	if message == "" {
		return 0
	}
	for _, pattern := range patterns {
		match := pattern.re.FindStringSubmatch(message)
		if len(match) < 2 {
			continue
		}
		if value := parseLimitNumber(match[len(match)-1]); value >= minimum {
			return value
		}
	}
	return 0
}

// 各上游在拒绝超限请求时的报错样例（按顺序匹配，命中即止）：
//
//	OpenAI / Azure / DeepSeek / vLLM / SiliconFlow:
//	  "This model's maximum context length is 128000 tokens. However, your messages resulted in 250000 tokens."
//	Anthropic: "prompt is too long: 300000 tokens > 200000 maximum"
//	Gemini: "The input token count (1100000) exceeds the maximum number of tokens allowed (1048576)."
//	Qwen / DashScope: "请求的 token 数超过模型上限 129024" / "...最大输入长度为 30720 tokens"
var capabilityContextLimitPatterns = compileLimitPatterns(
	`(?i)maximum context length is\s*([\d,]{4,})`,
	`(?i)context length (?:for (?:this|the) model )?is\s*([\d,]{4,})`,
	`(?i)context(?:_length| window| size)?[^\d\w]{1,20}([\d,]{4,})`,
	`(?i)>\s*([\d,]{4,})\s*(?:tokens\s*)?maximum`,
	`(?i)maximum number of tokens allowed\s*\(([\d,]{4,})\)`,
	`(?i)(?:model|input|prompt)[^\d]{0,30}maximum[^\d]{0,20}([\d,]{4,})`,
	`(?:上限|最大输入|最大长度|最大上下文)[^\d]{0,16}([\d,]{4,})`,
	`(?i)max(?:imum)?[\s_]*(?:input|prompt|context)[\s_]*(?:tokens?|length|size)[^\d]{0,16}([\d,]{4,})`,
	// Qwen / DashScope: "Range of input length should be [1, 31744]"
	`(?i)range of (?:input|context) length[^\d]{0,24}\[\s*[\d,]+\s*,\s*([\d,]{4,})\s*\]`,
)

// capabilityContextLimitFallbackPatterns 兜底模式较为宽泛，只在报错明显不是在说输出上限时使用：
// DashScope "…exceeds the maximum context length of this model (31744)"、Mistral "…131072 tokens"
var capabilityContextLimitFallbackPatterns = compileLimitPatterns(
	`(?i)maximum[^\d]{0,40}?\(([\d,]{4,})\)`,
	`(?i)max[^\d]{0,60}([\d,]{4,})`,
)

// capabilityMaxOutputMention 识别「输出上限」类报错，避免把 max_tokens 的数值误当成上下文上限
var capabilityMaxOutputMention = regexp.MustCompile(`(?i)max(?:imum)?[\s_]*(?:completion[\s_]*|output[\s_]*)?tokens?`)

var capabilityContextMention = regexp.MustCompile(`(?i)context|prompt|input[\s_]*token`)

// 最大输出上限的报错样例：
//
//	OpenAI: "max_tokens is too large: 500000. This model supports at most 16384 completion tokens, whereas you provided 500000."
//	Anthropic: "max_tokens: 500000 > 64000, which is the maximum allowed number of output tokens for claude-..."
//	Gemini / 其他: "max_tokens must be between 1 and 8192" / "max_output_tokens must be less than or equal to 65536"
//	中文上游: "max_tokens 取值范围为 [1, 8192]" / "最大输出 token 数为 4096"
var capabilityMaxOutputLimitPatterns = compileLimitPatterns(
	`(?i)at most\s*([\d,]{3,})\s*completion tokens`,
	`(?i)>\s*([\d,]{3,})\s*,?\s*which is the maximum`,
	`(?i)maximum allowed[^.\d]{0,40}([\d,]{3,})`,
	`(?i)between\s*[\d,]+\s*(?:and|to|~|-|–)\s*([\d,]{3,})`,
	`(?i)(?:less than or equal to|at most|must not exceed|cannot exceed|up to)\s*([\d,]{3,})`,
	// 调用方会要求解析值小于请求值，避免把请求的 max_tokens 误当成上限
	`(?i)max(?:imum)?[\s_]*(?:output|completion)?[\s_]*tokens?[^\d\w]{0,4}(?:is|must be|should be|cannot|can't|exceeds|<=|≤)[^\d]{0,24}([\d,]{3,})`,
	`(?i)max_completion_tokens[^\d]{1,24}([\d,]{3,})`,
	`(?i)range[^\d]{0,30}\[\s*[\d,]+\s*,\s*([\d,]{3,})\s*\]`,
	`(?:取值范围|范围)[^\d]{0,8}\[\s*[\d,]+\s*,\s*([\d,]{3,})\s*\]`,
	`(?:最大输出|输出上限|输出[^\d]{0,6}最多)[^\d]{0,12}([\d,]{3,})`,
)

// 上游有时会在报错里说明本次请求的 token 数，可用于校准「字符 → token」比例
var capabilityReportedTokensPatterns = compileLimitPatterns(
	`(?i)resulted in\s*([\d,]{3,})\s*tokens`,
	`(?i)prompt is too long:\s*([\d,]{3,})\s*tokens`,
	`(?i)input token count\s*\(([\d,]{3,})\)`,
	`(?i)(?:you\s+)?requested\s*([\d,]{3,})\s*tokens`,
	`(?i)got\s*([\d,]{3,})\s*tokens`,
)

// parseContextLimit 从上游拒绝超限请求的报错中提取上下文上限
func parseContextLimit(message string) int {
	if value := firstLimit(message, capabilityContextLimitPatterns, capabilityMinContextLimit); value > 0 {
		return value
	}
	// 报错明显在说输出上限（且没有提到上下文 / 输入）时，兜底模式抓到的数字不是上下文上限
	trimmed := strings.TrimSpace(message)
	if capabilityMaxOutputMention.MatchString(trimmed) && !capabilityContextMention.MatchString(trimmed) {
		return 0
	}
	return firstLimit(trimmed, capabilityContextLimitFallbackPatterns, capabilityMinContextLimit)
}

// parseMaxOutputLimit 从拒绝超大 max_tokens 的报错中提取最大输出上限
func parseMaxOutputLimit(message string) int {
	return firstLimit(message, capabilityMaxOutputLimitPatterns, capabilityMinOutputLimit)
}

// parseReportedTokenCount 提取报错中声明的本次请求 token 数
func parseReportedTokenCount(message string) int {
	return firstLimit(message, capabilityReportedTokensPatterns, 1)
}

// snapNice 在 1% 精度内把数值对齐到最接近的 1024 或 1000 的整数倍。
// 多数模型的上限是这类整数（128000、131072、200000、1048576 …），二分只能逼近，对齐可以还原真实上限。
// 两种整数倍都在 1% 以内时优先取更常见的形态：2 的幂次 × 1024（131072、32768），其次 1000 的整数倍
// （128000、200000），最后才取距离最近者；距离相同取较小值（更保守）；没有任何候选在 1% 以内时保留原值。
func snapNice(value int) int {
	if value < 1000 {
		return value
	}
	type candidate struct {
		value    int
		distance int
		rank     int
	}
	tolerance := int(math.Ceil(float64(value) * capabilityProbePrecision))
	candidates := make([]candidate, 0, 6)
	consider := func(aligned int, rank int) {
		if aligned <= 0 {
			return
		}
		distance := aligned - value
		if distance < 0 {
			distance = -distance
		}
		if distance > tolerance {
			return
		}
		for index := range candidates {
			if candidates[index].value == aligned {
				// 同一个值可能同时是两种整数倍，保留更好的形态
				candidates[index].rank = min(candidates[index].rank, rank)
				return
			}
		}
		candidates = append(candidates, candidate{value: aligned, distance: distance, rank: rank})
	}
	for _, base := range []int{1024, 1000} {
		quotient := value / base
		for _, factor := range []int{quotient - 1, quotient, quotient + 1} {
			if factor <= 0 {
				continue
			}
			aligned := factor * base
			rank := 2
			if base == 1000 {
				rank = 1
			} else if isPowerOfTwo(factor) {
				rank = 0
			}
			consider(aligned, rank)
		}
	}
	if len(candidates) == 0 {
		return value
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank < candidates[j].rank
		}
		if candidates[i].distance != candidates[j].distance {
			return candidates[i].distance < candidates[j].distance
		}
		return candidates[i].value < candidates[j].value
	})
	return candidates[0].value
}

func isPowerOfTwo(value int) bool {
	return value > 0 && value&(value-1) == 0
}

// upstreamModelHints 是上游 /models 接口里单个模型的能力提示（0 表示未给出）
type upstreamModelHints struct {
	ContextLength   int `json:"context_length"`
	MaxOutputTokens int `json:"max_output_tokens"`
}

var (
	// 上游 /models 响应里各家的上下文上限字段名
	capabilityContextHintKeys = []string{
		"context_length", "max_context_length", "context_window", "max_model_len",
		"max_input_tokens", "input_token_limit", "inputTokenLimit", "max_length",
		"model_info.max_input_tokens", "limits.context", "limits.input",
	}
	// 各家的最大输出字段名
	capabilityOutputHintKeys = []string{
		"max_output_tokens", "max_completion_tokens", "output_token_limit", "outputTokenLimit",
		"top_provider.max_completion_tokens", "model_info.max_tokens", "model_info.max_output_tokens", "limits.output",
	}
	// max_tokens 单独出现时有歧义（有的厂商指输入），只有同时给出了上下文、且数值不超过上下文时才采信
	capabilityAmbiguousOutputHintKeys = []string{"max_tokens"}
)

// extractUpstreamModelHints 从 /models 的单个条目中读取上下文 / 最大输出提示
func extractUpstreamModelHints(entry []byte) upstreamModelHints {
	hints := upstreamModelHints{}
	for _, key := range capabilityContextHintKeys {
		value := gjson.GetBytes(entry, key)
		if value.Type == gjson.Number && value.Int() >= capabilityMinContextLimit {
			hints.ContextLength = int(value.Int())
			break
		}
	}
	for _, key := range capabilityOutputHintKeys {
		value := gjson.GetBytes(entry, key)
		if value.Type == gjson.Number && value.Int() >= capabilityMinOutputLimit {
			hints.MaxOutputTokens = int(value.Int())
			break
		}
	}
	if hints.MaxOutputTokens == 0 && hints.ContextLength > 0 {
		for _, key := range capabilityAmbiguousOutputHintKeys {
			value := gjson.GetBytes(entry, key)
			if value.Type == gjson.Number && value.Int() >= capabilityMinOutputLimit && int(value.Int()) <= hints.ContextLength {
				hints.MaxOutputTokens = int(value.Int())
				break
			}
		}
	}
	if hints.ContextLength > 0 && hints.MaxOutputTokens > hints.ContextLength {
		hints.MaxOutputTokens = 0
	}
	return hints
}
