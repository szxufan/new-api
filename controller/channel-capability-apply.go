package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// 一键写入的结果
const (
	capabilityApplyCreated   = "created"
	capabilityApplyUpdated   = "updated"
	capabilityApplyUnchanged = "unchanged"
	capabilityApplySkipped   = "skipped"
	capabilityApplyError     = "error"
)

// capabilityApplyMaxModels 单次最多写入的模型数
const capabilityApplyMaxModels = 200

// channelCapabilityApplyField 需要写入的能力字段；nil 表示不改动该字段
type channelCapabilityApplyField struct {
	ContextLength     *int  `json:"context_length"`
	MaxOutputTokens   *int  `json:"max_output_tokens"`
	SupportImageInput *bool `json:"support_image_input"`
	SupportVideoInput *bool `json:"support_video_input"`
	// 空数组表示清空（探测结论为「模型拒绝 reasoning_effort」）
	ReasoningOptions *[]string `json:"reasoning_options"`
	// 与已有端点取并集，不会移除
	Endpoints *[]string `json:"endpoints"`
}

type channelCapabilityApplyModel struct {
	ModelName       string `json:"model_name"`
	CreateIfMissing bool   `json:"create_if_missing"`
	// 写入目标：auto（默认）= 精确记录 > 只覆盖本模型的规则 > 新建精确记录；
	// rule = 更新实际生效的规则（没有则报错）；exact = 只写精确记录（没有则按 create_if_missing 新建）
	Target string                      `json:"target,omitempty"`
	Fields channelCapabilityApplyField `json:"fields"`
}

// 写入目标
const (
	capabilityApplyTargetAuto  = "auto"
	capabilityApplyTargetRule  = "rule"
	capabilityApplyTargetExact = "exact"
)

type channelCapabilityApplyRequest struct {
	Models []channelCapabilityApplyModel `json:"models"`
}

type capabilityFieldChange struct {
	From any `json:"from"`
	To   any `json:"to"`
}

type channelCapabilityApplyResult struct {
	ModelName string `json:"model_name"`
	Action    string `json:"action"`
	ID        int    `json:"id,omitempty"`
	// 实际写入的是精确记录还是规则记录
	Target  string                           `json:"target,omitempty"`
	Message string                           `json:"message,omitempty"`
	Changes map[string]capabilityFieldChange `json:"changes,omitempty"`
}

// ApplyChannelCapabilityProbe 把探测结果写入模型元数据：已存在的记录只更新传入的字段，
// 不存在的记录按需新建，或按 target 更新实际生效的非精确规则。
func ApplyChannelCapabilityProbe(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var request channelCapabilityApplyRequest
	if err = common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiError(c, err)
		return
	}
	if len(request.Models) == 0 || len(request.Models) > capabilityApplyMaxModels {
		common.ApiErrorMsg(c, fmt.Sprintf("models must contain 1 to %d items", capabilityApplyMaxModels))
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

	results := make([]channelCapabilityApplyResult, 0, len(request.Models))
	changed := false
	for _, item := range request.Models {
		result := applyCapabilityFields(channel, item)
		if result.Action == capabilityApplyCreated || result.Action == capabilityApplyUpdated {
			changed = true
		}
		results = append(results, result)
	}
	// 能力信息经由定价缓存对外提供，写入后刷新
	if changed {
		model.RefreshPricing()
	}
	common.ApiSuccess(c, gin.H{"results": results})
}

func applyCapabilityFields(channel *model.Channel, item channelCapabilityApplyModel) channelCapabilityApplyResult {
	name := strings.TrimSpace(item.ModelName)
	if name == "" {
		return channelCapabilityApplyResult{Action: capabilityApplyError, Message: "model_name is required"}
	}
	if err := validateCapabilityApplyFields(item.Fields); err != nil {
		return channelCapabilityApplyResult{ModelName: name, Action: capabilityApplyError, Message: err.Error()}
	}

	target := strings.TrimSpace(item.Target)
	if target == "" {
		target = capabilityApplyTargetAuto
	}
	if !slices.Contains([]string{capabilityApplyTargetAuto, capabilityApplyTargetRule, capabilityApplyTargetExact}, target) {
		return channelCapabilityApplyResult{ModelName: name, Action: capabilityApplyError, Message: "target must be auto, rule or exact"}
	}

	existing, err := model.GetModelMetaByName(name)
	if err != nil {
		return channelCapabilityApplyResult{ModelName: name, Action: capabilityApplyError, Message: err.Error()}
	}
	if existing != nil {
		return updateCapabilityFields(channel, existing, item.Fields, capabilityApplyTargetExact, name)
	}
	if target == capabilityApplyTargetExact {
		return createOrSkipCapabilityMeta(channel, item, name)
	}
	// 没有精确记录：规则只覆盖本模型时等同于精确匹配，直接更新规则；覆盖多个模型时只有明确指定 rule 才更新
	rule, matched, err := model.GetEffectiveModelRule(name)
	if err != nil {
		return channelCapabilityApplyResult{ModelName: name, Action: capabilityApplyError, Message: err.Error()}
	}
	if rule != nil && (target == capabilityApplyTargetRule || len(matched) <= 1) {
		return updateCapabilityFields(channel, rule, item.Fields, capabilityApplyTargetRule, name)
	}
	if target == capabilityApplyTargetRule {
		return channelCapabilityApplyResult{ModelName: name, Action: capabilityApplyError, Message: "no matching rule"}
	}
	return createOrSkipCapabilityMeta(channel, item, name)
}

func createOrSkipCapabilityMeta(channel *model.Channel, item channelCapabilityApplyModel, name string) channelCapabilityApplyResult {
	if !item.CreateIfMissing {
		return channelCapabilityApplyResult{ModelName: name, Action: capabilityApplySkipped, Message: "model metadata does not exist"}
	}
	return createCapabilityMeta(channel, name, item.Fields)
}

func validateCapabilityApplyFields(fields channelCapabilityApplyField) error {
	if fields.ContextLength != nil && *fields.ContextLength < 0 {
		return fmt.Errorf("context_length must be >= 0")
	}
	if fields.MaxOutputTokens != nil && *fields.MaxOutputTokens < 0 {
		return fmt.Errorf("max_output_tokens must be >= 0")
	}
	if fields.Endpoints != nil {
		for _, endpointType := range *fields.Endpoints {
			if !slices.Contains(capabilityProbeEndpointTypes, strings.TrimSpace(endpointType)) {
				return fmt.Errorf("unknown endpoint type %q", endpointType)
			}
		}
	}
	return nil
}

// updateCapabilityFields 只写入传入的字段；全部与现值相同时返回 unchanged。
// resultName 是结果里回报的模型名：更新规则记录时仍用被探测的模型名，前端才能对应到表格行
func updateCapabilityFields(channel *model.Channel, existing *model.Model, fields channelCapabilityApplyField, target, resultName string) channelCapabilityApplyResult {
	failure := func(message string) channelCapabilityApplyResult {
		return channelCapabilityApplyResult{ModelName: resultName, Target: target, Action: capabilityApplyError, Message: message}
	}
	updates := map[string]any{}
	changes := map[string]capabilityFieldChange{}
	// column 为数据库列，value 为写入值；from / to 仅用于展示
	record := func(column string, value any, from, to any) {
		updates[column] = value
		changes[column] = capabilityFieldChange{From: from, To: to}
	}
	if fields.ContextLength != nil && *fields.ContextLength != existing.ContextLength {
		record("context_length", *fields.ContextLength, existing.ContextLength, *fields.ContextLength)
	}
	if fields.MaxOutputTokens != nil && *fields.MaxOutputTokens != existing.MaxOutputTokens {
		record("max_output_tokens", *fields.MaxOutputTokens, existing.MaxOutputTokens, *fields.MaxOutputTokens)
	}
	if fields.SupportImageInput != nil && *fields.SupportImageInput != existing.SupportImageInput {
		record("support_image_input", *fields.SupportImageInput, existing.SupportImageInput, *fields.SupportImageInput)
	}
	if fields.SupportVideoInput != nil && *fields.SupportVideoInput != existing.SupportVideoInput {
		record("support_video_input", *fields.SupportVideoInput, existing.SupportVideoInput, *fields.SupportVideoInput)
	}
	if fields.ReasoningOptions != nil {
		current := parseReasoningOptions(existing.ReasoningOptions)
		next := normalizeReasoningOptions(*fields.ReasoningOptions)
		if !slices.Equal(current, next) {
			record("reasoning_options", formatReasoningOptions(next), current, next)
		}
	}
	if fields.Endpoints != nil {
		// 更新规则记录时也按被探测的模型名推断原生端点，规则文本（如 "gpt-"）不代表具体模型类型
		merged, keys, err := mergeEndpointConfig(existing.Endpoints, *fields.Endpoints, channel.Type, resultName)
		if err != nil {
			return failure(err.Error())
		}
		if !slices.Equal(metadataEndpointKeys(existing.Endpoints), keys) {
			record("endpoints", merged, metadataEndpointKeys(existing.Endpoints), keys)
		}
	}
	if len(updates) == 0 {
		return channelCapabilityApplyResult{ModelName: resultName, Target: target, Action: capabilityApplyUnchanged, ID: existing.Id}
	}
	updates["updated_time"] = common.GetTimestamp()
	if err := model.DB.Model(&model.Model{}).Where("id = ?", existing.Id).Updates(updates).Error; err != nil {
		return failure(err.Error())
	}
	return channelCapabilityApplyResult{ModelName: resultName, Target: target, Action: capabilityApplyUpdated, ID: existing.Id, Changes: changes}
}

// createCapabilityMeta 新建精确匹配的元数据记录，只填入探测得到的字段
func createCapabilityMeta(channel *model.Channel, name string, fields channelCapabilityApplyField) channelCapabilityApplyResult {
	failure := func(message string) channelCapabilityApplyResult {
		return channelCapabilityApplyResult{ModelName: name, Action: capabilityApplyError, Message: message}
	}
	duplicated, err := model.IsModelNameDuplicated(0, name)
	if err != nil {
		return failure(err.Error())
	}
	if duplicated {
		return failure("model name already exists")
	}
	meta := &model.Model{
		ModelName:    name,
		NameRule:     model.NameRuleExact,
		Status:       1,
		SyncOfficial: 1,
	}
	changes := map[string]capabilityFieldChange{}
	setInt := func(column string, target *int, value int) {
		*target = value
		changes[column] = capabilityFieldChange{From: 0, To: value}
	}
	if fields.ContextLength != nil {
		setInt("context_length", &meta.ContextLength, *fields.ContextLength)
	}
	if fields.MaxOutputTokens != nil {
		setInt("max_output_tokens", &meta.MaxOutputTokens, *fields.MaxOutputTokens)
	}
	if fields.SupportImageInput != nil {
		meta.SupportImageInput = *fields.SupportImageInput
		changes["support_image_input"] = capabilityFieldChange{From: false, To: meta.SupportImageInput}
	}
	if fields.SupportVideoInput != nil {
		meta.SupportVideoInput = *fields.SupportVideoInput
		changes["support_video_input"] = capabilityFieldChange{From: false, To: meta.SupportVideoInput}
	}
	if fields.ReasoningOptions != nil {
		levels := normalizeReasoningOptions(*fields.ReasoningOptions)
		meta.ReasoningOptions = formatReasoningOptions(levels)
		changes["reasoning_options"] = capabilityFieldChange{From: []string{}, To: levels}
	}
	if fields.Endpoints != nil {
		merged, keys, err := mergeEndpointConfig("", *fields.Endpoints, channel.Type, name)
		if err != nil {
			return failure(err.Error())
		}
		meta.Endpoints = merged
		changes["endpoints"] = capabilityFieldChange{From: []string{}, To: keys}
	}
	if err := meta.Insert(); err != nil {
		return failure(err.Error())
	}
	return channelCapabilityApplyResult{ModelName: name, Target: capabilityApplyTargetExact, Action: capabilityApplyCreated, ID: meta.Id, Changes: changes}
}

// parseReasoningOptions 解析元数据里存储的推理等级列表（非法或为空时返回空列表）
func parseReasoningOptions(raw string) []string {
	options := []string{}
	if strings.TrimSpace(raw) == "" {
		return options
	}
	_ = common.UnmarshalJsonStr(strings.TrimSpace(raw), &options)
	return normalizeReasoningOptions(options)
}

// normalizeReasoningOptions 只保留已知的推理等级，小写、去重并按强度排序
func normalizeReasoningOptions(levels []string) []string {
	seen := make(map[string]struct{}, len(levels))
	for _, level := range levels {
		level = strings.ToLower(strings.TrimSpace(level))
		if level != "" && slices.Contains(capabilityReasoningLevels, level) {
			seen[level] = struct{}{}
		}
	}
	ordered := make([]string, 0, len(seen))
	for _, level := range capabilityReasoningLevels {
		if _, ok := seen[level]; ok {
			ordered = append(ordered, level)
		}
	}
	return ordered
}

// formatReasoningOptions 空列表存为空串（表示未配置）
func formatReasoningOptions(levels []string) string {
	if len(levels) == 0 {
		return ""
	}
	data, err := common.Marshal(levels)
	if err != nil {
		return ""
	}
	return string(data)
}

// mergeEndpointConfig 合并端点配置：已有对象 ∪ 新增端点，并按需并入渠道原生端点。
// 已有键保留原值；新键取默认端点信息；没有默认信息的键不添加。
// 元数据的 endpoints 一旦非空就会整体替换原生端点推断，所以首次写入（已有配置为空）时
// 必须并入原生端点，避免探测未通过的端点被静默移除；已有自定义配置时尊重管理员的取舍。
// 返回序列化后的 JSON 对象字符串（键有序）与排序后的键列表。
func mergeEndpointConfig(existing string, additions []string, channelType int, modelName string) (string, []string, error) {
	merged := map[string]json.RawMessage{}
	trimmed := strings.TrimSpace(existing)
	if trimmed != "" {
		if err := common.UnmarshalJsonStr(trimmed, &merged); err != nil {
			// 历史数据可能是数组形式：只保留键，值取默认
			var legacy []string
			merged = map[string]json.RawMessage{}
			if err := common.UnmarshalJsonStr(trimmed, &legacy); err != nil {
				return "", nil, fmt.Errorf("existing endpoints is not a JSON object: %w", err)
			}
			for _, key := range legacy {
				merged[key] = nil
			}
		}
	}
	// 数组形式的值无法表达路径，统一补成默认端点信息
	for key, value := range merged {
		if value == nil {
			if info, ok := common.GetDefaultEndpointInfo(constant.EndpointType(key)); ok {
				merged[key] = marshalEndpointValue(info)
			} else {
				delete(merged, key)
			}
		}
	}
	add := func(key string) {
		key = strings.TrimSpace(key)
		if key == "" {
			return
		}
		if _, ok := merged[key]; ok {
			return
		}
		info, ok := common.GetDefaultEndpointInfo(constant.EndpointType(key))
		if !ok {
			return
		}
		merged[key] = marshalEndpointValue(info)
	}
	for _, key := range additions {
		add(key)
	}
	if trimmed == "" && channelType != 0 {
		for _, key := range common.GetEndpointTypesByChannelType(channelType, modelName) {
			add(string(key))
		}
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(merged) == 0 {
		return "", keys, nil
	}
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	for index, key := range keys {
		if index > 0 {
			buffer.WriteByte(',')
		}
		keyJSON, err := common.Marshal(key)
		if err != nil {
			return "", nil, err
		}
		buffer.Write(keyJSON)
		buffer.WriteByte(':')
		buffer.Write(merged[key])
	}
	buffer.WriteByte('}')
	return buffer.String(), keys, nil
}

// marshalEndpointValue 序列化默认端点信息
func marshalEndpointValue(info common.EndpointInfo) json.RawMessage {
	data, err := common.Marshal(info)
	if err != nil {
		return nil
	}
	return data
}
