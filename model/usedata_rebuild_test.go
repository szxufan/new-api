package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertRebuildLog(t *testing.T, userId int, username, modelName string, channelId int, createdAt int64, logType, quota, promptTokens, completionTokens int) {
	t.Helper()
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             logType,
		ModelName:        modelName,
		Quota:            quota,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		ChannelId:        channelId,
	}).Error)
}

func insertRebuildLogWithOther(t *testing.T, userId int, username, modelName string, channelId int, createdAt int64, quota, promptTokens, completionTokens int, other string) {
	t.Helper()
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             LogTypeConsume,
		ModelName:        modelName,
		Quota:            quota,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		ChannelId:        channelId,
		Other:            other,
	}).Error)
}

func TestRebuildQuotaDataFromLogs(t *testing.T) {
	truncateTables(t)
	resetQuotaDataCache(t)
	require.NoError(t, DB.AutoMigrate(&QuotaData{}))

	base := time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC).Unix()
	hour := base / 3600 * 3600
	nextHour := hour + 3600

	// 同用户+模型+渠道+小时的两条消费日志：应聚合成一行
	insertRebuildLog(t, 1, "u1", "gpt-test", 1, base, LogTypeConsume, 100, 30, 10)
	insertRebuildLog(t, 1, "u1", "gpt-test", 1, base+60, LogTypeConsume, 200, 20, 5)
	// 另一渠道同一小时
	insertRebuildLog(t, 1, "u1", "gpt-test", 2, base, LogTypeConsume, 500, 100, 50)
	// 下一小时
	insertRebuildLog(t, 1, "u1", "gpt-test", 1, nextHour, LogTypeConsume, 50, 3, 2)
	// 非消费日志必须排除
	insertRebuildLog(t, 1, "u1", "gpt-test", 1, base, LogTypeManage, 9999, 0, 0)

	// 重建前塞一行旧数据，应被清空
	require.NoError(t, DB.Create(&QuotaData{
		UserID: 99, Username: "old", ModelName: "old-model", ChannelId: 0,
		CreatedAt: hour, Count: 1, Quota: 99999, TokenUsed: 1,
	}).Error)

	rows, err := RebuildQuotaDataFromLogs()
	require.NoError(t, err)
	assert.EqualValues(t, 3, rows)

	var quotaRows []QuotaData
	require.NoError(t, DB.Table("quota_data").Find(&quotaRows).Error)
	require.Len(t, quotaRows, 3)

	byKey := make(map[string]QuotaData, len(quotaRows))
	for _, row := range quotaRows {
		byKey[fmt.Sprintf("%d-%d", row.ChannelId, row.CreatedAt)] = row
	}

	first := byKey[fmt.Sprintf("1-%d", hour)]
	assert.Equal(t, 2, first.Count)
	assert.Equal(t, 300, first.Quota)
	assert.Equal(t, 65, first.TokenUsed) // (30+10)+(20+5)

	other := byKey[fmt.Sprintf("2-%d", hour)]
	assert.Equal(t, 500, other.Quota)
	assert.Equal(t, 150, other.TokenUsed)

	next := byKey[fmt.Sprintf("1-%d", nextHour)]
	assert.Equal(t, 50, next.Quota)

	// 内存缓存已被清空，避免下个周期重复累加
	CacheQuotaDataLock.Lock()
	assert.Len(t, CacheQuotaData, 0)
	CacheQuotaDataLock.Unlock()
}

// 重建缓存口径：
//   - OpenAI 语义：日志 prompt_tokens 已含缓存读 → 分母不调整；
//   - Anthropic 语义（usage_semantic 标记）：日志 prompt_tokens 为纯 input → 分母加回 cache_read；
//   - Legacy Claude 派生（无标记，凭 cache_creation_tokens_5m/1h 键识别）：同 anthropic 口径加回；
//   - 缓存写取 cache_write_tokens，兜底 cache_creation_tokens；
//   - other 为空串 / 非 JSON 文本的历史存量行不报错，缓存计 0。
func TestRebuildQuotaDataCacheSemantics(t *testing.T) {
	truncateTables(t)
	resetQuotaDataCache(t)
	require.NoError(t, DB.AutoMigrate(&QuotaData{}))

	base := time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC).Unix()
	hour := base / 3600 * 3600

	// OpenAI 语义：分母不调整
	insertRebuildLogWithOther(t, 1, "u1", "gpt-test", 1, hour, 100, 1000, 10,
		`{"cache_tokens":300,"cache_ratio":0.5}`)
	// Anthropic 语义：分母 = input + cache_read；缓存写取 cache_write_tokens
	insertRebuildLogWithOther(t, 1, "u1", "claude-test", 1, hour, 100, 800, 10,
		`{"cache_tokens":400,"cache_write_tokens":200,"usage_semantic":"anthropic"}`)
	// Legacy Claude 派生（无 usage_semantic，凭 _5m 键识别）：分母加回缓存读；缓存写兜底 cache_creation_tokens
	insertRebuildLogWithOther(t, 1, "u1", "claude-legacy", 1, hour, 100, 600, 10,
		`{"cache_tokens":100,"cache_creation_tokens":150,"cache_creation_tokens_5m":50}`)
	// other 为空串 / 非 JSON 文本：不得报错，缓存计 0
	insertRebuildLogWithOther(t, 1, "u1", "no-cache", 1, hour, 100, 200, 10, "")
	insertRebuildLogWithOther(t, 1, "u1", "bad-json", 1, hour, 100, 300, 10, "plain text")

	rows, err := RebuildQuotaDataFromLogs()
	require.NoError(t, err)
	assert.EqualValues(t, 5, rows)

	var quotaRows []QuotaData
	require.NoError(t, DB.Table("quota_data").Find(&quotaRows).Error)
	require.Len(t, quotaRows, 5)

	byModel := make(map[string]QuotaData, len(quotaRows))
	for _, row := range quotaRows {
		byModel[row.ModelName] = row
	}

	openai := byModel["gpt-test"]
	assert.Equal(t, 300, openai.CacheTokens)
	assert.Equal(t, 0, openai.CacheCreationTokens)
	assert.Equal(t, 1000, openai.PromptTokens) // 不加回

	anthropic := byModel["claude-test"]
	assert.Equal(t, 400, anthropic.CacheTokens)
	assert.Equal(t, 200, anthropic.CacheCreationTokens)
	assert.Equal(t, 1200, anthropic.PromptTokens) // 800 + 400

	legacy := byModel["claude-legacy"]
	assert.Equal(t, 100, legacy.CacheTokens)
	assert.Equal(t, 150, legacy.CacheCreationTokens)
	assert.Equal(t, 700, legacy.PromptTokens) // 600 + 100

	noCache := byModel["no-cache"]
	assert.Equal(t, 0, noCache.CacheTokens)
	assert.Equal(t, 0, noCache.CacheCreationTokens)
	assert.Equal(t, 200, noCache.PromptTokens)

	badJson := byModel["bad-json"]
	assert.Equal(t, 0, badJson.CacheTokens)
	assert.Equal(t, 0, badJson.CacheCreationTokens)
	assert.Equal(t, 300, badJson.PromptTokens)
}

func TestGetQuotaDataRebuildPreview(t *testing.T) {
	truncateTables(t)
	resetQuotaDataCache(t)
	require.NoError(t, DB.AutoMigrate(&QuotaData{}))

	base := time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC).Unix()
	insertRebuildLog(t, 1, "u1", "gpt-test", 1, base, LogTypeConsume, 100, 10, 5)
	insertRebuildLog(t, 1, "u1", "gpt-test", 1, base+3600, LogTypeManage, 999, 0, 0)
	require.NoError(t, DB.Create(&QuotaData{
		UserID: 1, Username: "u1", ModelName: "gpt-test", ChannelId: 0,
		CreatedAt: base - 7200, Count: 1, Quota: 50, TokenUsed: 5,
	}).Error)

	preview, err := GetQuotaDataRebuildPreview()
	require.NoError(t, err)
	assert.EqualValues(t, 1, preview.LogConsumeRows)
	assert.EqualValues(t, base, preview.LogFirstCreatedAt)
	assert.EqualValues(t, base, preview.LogLastCreatedAt)
	assert.EqualValues(t, 1, preview.QuotaDataRows)
	assert.EqualValues(t, base-7200, preview.QuotaFirstCreatedAt)
}
