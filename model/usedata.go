package model

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// QuotaData 柱状图数据
// ChannelId 为后加的渠道维度：历史存量行 channel_id=0（无渠道），
// 渠道调用分析看板按 channel_id + created_at 聚合；其余看板的 GROUP BY 不变，
// 多渠道行在模型/用户维度被 SUM 合并，统计口径不受影响。
// CacheTokens/CacheCreationTokens/PromptTokens 为缓存命中率维度（后加）：
// PromptTokens 是归一化后的命中率分母——OpenAI 语义下等于原始 prompt_tokens（已含缓存读），
// Claude 语义（含 legacy 派生）下等于 input + cache_read（不含 cache_creation），
// 命中率 = cache_tokens / prompt_tokens；历史存量行三列为 0，可经全量重建从日志回填。
type QuotaData struct {
	Id        int    `json:"id"`
	UserID    int    `json:"user_id" gorm:"index"`
	Username  string `json:"username" gorm:"index:idx_qdt_model_user_name,priority:2;size:64;default:''"`
	ModelName string `json:"model_name" gorm:"index:idx_qdt_model_user_name,priority:1;size:64;default:''"`
	ChannelId int    `json:"channel_id" gorm:"default:0;index"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;index:idx_qdt_created_at,priority:2"`
	TokenUsed int    `json:"token_used" gorm:"default:0"`
	Count     int    `json:"count" gorm:"default:0"`
	Quota     int    `json:"quota" gorm:"default:0"`
	// 缓存读（命中）token 累计，仅上游上报缓存信息的请求非 0
	CacheTokens int `json:"cache_tokens" gorm:"default:0"`
	// 缓存写 token 累计（Claude 语义为 cache_write_tokens/cache_creation_tokens 归一化总量）
	CacheCreationTokens int `json:"cache_creation_tokens" gorm:"default:0"`
	// 归一化命中率分母，口径见结构体注释
	PromptTokens int `json:"prompt_tokens" gorm:"default:0"`
}

func UpdateQuotaData() {
	for {
		if common.DataExportEnabled {
			common.SysLog("正在更新数据看板数据...")
			SaveQuotaDataCache()
		}
		time.Sleep(time.Duration(common.DataExportInterval) * time.Minute)
	}
}

var CacheQuotaData = make(map[string]*QuotaData)
var CacheQuotaDataLock = sync.Mutex{}

// quotaDataMaintenanceLock 串行化缓存批量落库（SaveQuotaDataCache）与全量重建，
// 避免重建执行期间后台导出把旧缓存写入 quota_data 造成重复计数。
var quotaDataMaintenanceLock = sync.Mutex{}

func logQuotaDataCache(userId int, username string, modelName string, channelId int, quota int, createdAt int64, tokenUsed int, cacheTokens int, cacheCreationTokens int, promptTokens int) {
	key := fmt.Sprintf("%d-%s-%s-%d-%d", userId, username, modelName, channelId, createdAt)
	quotaData, ok := CacheQuotaData[key]
	if ok {
		quotaData.Count += 1
		quotaData.Quota += quota
		quotaData.TokenUsed += tokenUsed
		quotaData.CacheTokens += cacheTokens
		quotaData.CacheCreationTokens += cacheCreationTokens
		quotaData.PromptTokens += promptTokens
	} else {
		quotaData = &QuotaData{
			UserID:              userId,
			Username:            username,
			ModelName:           modelName,
			ChannelId:           channelId,
			CreatedAt:           createdAt,
			Count:               1,
			Quota:               quota,
			TokenUsed:           tokenUsed,
			CacheTokens:         cacheTokens,
			CacheCreationTokens: cacheCreationTokens,
			PromptTokens:        promptTokens,
		}
	}
	CacheQuotaData[key] = quotaData
}

func LogQuotaData(userId int, username string, modelName string, channelId int, quota int, createdAt int64, tokenUsed int, cacheTokens int, cacheCreationTokens int, promptTokens int) {
	// 只精确到小时
	createdAt = createdAt - (createdAt % 3600)

	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	logQuotaDataCache(userId, username, modelName, channelId, quota, createdAt, tokenUsed, cacheTokens, cacheCreationTokens, promptTokens)
}

func SaveQuotaDataCache() {
	quotaDataMaintenanceLock.Lock()
	defer quotaDataMaintenanceLock.Unlock()
	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	size := len(CacheQuotaData)
	// 如果缓存中有数据，就保存到数据库中
	// 1. 先查询数据库中是否有数据
	// 2. 如果有数据，就更新数据
	// 3. 如果没有数据，就插入数据
	for _, quotaData := range CacheQuotaData {
		quotaDataDB := &QuotaData{}
		DB.Table("quota_data").Where("user_id = ? and username = ? and model_name = ? and channel_id = ? and created_at = ?",
			quotaData.UserID, quotaData.Username, quotaData.ModelName, quotaData.ChannelId, quotaData.CreatedAt).First(quotaDataDB)
		if quotaDataDB.Id > 0 {
			//quotaDataDB.Count += quotaData.Count
			//quotaDataDB.Quota += quotaData.Quota
			//DB.Table("quota_data").Save(quotaDataDB)
			increaseQuotaData(quotaData.UserID, quotaData.Username, quotaData.ModelName, quotaData.ChannelId, quotaData.Count, quotaData.Quota, quotaData.CreatedAt, quotaData.TokenUsed, quotaData.CacheTokens, quotaData.CacheCreationTokens, quotaData.PromptTokens)
		} else {
			DB.Table("quota_data").Create(quotaData)
		}
	}
	CacheQuotaData = make(map[string]*QuotaData)
	common.SysLog(fmt.Sprintf("保存数据看板数据成功，共保存%d条数据", size))
}

func increaseQuotaData(userId int, username string, modelName string, channelId int, count int, quota int, createdAt int64, tokenUsed int, cacheTokens int, cacheCreationTokens int, promptTokens int) {
	err := DB.Table("quota_data").Where("user_id = ? and username = ? and model_name = ? and channel_id = ? and created_at = ?",
		userId, username, modelName, channelId, createdAt).Updates(map[string]interface{}{
		"count":                 gorm.Expr("count + ?", count),
		"quota":                 gorm.Expr("quota + ?", quota),
		"token_used":            gorm.Expr("token_used + ?", tokenUsed),
		"cache_tokens":          gorm.Expr("cache_tokens + ?", cacheTokens),
		"cache_creation_tokens": gorm.Expr("cache_creation_tokens + ?", cacheCreationTokens),
		"prompt_tokens":         gorm.Expr("prompt_tokens + ?", promptTokens),
	}).Error
	if err != nil {
		common.SysLog(fmt.Sprintf("increaseQuotaData error: %s", err))
	}
}

func GetQuotaDataByUsername(username string, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	err = DB.Table("quota_data").Where("LOWER(username) = LOWER(?) and created_at >= ? and created_at <= ?", username, startTime, endTime).Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetQuotaDataByUserId(userId int, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	err = DB.Table("quota_data").Where("user_id = ? and created_at >= ? and created_at <= ?", userId, startTime, endTime).Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetQuotaDataGroupByUser(startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	err = DB.Table("quota_data").
		Select("username, created_at, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, "+
			"sum(cache_tokens) as cache_tokens, sum(cache_creation_tokens) as cache_creation_tokens, sum(prompt_tokens) as prompt_tokens").
		Where("created_at >= ? and created_at <= ?", startTime, endTime).
		Group("username, created_at").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetQuotaDataGroupByUserAndModel(startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	err = DB.Table("quota_data").
		Select("username, model_name, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, "+
			"sum(cache_tokens) as cache_tokens, sum(cache_creation_tokens) as cache_creation_tokens, sum(prompt_tokens) as prompt_tokens").
		Where("created_at >= ? and created_at <= ?", startTime, endTime).
		Group("username, model_name").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

// ============================================================================
// 从消费日志全量重建 quota_data（管理员手动触发的一次性运维操作）
// ============================================================================

// logDBDialect 返回 LOG_DB 实际使用的数据库方言（gorm Dialector 名，
// 与 common.DatabaseType* 常量取值一致：postgres/mysql/sqlite）。
// 发往 LOG_DB 的 SQL 方言以连接自身的 Dialector 为准，
// 而非 common.LogSqlType / common.Using* 全局标志——这些标志反映主库引擎，
// 且 LogSqlType 在 LOG_SQL_DSN 未设置（LOG_DB 复用主库）的回退路径上
// 可能未按实际引擎赋值（见 InitLogDB 的同步修正；以 Dialector 为准可彻底免疫）。
func logDBDialect() string {
	return LOG_DB.Dialector.Name()
}

// quotaDataHourBucketExpr 将日志的 created_at 截断到小时桶。
// 聚合在 LOG_DB 上执行，方言按 LOG_DB 实际引擎选择（日志库可能与主库不同引擎）。
func quotaDataHourBucketExpr() string {
	if logDBDialect() == common.DatabaseTypeMySQL {
		return "FLOOR(created_at / 3600) * 3600"
	}
	// SQLite/PostgreSQL 的整型除法天然截断
	return "(created_at / 3600) * 3600"
}

// quotaDataOtherNumExpr 从 logs.other（JSON 文本）提取数值字段的跨方言表达式。
// 聚合在 LOG_DB 上执行，方言按 LOG_DB 实际引擎选择；
// 历史存量行 other 可能为空串或非 JSON 文本，非法时返回 NULL（sum/coalesce 会忽略），
// PostgreSQL 复用 log.go 的 pgJsonObjectExpr 前置校验，避免对非 JSON 文本执行 ::jsonb 报错。
func quotaDataOtherNumExpr(path string) string {
	switch logDBDialect() {
	case common.DatabaseTypeMySQL:
		return fmt.Sprintf("CASE WHEN JSON_VALID(logs.other) THEN CAST(JSON_EXTRACT(logs.other, '%s') AS UNSIGNED) ELSE NULL END", path)
	case common.DatabaseTypePostgreSQL:
		return fmt.Sprintf("((%s) ->> '%s')::bigint", pgJsonObjectExpr("logs.other"), strings.TrimPrefix(path, "$."))
	default:
		return fmt.Sprintf("CASE WHEN json_valid(logs.other) THEN json_extract(logs.other, '%s') ELSE NULL END", path)
	}
}

// quotaDataOtherStrExpr 从 logs.other 提取字符串字段的跨方言表达式（结果已去引号，非法 JSON 返回 NULL）。
func quotaDataOtherStrExpr(path string) string {
	switch logDBDialect() {
	case common.DatabaseTypeMySQL:
		return fmt.Sprintf("CASE WHEN JSON_VALID(logs.other) THEN JSON_UNQUOTE(JSON_EXTRACT(logs.other, '%s')) ELSE NULL END", path)
	case common.DatabaseTypePostgreSQL:
		return fmt.Sprintf("((%s) ->> '%s')", pgJsonObjectExpr("logs.other"), strings.TrimPrefix(path, "$."))
	default:
		return fmt.Sprintf("CASE WHEN json_valid(logs.other) THEN json_extract(logs.other, '%s') ELSE NULL END", path)
	}
}

// quotaDataAnthropicCondExpr 判定一行日志是否为 Claude（anthropic）语义口径：
// 显式标记 usage_semantic=anthropic，或存在 cache_creation_tokens_5m/1h 键的
// legacy Claude 派生 usage（OpenAI 格式但无语义标记，prompt 同样不含缓存）。
// 表达式对非 anthropic 行返回假（含 NULL），此时分母不做缓存加回。
func quotaDataAnthropicCondExpr() string {
	return fmt.Sprintf("(%s = 'anthropic' OR %s IS NOT NULL OR %s IS NOT NULL)",
		quotaDataOtherStrExpr("$.usage_semantic"),
		quotaDataOtherNumExpr("$.cache_creation_tokens_5m"),
		quotaDataOtherNumExpr("$.cache_creation_tokens_1h"))
}

// QuotaDataRebuildPreview 重建前的对比信息，避免误删比日志更完整的历史数据。
type QuotaDataRebuildPreview struct {
	LogConsumeRows      int64 `json:"log_consume_rows"`
	LogFirstCreatedAt   int64 `json:"log_first_created_at"`
	LogLastCreatedAt    int64 `json:"log_last_created_at"`
	QuotaDataRows       int64 `json:"quota_data_rows"`
	QuotaFirstCreatedAt int64 `json:"quota_data_first_created_at"`
	QuotaLastCreatedAt  int64 `json:"quota_data_last_created_at"`
}

// GetQuotaDataRebuildPreview 对比 logs(type=消费) 与 quota_data 的行数和时间覆盖。
// 如果日志的起始时间明显晚于 quota_data，说明日志被清理过，重建会丢失历史。
func GetQuotaDataRebuildPreview() (QuotaDataRebuildPreview, error) {
	var preview QuotaDataRebuildPreview
	if err := LOG_DB.Table("logs").
		Select("count(*) as log_consume_rows, coalesce(min(created_at), 0) as log_first_created_at, coalesce(max(created_at), 0) as log_last_created_at").
		Where("type = ?", LogTypeConsume).
		Scan(&preview).Error; err != nil {
		return preview, err
	}
	if err := DB.Table("quota_data").
		Select("count(*) as quota_data_rows, coalesce(min(created_at), 0) as quota_first_created_at, coalesce(max(created_at), 0) as quota_last_created_at").
		Scan(&preview).Error; err != nil {
		return preview, err
	}
	return preview, nil
}

// RebuildQuotaDataFromLogs 从 logs 的 type=消费 记录全量重建 quota_data。
// 口径说明：日志中任务计费（RecordTaskBillingLog）也是 type=消费，会被算进来，
// 因此重建后的模型看板总额可能与重建前不同（这是全量重建方案的已知差异）。
// 聚合按 用户+用户名+模型+渠道+小时桶 分组，生成的数据自带 channel_id。
// 缓存维度（从 other JSON 提取，口径与写入链路一致）：
//   - cache_tokens = sum(other.cache_tokens)（缓存读）；
//   - cache_creation_tokens = sum(coalesce(cache_write_tokens, cache_creation_tokens))（缓存写归一化总量）；
//   - prompt_tokens（命中率分母）= sum(prompt_tokens) + anthropic 语义行的 sum(cache_tokens)：
//     OpenAI 语义的日志 prompt_tokens 已含缓存读；Claude 语义（含 legacy 派生，经
//     usage_semantic / cache_creation_tokens_5m/1h 键识别）的日志 prompt_tokens 为纯 input，需加回缓存读。
func RebuildQuotaDataFromLogs() (int64, error) {
	quotaDataMaintenanceLock.Lock()
	defer quotaDataMaintenanceLock.Unlock()

	bucketExpr := quotaDataHourBucketExpr()
	cacheReadExpr := quotaDataOtherNumExpr("$.cache_tokens")
	anthropicCond := quotaDataAnthropicCondExpr()
	var rows []QuotaData
	// 先读出全部聚合结果再开启事务写入，避免在读游标未关闭时占用数据库连接（SQLite 单连接会死锁）
	err := LOG_DB.Table("logs").
		Select(fmt.Sprintf("user_id, username, model_name, channel_id, %s as created_at, "+
			"count(*) as count, COALESCE(sum(quota), 0) as quota, "+
			"COALESCE(sum(prompt_tokens) + sum(completion_tokens), 0) as token_used, "+
			"COALESCE(sum(%s), 0) as cache_tokens, "+
			"COALESCE(sum(COALESCE(%s, %s)), 0) as cache_creation_tokens, "+
			"COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(CASE WHEN %s THEN COALESCE(%s, 0) ELSE 0 END), 0) as prompt_tokens",
			bucketExpr, cacheReadExpr,
			quotaDataOtherNumExpr("$.cache_write_tokens"), quotaDataOtherNumExpr("$.cache_creation_tokens"),
			anthropicCond, cacheReadExpr)).
		Where("type = ?", LogTypeConsume).
		Group(fmt.Sprintf("user_id, username, model_name, channel_id, %s", bucketExpr)).
		Find(&rows).Error
	if err != nil {
		return 0, err
	}

	// 聚合结果已覆盖缓存中条目的来源日志；写入前清空缓存，
	// 避免重建后旧缓存再次落库被重复计数。
	CacheQuotaDataLock.Lock()
	CacheQuotaData = make(map[string]*QuotaData)
	CacheQuotaDataLock.Unlock()

	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM quota_data").Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Table("quota_data").CreateInBatches(rows, 1000).Error
	})
	if err != nil {
		return 0, err
	}

	return int64(len(rows)), nil
}

func GetAllQuotaDates(startTime int64, endTime int64, username string) (quotaData []*QuotaData, err error) {
	if username != "" {
		return GetQuotaDataByUsername(username, startTime, endTime)
	}
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	// only select model_name, sum(count) as count, sum(quota) as quota, model_name, created_at from quota_data group by model_name, created_at;
	//err = DB.Table("quota_data").Where("created_at >= ? and created_at <= ?", startTime, endTime).Find(&quotaDatas).Error
	err = DB.Table("quota_data").Select("model_name, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, "+
		"sum(cache_tokens) as cache_tokens, sum(cache_creation_tokens) as cache_creation_tokens, sum(prompt_tokens) as prompt_tokens, created_at").Where("created_at >= ? and created_at <= ?", startTime, endTime).Group("model_name, created_at").Find(&quotaDatas).Error
	return quotaDatas, err
}
