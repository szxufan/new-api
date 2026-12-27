package model

import (
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

const (
	NameRuleExact = iota
	NameRulePrefix
	NameRuleContains
	NameRuleSuffix
)

type BoundChannel struct {
	Name string `json:"name"`
	Type int    `json:"type"`
}

type Model struct {
	Id           int    `json:"id"`
	ModelName    string `json:"model_name" gorm:"size:128;not null;uniqueIndex:uk_model_name_delete_at,priority:1"`
	Description  string `json:"description,omitempty" gorm:"type:text"`
	Icon         string `json:"icon,omitempty" gorm:"type:varchar(128)"`
	Tags         string `json:"tags,omitempty" gorm:"type:varchar(255)"`
	VendorID     int    `json:"vendor_id,omitempty" gorm:"index"`
	Endpoints    string `json:"endpoints,omitempty" gorm:"type:text"`
	Status       int    `json:"status" gorm:"default:1"`
	SyncOfficial int    `json:"sync_official" gorm:"default:1"`
	// PromptOptimize 标记该模型可供「AI 优化提示词」功能作为优化模型使用（0/1，默认 0）
	PromptOptimize int            `json:"prompt_optimize" gorm:"default:0"`
	CreatedTime    int64          `json:"created_time" gorm:"bigint"`
	UpdatedTime    int64          `json:"updated_time" gorm:"bigint"`
	DeletedAt      gorm.DeletedAt `json:"-" gorm:"index;uniqueIndex:uk_model_name_delete_at,priority:2"`

	BoundChannels []BoundChannel `json:"bound_channels,omitempty" gorm:"-"`
	EnableGroups  []string       `json:"enable_groups,omitempty" gorm:"-"`
	QuotaTypes    []int          `json:"quota_types,omitempty" gorm:"-"`
	NameRule      int            `json:"name_rule" gorm:"default:0"`
	FallbackModel string         `json:"fallback_model,omitempty" gorm:"type:varchar(128)"`

	// 模型能力信息：0/false/空 表示未配置，通过 /v1/models 返回给客户端
	ContextLength     int    `json:"context_length,omitempty" gorm:"default:0"`
	MaxOutputTokens   int    `json:"max_output_tokens,omitempty" gorm:"default:0"`
	SupportImageInput bool   `json:"support_image_input,omitempty"`
	SupportVideoInput bool   `json:"support_video_input,omitempty"`
	ReasoningOptions  string `json:"reasoning_options,omitempty" gorm:"type:text"` // JSON 数组字符串，如 ["low","medium","high"]
	Purposes          string `json:"purposes,omitempty" gorm:"type:text"`          // JSON 数组字符串，如 ["chat","programming"]

	MatchedModels []string `json:"matched_models,omitempty" gorm:"-"`
	MatchedCount  int      `json:"matched_count,omitempty" gorm:"-"`
}

func (mi *Model) Insert() error {
	now := common.GetTimestamp()
	mi.CreatedTime = now
	mi.UpdatedTime = now

	// 保存原始值（因为 Create 后可能被 GORM 的 default 标签覆盖为 1）
	originalStatus := mi.Status
	originalSyncOfficial := mi.SyncOfficial

	// 先创建记录（GORM 会对零值字段应用默认值）
	if err := DB.Create(mi).Error; err != nil {
		return err
	}

	// 使用保存的原始值进行更新，确保零值能正确保存
	return DB.Model(&Model{}).Where("id = ?", mi.Id).Updates(map[string]interface{}{
		"status":        originalStatus,
		"sync_official": originalSyncOfficial,
	}).Error
}

func IsModelNameDuplicated(id int, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	var cnt int64
	err := DB.Model(&Model{}).Where("model_name = ? AND id <> ?", name, id).Count(&cnt).Error
	return cnt > 0, err
}

// GetModelMetaByName 按模型名精确查找元数据记录；不存在时返回 (nil, nil)
func GetModelMetaByName(modelName string) (*Model, error) {
	if modelName == "" {
		return nil, nil
	}
	var meta Model
	if err := DB.Where("model_name = ?", modelName).First(&meta).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &meta, nil
}

// GetEffectiveModelRule 返回 modelName 实际生效的非精确规则记录，以及同样生效到这条规则的全部启用模型名（含 modelName）。
// 优先级与定价匹配一致：精确记录优先，其次前缀、后缀、包含（同类按 id 升序）；
// 已被精确记录或更靠前规则占位的模型名不再归属后续规则。没有生效的非精确规则时返回 (nil, nil, nil)。
func GetEffectiveModelRule(modelName string) (*Model, []string, error) {
	if modelName == "" {
		return nil, nil, nil
	}
	var metas []Model
	if err := DB.Order("id").Find(&metas).Error; err != nil {
		return nil, nil, err
	}
	exact := make(map[string]bool)
	ruleLists := make([][]*Model, 3)
	for i := range metas {
		meta := &metas[i]
		switch meta.NameRule {
		case NameRulePrefix:
			ruleLists[0] = append(ruleLists[0], meta)
		case NameRuleSuffix:
			ruleLists[1] = append(ruleLists[1], meta)
		case NameRuleContains:
			ruleLists[2] = append(ruleLists[2], meta)
		case NameRuleExact:
			exact[meta.ModelName] = true
		}
	}
	matchRule := func(name string) *Model {
		for _, list := range ruleLists {
			for _, meta := range list {
				switch meta.NameRule {
				case NameRulePrefix:
					if strings.HasPrefix(name, meta.ModelName) {
						return meta
					}
				case NameRuleSuffix:
					if strings.HasSuffix(name, meta.ModelName) {
						return meta
					}
				case NameRuleContains:
					if strings.Contains(name, meta.ModelName) {
						return meta
					}
				}
			}
		}
		return nil
	}
	// 精确记录优先：模型名本身有精确记录时不归属任何规则
	if exact[modelName] {
		return nil, nil, nil
	}
	rule := matchRule(modelName)
	if rule == nil {
		return nil, nil, nil
	}

	var enabled []string
	if err := DB.Table("abilities").Where("enabled = ?", true).Distinct("model").Pluck("model", &enabled).Error; err != nil {
		return nil, nil, err
	}
	matched := make([]string, 0, len(enabled))
	for _, name := range enabled {
		if exact[name] {
			continue
		}
		if matchRule(name) == rule {
			matched = append(matched, name)
		}
	}
	if !slices.Contains(matched, modelName) {
		matched = append(matched, modelName)
	}
	sort.Strings(matched)
	return rule, matched, nil
}

func (mi *Model) Update() error {
	mi.UpdatedTime = common.GetTimestamp()
	// 使用 Select 强制更新所有字段，包括零值
	return DB.Model(&Model{}).Where("id = ?", mi.Id).
		Select("model_name", "description", "icon", "tags", "vendor_id", "endpoints", "status", "sync_official", "prompt_optimize", "name_rule", "fallback_model", "context_length", "max_output_tokens", "support_image_input", "support_video_input", "reasoning_options", "purposes", "updated_time").
		Updates(mi).Error
}

func (mi *Model) Delete() error {
	return DB.Delete(mi).Error
}

func GetVendorModelCounts() (map[int64]int64, error) {
	var stats []struct {
		VendorID int64
		Count    int64
	}
	if err := DB.Model(&Model{}).
		Select("vendor_id as vendor_id, count(*) as count").
		Group("vendor_id").
		Scan(&stats).Error; err != nil {
		return nil, err
	}
	m := make(map[int64]int64, len(stats))
	for _, s := range stats {
		m[s.VendorID] = s.Count
	}
	return m, nil
}

// GetPromptOptimizeModels 返回被标记为可供「AI 优化提示词」使用的模型元数据记录（软删除自动排除）。
// 调用方需按 NameRule（精确/前缀/后缀/包含）将记录匹配到实际模型名。
func GetPromptOptimizeModels() ([]*Model, error) {
	var models []*Model
	err := DB.Where("prompt_optimize = ?", 1).Find(&models).Error
	return models, err
}

func GetAllModels(offset int, limit int) ([]*Model, error) {
	var models []*Model
	err := DB.Order("id DESC").Offset(offset).Limit(limit).Find(&models).Error
	return models, err
}

func GetBoundChannelsByModelsMap(modelNames []string) (map[string][]BoundChannel, error) {
	result := make(map[string][]BoundChannel)
	if len(modelNames) == 0 {
		return result, nil
	}
	type row struct {
		Model string
		Name  string
		Type  int
	}
	var rows []row
	err := DB.Table("channels").
		Select("abilities.model as model, channels.name as name, channels.type as type").
		Joins("JOIN abilities ON abilities.channel_id = channels.id").
		Where("abilities.model IN ? AND abilities.enabled = ?", modelNames, true).
		Distinct().
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		result[r.Model] = append(result[r.Model], BoundChannel{Name: r.Name, Type: r.Type})
	}
	return result, nil
}

func normalizeLookupValues(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

func GetPreferredModelOwnerChannelTypes(modelNames []string, groups []string) (map[string]int, error) {
	result := make(map[string]int)
	modelNames = normalizeLookupValues(modelNames)
	if len(modelNames) == 0 {
		return result, nil
	}

	type row struct {
		Model       string
		ChannelType int
	}
	var rows []row

	query := DB.Table("abilities").
		Select("abilities.model as model, channels.type as channel_type").
		Joins("JOIN channels ON abilities.channel_id = channels.id").
		Where("abilities.model IN ? AND abilities.enabled = ? AND channels.status = ?", modelNames, true, common.ChannelStatusEnabled).
		Order("COALESCE(abilities.priority, 0) DESC").
		Order("abilities.weight DESC").
		Order("abilities.channel_id ASC")

	groups = normalizeLookupValues(groups)
	if len(groups) > 0 {
		query = query.Where("abilities."+commonGroupCol+" IN ?", groups)
	}

	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}

	for _, r := range rows {
		if _, ok := result[r.Model]; ok {
			continue
		}
		result[r.Model] = r.ChannelType
	}
	return result, nil
}

func SearchModels(keyword string, vendor string, offset int, limit int) ([]*Model, int64, error) {
	var models []*Model
	db := DB.Model(&Model{})
	if keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("LOWER(model_name) LIKE LOWER(?) OR LOWER(description) LIKE LOWER(?) OR LOWER(tags) LIKE LOWER(?)", like, like, like)
	}
	if vendor != "" {
		if vid, err := strconv.Atoi(vendor); err == nil {
			db = db.Where("models.vendor_id = ?", vid)
		} else {
			db = db.Joins("JOIN vendors ON vendors.id = models.vendor_id").Where("LOWER(vendors.name) LIKE LOWER(?)", "%"+vendor+"%")
		}
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := db.Order("models.id DESC").Offset(offset).Limit(limit).Find(&models).Error; err != nil {
		return nil, 0, err
	}
	return models, total, nil
}
