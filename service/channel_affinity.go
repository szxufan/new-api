package service

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
	"github.com/samber/hot/pkg/base"
	"github.com/tidwall/gjson"
)

const (
	ginKeyChannelAffinityCacheKey   = "channel_affinity_cache_key"
	ginKeyChannelAffinityTTLSeconds = "channel_affinity_ttl_seconds"
	ginKeyChannelAffinityMeta       = "channel_affinity_meta"
	ginKeyChannelAffinityLogInfo    = "channel_affinity_log_info"
	ginKeyChannelAffinitySkipRetry  = "channel_affinity_skip_retry_on_failure"

	channelAffinityCacheNamespace           = "new-api:channel_affinity:v1"
	channelAffinityUsageCacheStatsNamespace = "new-api:channel_affinity_usage_cache_stats:v1"
	channelAffinityIndexNamespace           = "new-api:channel_affinity_index:v1"
	channelAffinityProbeNamespace           = "new-api:channel_affinity_probe:v1"
)

var (
	channelAffinityCacheOnce sync.Once
	channelAffinityCache     *cachex.HybridCache[int]

	channelAffinityUsageCacheStatsOnce  sync.Once
	channelAffinityUsageCacheStatsCache *cachex.HybridCache[ChannelAffinityUsageCacheCounters]

	channelAffinityRegexCache sync.Map // map[string]*regexp.Regexp

	// channelAffinityCountMap 存储每个渠道的亲和性条目计数（内存模式精确值）。
	// key: channelID (int), value: *atomic.Int64
	channelAffinityCountMap sync.Map
)

type channelAffinityMeta struct {
	CacheKey       string
	TTLSeconds     int
	RuleName       string
	SkipRetry      bool
	ParamTemplate  map[string]interface{}
	KeySourceType  string
	KeySourceKey   string
	KeySourcePath  string
	KeyHint        string
	KeyFingerprint string
	UsingGroup     string
	ModelName      string
	RequestPath    string
}

type ChannelAffinityStatsContext struct {
	RuleName       string
	UsingGroup     string
	KeyFingerprint string
	TTLSeconds     int64
}

const (
	cacheTokenRateModeCachedOverPrompt           = "cached_over_prompt"
	cacheTokenRateModeCachedOverPromptPlusCached = "cached_over_prompt_plus_cached"
	cacheTokenRateModeMixed                      = "mixed"
)

type ChannelAffinityCacheStats struct {
	Enabled       bool           `json:"enabled"`
	Total         int            `json:"total"`
	Unknown       int            `json:"unknown"`
	ByRuleName    map[string]int `json:"by_rule_name"`
	CacheCapacity int            `json:"cache_capacity"`
	CacheAlgo     string         `json:"cache_algo"`
}

func getChannelAffinityCache() *cachex.HybridCache[int] {
	channelAffinityCacheOnce.Do(func() {
		setting := operation_setting.GetChannelAffinitySetting()
		capacity := setting.MaxEntries
		if capacity <= 0 {
			capacity = 100_000
		}
		defaultTTLSeconds := setting.DefaultTTLSeconds
		if defaultTTLSeconds <= 0 {
			defaultTTLSeconds = 3600
		}

		channelAffinityCache = cachex.NewHybridCache(cachex.HybridCacheConfig[int]{
			Namespace: cachex.Namespace(channelAffinityCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.IntCodec{},
			Memory: func() *hot.HotCache[string, int] {
				return hot.NewHotCache[string, int](hot.LRU, capacity).
					WithTTL(time.Duration(defaultTTLSeconds) * time.Second).
					WithJanitor().
					WithEvictionCallback(func(reason base.EvictionReason, key string, value int) {
						// 条目被淘汰（容量淘汰或 TTL 过期），递减对应渠道的亲和性计数
						decrementChannelAffinityCount(value)
					}).
					Build()
			},
		})
	})
	return channelAffinityCache
}

// ---- 内存模式亲和性计数器 ----

// incrementChannelAffinityCount 原子递增指定渠道的亲和性计数（内存模式）。
func incrementChannelAffinityCount(channelID int) {
	val, _ := channelAffinityCountMap.LoadOrStore(channelID, new(atomic.Int64))
	val.(*atomic.Int64).Add(1)
}

// decrementChannelAffinityCount 原子递减指定渠道的亲和性计数（内存模式）。
// 计数不低于 0。
func decrementChannelAffinityCount(channelID int) {
	val, ok := channelAffinityCountMap.Load(channelID)
	if !ok {
		return
	}
	counter := val.(*atomic.Int64)
	for {
		cur := counter.Load()
		if cur <= 0 {
			return
		}
		if counter.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

// resetChannelAffinityCounts 清除所有亲和性计数（内存模式）。
func resetChannelAffinityCounts() {
	channelAffinityCountMap.Range(func(key, _ interface{}) bool {
		channelAffinityCountMap.Delete(key)
		return true
	})
}

// getChannelAffinityCountsMem 从内存原子计数器读取指定渠道的亲和性计数。
func getChannelAffinityCountsMem(channelIDs []int) map[int]int64 {
	result := make(map[int]int64, len(channelIDs))
	for _, id := range channelIDs {
		val, ok := channelAffinityCountMap.Load(id)
		if ok {
			result[id] = val.(*atomic.Int64).Load()
		} else {
			result[id] = 0
		}
	}
	return result
}

// ---- Redis 反向索引 ----

// recordChannelAffinityIndexRedis 在 Redis 中维护渠道亲和性反向索引。
// 写入时：SADD index:{channelID} cacheKeySuffix
// 覆盖时：先 SREM index:{oldChannelID} cacheKeySuffix，再 SADD index:{newChannelID} cacheKeySuffix
func recordChannelAffinityIndexRedis(cacheKeySuffix string, oldChannelID, newChannelID int) {
	if common.RDB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pipe := common.RDB.Pipeline()

	if oldChannelID > 0 && oldChannelID != newChannelID {
		oldKey := fmt.Sprintf("%s:%d", channelAffinityIndexNamespace, oldChannelID)
		pipe.SRem(ctx, oldKey, cacheKeySuffix)
	}

	newKey := fmt.Sprintf("%s:%d", channelAffinityIndexNamespace, newChannelID)
	pipe.SAdd(ctx, newKey, cacheKeySuffix)

	_, _ = pipe.Exec(ctx)
}

// getChannelAffinityCountsRedis 从 Redis 反向索引精确统计指定渠道的亲和性计数。
// 1. SMEMBERS 获取该渠道的所有亲和性键
// 2. MGET 确认哪些键仍然存在
// 3. 惰性清理已过期的键
func getChannelAffinityCountsRedis(channelIDs []int) map[int]int64 {
	result := make(map[int]int64, len(channelIDs))
	if common.RDB == nil || len(channelIDs) == 0 {
		for _, id := range channelIDs {
			result[id] = 0
		}
		return result
	}

	for _, channelID := range channelIDs {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)

		indexKey := fmt.Sprintf("%s:%d", channelAffinityIndexNamespace, channelID)
		members, err := common.RDB.SMembers(ctx, indexKey).Result()
		cancel()
		if err != nil || len(members) == 0 {
			result[channelID] = 0
			continue
		}

		// 构造完整的主缓存键
		fullKeys := make([]string, len(members))
		for i, suffix := range members {
			fullKeys[i] = channelAffinityCacheNamespace + ":" + suffix
		}

		ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
		vals, err := common.RDB.MGet(ctx2, fullKeys...).Result()
		cancel2()
		if err != nil {
			result[channelID] = 0
			continue
		}

		count := int64(0)
		var expiredSuffixes []string
		for i, val := range vals {
			if val != nil {
				count++
			} else {
				expiredSuffixes = append(expiredSuffixes, members[i])
			}
		}

		// 惰性清理已过期的键
		if len(expiredSuffixes) > 0 {
			ctx3, cancel3 := context.WithTimeout(context.Background(), 5*time.Second)
			pipe := common.RDB.Pipeline()
			for _, suffix := range expiredSuffixes {
				pipe.SRem(ctx3, indexKey, suffix)
			}
			_, _ = pipe.Exec(ctx3)
			cancel3()
		}

		result[channelID] = count
	}

	return result
}

// clearChannelAffinityIndexRedis 清除 Redis 中指定渠道的反向索引。
func clearChannelAffinityIndexRedis(channelIDs []int) {
	if common.RDB == nil || len(channelIDs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pipe := common.RDB.Pipeline()
	for _, channelID := range channelIDs {
		indexKey := fmt.Sprintf("%s:%d", channelAffinityIndexNamespace, channelID)
		pipe.Del(ctx, indexKey)
	}
	_, _ = pipe.Exec(ctx)
}

// ---- 统一查询接口 ----

// GetChannelAffinityCounts 返回指定渠道的亲和性计数（精确值）。
// 内存模式：从原子计数器读取。
// Redis 模式：通过反向索引 Set + MGET 精确统计。
func GetChannelAffinityCounts(channelIDs []int) map[int]int64 {
	cache := getChannelAffinityCache()
	if cache.IsRedisOn() {
		return getChannelAffinityCountsRedis(channelIDs)
	}
	return getChannelAffinityCountsMem(channelIDs)
}

// FillChannelAffinityCounts 批量查询并回填每个渠道当前的亲和性计数。
// 内存模式读取原子计数器，Redis 模式走反向索引精确统计，均为精确值。
func FillChannelAffinityCounts(channels []*model.Channel) {
	if len(channels) == 0 {
		return
	}
	channelIDs := make([]int, 0, len(channels))
	for _, ch := range channels {
		if ch != nil && ch.Id > 0 {
			channelIDs = append(channelIDs, ch.Id)
		}
	}
	if len(channelIDs) == 0 {
		return
	}
	counts := GetChannelAffinityCounts(channelIDs)
	for _, ch := range channels {
		if ch == nil || ch.Id <= 0 {
			continue
		}
		ch.AffinityCount = counts[ch.Id]
	}
}

// IsChannelAffinityMatched 检查当前请求是否匹配了亲和性规则。
// 由 GetPreferredChannelByAffinity 在匹配规则时设置 ginKeyChannelAffinityCacheKey。
func IsChannelAffinityMatched(c *gin.Context) bool {
	if c == nil {
		return false
	}
	_, ok := c.Get(ginKeyChannelAffinityCacheKey)
	return ok
}

func GetChannelAffinityCacheStats() ChannelAffinityCacheStats {
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil {
		return ChannelAffinityCacheStats{
			Enabled:    false,
			Total:      0,
			Unknown:    0,
			ByRuleName: map[string]int{},
		}
	}

	cache := getChannelAffinityCache()
	mainCap, _ := cache.Capacity()
	mainAlgo, _ := cache.Algorithm()

	rules := setting.Rules
	ruleByName := make(map[string]operation_setting.ChannelAffinityRule, len(rules))
	for _, r := range rules {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			continue
		}
		if !r.IncludeRuleName {
			continue
		}
		ruleByName[name] = r
	}

	byRuleName := make(map[string]int, len(ruleByName))
	for name := range ruleByName {
		byRuleName[name] = 0
	}

	keys, err := cache.Keys()
	if err != nil {
		common.SysError(fmt.Sprintf("channel affinity cache list keys failed: err=%v", err))
		keys = nil
	}
	total := len(keys)
	unknown := 0
	for _, k := range keys {
		prefix := channelAffinityCacheNamespace + ":"
		if !strings.HasPrefix(k, prefix) {
			unknown++
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		parts := strings.Split(rest, ":")
		if len(parts) < 2 {
			unknown++
			continue
		}
		ruleName := parts[0]
		rule, ok := ruleByName[ruleName]
		if !ok {
			unknown++
			continue
		}
		if rule.IncludeModelName {
			if len(parts) < 3 {
				unknown++
				continue
			}
		}
		if rule.IncludeUsingGroup {
			minParts := 3
			if rule.IncludeModelName {
				minParts = 4
			}
			if len(parts) < minParts {
				unknown++
				continue
			}
		}
		byRuleName[ruleName]++
	}

	return ChannelAffinityCacheStats{
		Enabled:       setting.Enabled,
		Total:         total,
		Unknown:       unknown,
		ByRuleName:    byRuleName,
		CacheCapacity: mainCap,
		CacheAlgo:     mainAlgo,
	}
}

func ClearChannelAffinityCacheAll() int {
	cache := getChannelAffinityCache()
	keys, err := cache.Keys()
	if err != nil {
		common.SysError(fmt.Sprintf("channel affinity cache list keys failed: err=%v", err))
		keys = nil
	}
	if len(keys) > 0 {
		// 在删除前维护亲和性计数
		if cache.IsRedisOn() {
			// Redis 模式：收集所有渠道 ID，清除反向索引
			channelIDSet := make(map[int]bool)
			prefix := channelAffinityCacheNamespace + ":"
			for _, fullKey := range keys {
				suffix := strings.TrimPrefix(fullKey, prefix)
				val, found, _ := cache.Get(suffix)
				if found {
					channelIDSet[val] = true
				}
			}
			var channelIDs []int
			for id := range channelIDSet {
				channelIDs = append(channelIDs, id)
			}
			clearChannelAffinityIndexRedis(channelIDs)
		} else {
			// 内存模式：遍历所有键获取值并递减计数
			prefix := channelAffinityCacheNamespace + ":"
			for _, fullKey := range keys {
				suffix := strings.TrimPrefix(fullKey, prefix)
				val, found, _ := cache.Get(suffix)
				if found {
					decrementChannelAffinityCount(val)
				}
			}
		}

		if _, err := cache.DeleteMany(keys); err != nil {
			common.SysError(fmt.Sprintf("channel affinity cache delete many failed: err=%v", err))
		}
	}
	return len(keys)
}

func ClearChannelAffinityCacheByRuleName(ruleName string) (int, error) {
	ruleName = strings.TrimSpace(ruleName)
	if ruleName == "" {
		return 0, fmt.Errorf("rule_name 不能为空")
	}

	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil {
		return 0, fmt.Errorf("channel_affinity_setting 未初始化")
	}

	var matchedRule *operation_setting.ChannelAffinityRule
	for i := range setting.Rules {
		r := &setting.Rules[i]
		if strings.TrimSpace(r.Name) != ruleName {
			continue
		}
		matchedRule = r
		break
	}
	if matchedRule == nil {
		return 0, fmt.Errorf("未知规则名称")
	}
	if !matchedRule.IncludeRuleName {
		return 0, fmt.Errorf("该规则未启用 include_rule_name，无法按规则清空缓存")
	}

	cache := getChannelAffinityCache()

	// 在删除前维护亲和性计数：遍历该规则前缀下的所有键
	allKeys, _ := cache.Keys()
	prefix := channelAffinityCacheNamespace + ":" + ruleName
	if cache.IsRedisOn() {
		// Redis 模式：收集受影响渠道 ID，清除反向索引
		channelIDSet := make(map[int]bool)
		for _, fullKey := range allKeys {
			if !strings.HasPrefix(fullKey, prefix) {
				continue
			}
			suffix := strings.TrimPrefix(fullKey, channelAffinityCacheNamespace+":")
			val, found, _ := cache.Get(suffix)
			if found {
				channelIDSet[val] = true
			}
		}
		var channelIDs []int
		for id := range channelIDSet {
			channelIDs = append(channelIDs, id)
		}
		clearChannelAffinityIndexRedis(channelIDs)
	} else {
		// 内存模式：递减计数
		for _, fullKey := range allKeys {
			if !strings.HasPrefix(fullKey, prefix) {
				continue
			}
			suffix := strings.TrimPrefix(fullKey, channelAffinityCacheNamespace+":")
			val, found, _ := cache.Get(suffix)
			if found {
				decrementChannelAffinityCount(val)
			}
		}
	}

	deleted, err := cache.DeleteByPrefix(ruleName)
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

func matchAnyRegexCached(patterns []string, s string) bool {
	if len(patterns) == 0 || s == "" {
		return false
	}
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		re, ok := channelAffinityRegexCache.Load(pattern)
		if !ok {
			compiled, err := regexp.Compile(pattern)
			if err != nil {
				continue
			}
			re = compiled
			channelAffinityRegexCache.Store(pattern, re)
		}
		if re.(*regexp.Regexp).MatchString(s) {
			return true
		}
	}
	return false
}

func matchAnyIncludeFold(patterns []string, s string) bool {
	if len(patterns) == 0 || s == "" {
		return false
	}
	sLower := strings.ToLower(s)
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(sLower, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

func extractChannelAffinityValue(c *gin.Context, src operation_setting.ChannelAffinityKeySource) string {
	switch src.Type {
	case "context_int":
		if src.Key == "" {
			return ""
		}
		v := c.GetInt(src.Key)
		if v <= 0 {
			return ""
		}
		return strconv.Itoa(v)
	case "context_string":
		if src.Key == "" {
			return ""
		}
		return strings.TrimSpace(c.GetString(src.Key))
	case "request_header":
		if c == nil || c.Request == nil || src.Key == "" {
			return ""
		}
		return strings.TrimSpace(c.Request.Header.Get(src.Key))
	case "gjson":
		if src.Path == "" {
			return ""
		}
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return ""
		}
		body, err := storage.Bytes()
		if err != nil || len(body) == 0 {
			return ""
		}
		res := gjson.GetBytes(body, src.Path)
		if !res.Exists() {
			return ""
		}
		switch res.Type {
		case gjson.String, gjson.Number, gjson.True, gjson.False:
			return strings.TrimSpace(res.String())
		default:
			return strings.TrimSpace(res.Raw)
		}
	default:
		return ""
	}
}

func buildChannelAffinityCacheKeySuffix(rule operation_setting.ChannelAffinityRule, modelName string, usingGroup string, affinityValue string) string {
	parts := make([]string, 0, 4)
	if rule.IncludeRuleName && rule.Name != "" {
		parts = append(parts, rule.Name)
	}
	if rule.IncludeModelName && modelName != "" {
		parts = append(parts, modelName)
	}
	if rule.IncludeUsingGroup && usingGroup != "" {
		parts = append(parts, usingGroup)
	}
	parts = append(parts, affinityValue)
	return strings.Join(parts, ":")
}

func setChannelAffinityContext(c *gin.Context, meta channelAffinityMeta) {
	c.Set(ginKeyChannelAffinityCacheKey, meta.CacheKey)
	c.Set(ginKeyChannelAffinityTTLSeconds, meta.TTLSeconds)
	c.Set(ginKeyChannelAffinityMeta, meta)
}

func getChannelAffinityContext(c *gin.Context) (string, int, bool) {
	keyAny, ok := c.Get(ginKeyChannelAffinityCacheKey)
	if !ok {
		return "", 0, false
	}
	key, ok := keyAny.(string)
	if !ok || key == "" {
		return "", 0, false
	}
	ttlAny, ok := c.Get(ginKeyChannelAffinityTTLSeconds)
	if !ok {
		return key, 0, true
	}
	ttlSeconds, _ := ttlAny.(int)
	return key, ttlSeconds, true
}

func getChannelAffinityMeta(c *gin.Context) (channelAffinityMeta, bool) {
	anyMeta, ok := c.Get(ginKeyChannelAffinityMeta)
	if !ok {
		return channelAffinityMeta{}, false
	}
	meta, ok := anyMeta.(channelAffinityMeta)
	if !ok {
		return channelAffinityMeta{}, false
	}
	return meta, true
}

func GetChannelAffinityStatsContext(c *gin.Context) (ChannelAffinityStatsContext, bool) {
	if c == nil {
		return ChannelAffinityStatsContext{}, false
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return ChannelAffinityStatsContext{}, false
	}
	ruleName := strings.TrimSpace(meta.RuleName)
	keyFp := strings.TrimSpace(meta.KeyFingerprint)
	usingGroup := strings.TrimSpace(meta.UsingGroup)
	if ruleName == "" || keyFp == "" {
		return ChannelAffinityStatsContext{}, false
	}
	ttlSeconds := int64(meta.TTLSeconds)
	if ttlSeconds <= 0 {
		return ChannelAffinityStatsContext{}, false
	}
	return ChannelAffinityStatsContext{
		RuleName:       ruleName,
		UsingGroup:     usingGroup,
		KeyFingerprint: keyFp,
		TTLSeconds:     ttlSeconds,
	}, true
}

func affinityFingerprint(s string) string {
	if s == "" {
		return ""
	}
	hex := common.Sha1([]byte(s))
	if len(hex) >= 8 {
		return hex[:8]
	}
	return hex
}

func buildChannelAffinityKeyHint(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if len(s) <= 12 {
		return s
	}
	return s[:4] + "..." + s[len(s)-4:]
}

func cloneStringAnyMap(src map[string]interface{}) map[string]interface{} {
	if len(src) == 0 {
		return map[string]interface{}{}
	}
	dst := make(map[string]interface{}, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func mergeChannelOverride(base map[string]interface{}, tpl map[string]interface{}) map[string]interface{} {
	if len(base) == 0 && len(tpl) == 0 {
		return map[string]interface{}{}
	}
	if len(tpl) == 0 {
		return base
	}
	out := cloneStringAnyMap(base)
	for k, v := range tpl {
		if strings.EqualFold(strings.TrimSpace(k), "operations") {
			baseOps, hasBaseOps := extractParamOperations(out[k])
			tplOps, hasTplOps := extractParamOperations(v)
			if hasTplOps {
				if hasBaseOps {
					out[k] = append(tplOps, baseOps...)
				} else {
					out[k] = tplOps
				}
				continue
			}
		}
		if _, exists := out[k]; exists {
			continue
		}
		out[k] = v
	}
	return out
}

func extractParamOperations(value interface{}) ([]interface{}, bool) {
	switch ops := value.(type) {
	case []interface{}:
		if len(ops) == 0 {
			return []interface{}{}, true
		}
		cloned := make([]interface{}, 0, len(ops))
		cloned = append(cloned, ops...)
		return cloned, true
	case []map[string]interface{}:
		cloned := make([]interface{}, 0, len(ops))
		for _, op := range ops {
			cloned = append(cloned, op)
		}
		return cloned, true
	default:
		return nil, false
	}
}

func appendChannelAffinityTemplateAdminInfo(c *gin.Context, meta channelAffinityMeta) {
	if c == nil {
		return
	}
	if len(meta.ParamTemplate) == 0 {
		return
	}

	templateInfo := map[string]interface{}{
		"applied":             true,
		"rule_name":           meta.RuleName,
		"param_override_keys": len(meta.ParamTemplate),
	}
	if anyInfo, ok := c.Get(ginKeyChannelAffinityLogInfo); ok {
		if info, ok := anyInfo.(map[string]interface{}); ok {
			info["override_template"] = templateInfo
			c.Set(ginKeyChannelAffinityLogInfo, info)
			return
		}
	}
	c.Set(ginKeyChannelAffinityLogInfo, map[string]interface{}{
		"reason":            meta.RuleName,
		"rule_name":         meta.RuleName,
		"using_group":       meta.UsingGroup,
		"model":             meta.ModelName,
		"request_path":      meta.RequestPath,
		"key_source":        meta.KeySourceType,
		"key_key":           meta.KeySourceKey,
		"key_path":          meta.KeySourcePath,
		"key_hint":          meta.KeyHint,
		"key_fp":            meta.KeyFingerprint,
		"override_template": templateInfo,
	})
}

// ApplyChannelAffinityOverrideTemplate merges per-rule channel override templates onto the selected channel override config.
func ApplyChannelAffinityOverrideTemplate(c *gin.Context, paramOverride map[string]interface{}) (map[string]interface{}, bool) {
	if c == nil {
		return paramOverride, false
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return paramOverride, false
	}
	if len(meta.ParamTemplate) == 0 {
		return paramOverride, false
	}

	mergedParam := mergeChannelOverride(paramOverride, meta.ParamTemplate)
	appendChannelAffinityTemplateAdminInfo(c, meta)
	return mergedParam, true
}

func GetPreferredChannelByAffinity(c *gin.Context, modelName string, usingGroup string) (int, bool) {
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil || !setting.Enabled {
		return 0, false
	}
	path := ""
	if c != nil && c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	userAgent := ""
	if c != nil && c.Request != nil {
		userAgent = c.Request.UserAgent()
	}

	for i := range setting.Rules {
		rule := &setting.Rules[i]
		if !rule.IsEnabled() {
			continue
		}
		if !matchAnyRegexCached(rule.ModelRegex, modelName) {
			continue
		}
		if matchAnyRegexCached(rule.ModelRegexExclude, modelName) {
			continue
		}
		if len(rule.PathRegex) > 0 && !matchAnyRegexCached(rule.PathRegex, path) {
			continue
		}
		if matchAnyRegexCached(rule.PathRegexExclude, path) {
			continue
		}
		if len(rule.UserAgentInclude) > 0 && !matchAnyIncludeFold(rule.UserAgentInclude, userAgent) {
			continue
		}
		var affinityValue string
		var usedSource operation_setting.ChannelAffinityKeySource
		for _, src := range rule.KeySources {
			affinityValue = extractChannelAffinityValue(c, src)
			if affinityValue != "" {
				usedSource = src
				break
			}
		}
		if affinityValue == "" {
			continue
		}
		if rule.ValueRegex != "" && !matchAnyRegexCached([]string{rule.ValueRegex}, affinityValue) {
			continue
		}

		ttlSeconds := rule.TTLSeconds
		if ttlSeconds <= 0 {
			ttlSeconds = setting.DefaultTTLSeconds
		}
		cacheKeySuffix := buildChannelAffinityCacheKeySuffix(*rule, modelName, usingGroup, affinityValue)
		cacheKeyFull := channelAffinityCacheNamespace + ":" + cacheKeySuffix
		setChannelAffinityContext(c, channelAffinityMeta{
			CacheKey:       cacheKeyFull,
			TTLSeconds:     ttlSeconds,
			RuleName:       rule.Name,
			SkipRetry:      rule.SkipRetryOnFailure,
			ParamTemplate:  cloneStringAnyMap(rule.ParamOverrideTemplate),
			KeySourceType:  strings.TrimSpace(usedSource.Type),
			KeySourceKey:   strings.TrimSpace(usedSource.Key),
			KeySourcePath:  strings.TrimSpace(usedSource.Path),
			KeyHint:        buildChannelAffinityKeyHint(affinityValue),
			KeyFingerprint: affinityFingerprint(affinityValue),
			UsingGroup:     usingGroup,
			ModelName:      modelName,
			RequestPath:    path,
		})

		cache := getChannelAffinityCache()
		channelID, found, err := cache.Get(cacheKeySuffix)
		if err != nil {
			common.SysError(fmt.Sprintf("channel affinity cache get failed: key=%s, err=%v", cacheKeyFull, err))
			return 0, false
		}
		if found {
			return channelID, true
		}
		return 0, false
	}
	return 0, false
}

func ShouldSkipRetryAfterChannelAffinityFailure(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, ok := c.Get(ginKeyChannelAffinitySkipRetry)
	if ok {
		b, ok := v.(bool)
		if ok {
			return b
		}
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return false
	}
	return meta.SkipRetry
}

func MarkChannelAffinityUsed(c *gin.Context, selectedGroup string, channelID int) {
	if c == nil || channelID <= 0 {
		return
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return
	}
	c.Set(ginKeyChannelAffinitySkipRetry, meta.SkipRetry)
	info := map[string]interface{}{
		"reason":         meta.RuleName,
		"rule_name":      meta.RuleName,
		"using_group":    meta.UsingGroup,
		"selected_group": selectedGroup,
		"model":          meta.ModelName,
		"request_path":   meta.RequestPath,
		"channel_id":     channelID,
		"key_source":     meta.KeySourceType,
		"key_key":        meta.KeySourceKey,
		"key_path":       meta.KeySourcePath,
		"key_hint":       meta.KeyHint,
		"key_fp":         meta.KeyFingerprint,
	}
	c.Set(ginKeyChannelAffinityLogInfo, info)
}

func AppendChannelAffinityAdminInfo(c *gin.Context, adminInfo map[string]interface{}) {
	if c == nil || adminInfo == nil {
		return
	}
	anyInfo, ok := c.Get(ginKeyChannelAffinityLogInfo)
	if !ok || anyInfo == nil {
		return
	}
	adminInfo["channel_affinity"] = anyInfo
}

func RecordChannelAffinity(c *gin.Context, channelID int) {
	if channelID <= 0 {
		return
	}
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil || !setting.Enabled {
		return
	}
	if setting.SwitchOnSuccess && c != nil {
		if successChannelID := c.GetInt("channel_id"); successChannelID > 0 {
			channelID = successChannelID
		}
	}
	cacheKey, ttlSeconds, ok := getChannelAffinityContext(c)
	if !ok {
		return
	}
	if ttlSeconds <= 0 {
		ttlSeconds = setting.DefaultTTLSeconds
	}
	if ttlSeconds <= 0 {
		ttlSeconds = 3600
	}
	cache := getChannelAffinityCache()

	// 从完整缓存键中提取 suffix（去掉 namespace 前缀），用于反向索引
	cacheKeySuffix := strings.TrimPrefix(cacheKey, channelAffinityCacheNamespace+":")

	// 检查是否覆盖已有条目（同一 cacheKey 映射到不同渠道）
	existingChannelID, found, _ := cache.Get(cacheKeySuffix)
	var oldChannelID int
	if found && existingChannelID != channelID {
		oldChannelID = existingChannelID
	}

	if err := cache.SetWithTTL(cacheKey, channelID, time.Duration(ttlSeconds)*time.Second); err != nil {
		common.SysError(fmt.Sprintf("channel affinity cache set failed: key=%s, err=%v", cacheKey, err))
		return
	}

	// 维护亲和性计数
	if cache.IsRedisOn() {
		// Redis 模式：维护反向索引
		recordChannelAffinityIndexRedis(cacheKeySuffix, oldChannelID, channelID)
	} else {
		// 内存模式：维护原子计数器
		if oldChannelID > 0 {
			decrementChannelAffinityCount(oldChannelID)
		}
		incrementChannelAffinityCount(channelID)
	}
}

// ---- 回探机制（priority probe） ----

// channelAffinityIgnorePriorityGapThreshold 亲和性渠道与当前分组最高可用渠道的
// 优先级差距达到该值时，本次请求确定性地无视亲和性、按优先级重新选择。
// 与概率回探不同，该规则不受 probe_enabled / probe_percent / 冷却窗口影响。
const channelAffinityIgnorePriorityGapThreshold int64 = 10

var (
	channelAffinityProbeCacheOnce sync.Once
	channelAffinityProbeCache     *cachex.HybridCache[int]

	// 供单元测试替换的依赖注入点
	getSortedChannelsForProbe = model.GetSortedChannelsByPriorityAndAffinity
	getUserAutoGroupsForProbe = GetUserAutoGroup
)

func getChannelAffinityProbeCache() *cachex.HybridCache[int] {
	channelAffinityProbeCacheOnce.Do(func() {
		setting := operation_setting.GetChannelAffinitySetting()
		capacity := 100_000
		if setting != nil && setting.MaxEntries > 0 {
			capacity = setting.MaxEntries
		}
		cooldownSeconds := 300
		if setting != nil && setting.ProbeCooldownSeconds > 0 {
			cooldownSeconds = setting.ProbeCooldownSeconds
		}

		channelAffinityProbeCache = cachex.NewHybridCache(cachex.HybridCacheConfig[int]{
			Namespace: cachex.Namespace(channelAffinityProbeNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.IntCodec{},
			Memory: func() *hot.HotCache[string, int] {
				return hot.NewHotCache[string, int](hot.LRU, capacity).
					WithTTL(time.Duration(cooldownSeconds) * time.Second).
					WithJanitor().
					Build()
			},
		})
	})
	return channelAffinityProbeCache
}

// ShouldProbeHigherPriorityChannel 判断本次请求是否应忽略已命中的亲和性渠道，
// 回探更高优先级的可用渠道。
//
// 背景：高优先级渠道偶发失败重试到低优先级渠道成功后，亲和性会把流量长期钉在
// 低优先级渠道。回探机制在存在更高优先级可用渠道时按概率忽略亲和性、重新按优先级
// 选择，成功后 RecordChannelAffinity 会将亲和性迁回高优先级渠道。
//
// 触发条件（全部满足）：
//  1. 亲和性与回探机制均已启用；
//  2. 命中的规则未开启 skip_retry_on_failure（严格钉住场景下回探失败无法回退，跳过）；
//  3. 当前分组（auto 时为各候选分组）中存在比亲和渠道优先级更高的可用渠道；
//  4. 按 probe_percent 概率命中；
//  5. 该亲和键不在回探冷却窗口内（命中后写入冷却标记，避免并发请求同一窗口内重复回探）。
func ShouldProbeHigherPriorityChannel(c *gin.Context, preferred *model.Channel, modelName, usingGroup, userGroup string) bool {
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil || !setting.Enabled || !setting.ProbeEnabled {
		return false
	}
	if c == nil || preferred == nil {
		return false
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok || meta.SkipRetry {
		return false
	}
	topPriority, ok := findTopAvailableChannelPriority(modelName, usingGroup, userGroup)
	if !ok || topPriority <= preferred.GetPriority() {
		return false
	}
	percent := setting.ProbePercent
	if percent <= 0 {
		return false
	}
	if percent < 100 && rand.Intn(100) >= percent {
		return false
	}
	if !markChannelAffinityProbeCooldown(c, setting.ProbeCooldownSeconds) {
		return false
	}
	markChannelAffinityProbed(c, meta, preferred.Id)
	return true
}

// ShouldIgnoreAffinityForPriorityGap 判断本次请求是否应因优先级差距过大而无视亲和性。
//
// 当当前分组（auto 时为所有候选分组）中未命中用户分组黑名单的最高可用渠道，
// 其优先级比亲和渠道高出 channelAffinityIgnorePriorityGapThreshold（>= 10）时
// 返回 true：调用方应放弃亲和渠道，改走正常优先级选择。
//
// 与 ShouldProbeHigherPriorityChannel 的概率回探相互独立：本规则是确定性的，
// 只要差距达标就生效，不依赖 probe_enabled、probe_percent 与冷却窗口。
// 探测成功后 RecordChannelAffinity 会把亲和性迁到新渠道，实现长期自愈。
func ShouldIgnoreAffinityForPriorityGap(preferred *model.Channel, modelName, usingGroup, userGroup string) bool {
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil || !setting.Enabled {
		return false
	}
	if preferred == nil {
		return false
	}
	topPriority, ok := findTopAvailableChannelPriority(modelName, usingGroup, userGroup)
	if !ok {
		return false
	}
	return topPriority-preferred.GetPriority() >= channelAffinityIgnorePriorityGapThreshold
}

// ClearChannelAffinitySkipRetryForRequest 显式解除本次请求的亲和性“失败不重试”锁定。
//
// 亲和性规则开启 skip_retry_on_failure 时，ShouldSkipRetryAfterChannelAffinityFailure
// 会回退到规则元数据并禁止换渠道重试。当调用方确定性地无视亲和性（例如优先级差距
// 达到阈值）时，应同步解除该锁定，让请求恢复普通重试语义，避免新渠道单次失败即中断。
func ClearChannelAffinitySkipRetryForRequest(c *gin.Context) {
	if c == nil {
		return
	}
	c.Set(ginKeyChannelAffinitySkipRetry, false)
}

// findTopAvailableChannelPriority 返回当前分组（auto 时为所有候选分组）中
// 未被用户分组黑名单过滤的最高渠道优先级。无任何可用渠道时返回 false。
func findTopAvailableChannelPriority(modelName, usingGroup, userGroup string) (int64, bool) {
	if usingGroup == "auto" {
		var top int64
		found := false
		for _, g := range getUserAutoGroupsForProbe(userGroup) {
			priority, ok := topPriorityInGroup(g, modelName, userGroup)
			if ok && (!found || priority > top) {
				top = priority
				found = true
			}
		}
		return top, found
	}
	return topPriorityInGroup(usingGroup, modelName, userGroup)
}

// topPriorityInGroup 返回指定分组下当前模型最高优先级的可用渠道优先级。
// 渠道列表已按优先级降序排序，取第一个未被黑名单过滤的渠道即可。
func topPriorityInGroup(group, modelName, userGroup string) (int64, bool) {
	channels := getSortedChannelsForProbe(group, modelName, nil, nil)
	for _, ch := range channels {
		if ch == nil || ch.IsUserGroupBlacklisted(userGroup) {
			continue
		}
		return ch.GetPriority(), true
	}
	return 0, false
}

// markChannelAffinityProbeCooldown 写入回探冷却标记。
// 已在冷却窗口内返回 false；写入失败时仍允许回探（回探本身无副作用）。
func markChannelAffinityProbeCooldown(c *gin.Context, cooldownSeconds int) bool {
	cacheKey, _, ok := getChannelAffinityContext(c)
	if !ok || cacheKey == "" {
		return false
	}
	if cooldownSeconds <= 0 {
		cooldownSeconds = 300
	}
	cache := getChannelAffinityProbeCache()
	if _, found, err := cache.Get(cacheKey); err == nil && found {
		return false
	}
	if err := cache.SetWithTTL(cacheKey, 1, time.Duration(cooldownSeconds)*time.Second); err != nil {
		common.SysError(fmt.Sprintf("channel affinity probe cooldown set failed: key=%s, err=%v", cacheKey, err))
	}
	return true
}

// markChannelAffinityProbed 将回探事件写入管理日志信息，便于在使用日志中观测回探行为。
func markChannelAffinityProbed(c *gin.Context, meta channelAffinityMeta, preferredChannelID int) {
	c.Set(ginKeyChannelAffinityLogInfo, map[string]interface{}{
		"reason":       "probe_higher_priority",
		"probe":        true,
		"rule_name":    meta.RuleName,
		"using_group":  meta.UsingGroup,
		"model":        meta.ModelName,
		"request_path": meta.RequestPath,
		"channel_id":   preferredChannelID,
		"key_hint":     meta.KeyHint,
		"key_fp":       meta.KeyFingerprint,
	})
}

type ChannelAffinityUsageCacheStats struct {
	RuleName            string `json:"rule_name"`
	UsingGroup          string `json:"using_group"`
	KeyFingerprint      string `json:"key_fp"`
	CachedTokenRateMode string `json:"cached_token_rate_mode"`

	Hit           int64 `json:"hit"`
	Total         int64 `json:"total"`
	WindowSeconds int64 `json:"window_seconds"`

	PromptTokens         int64 `json:"prompt_tokens"`
	CompletionTokens     int64 `json:"completion_tokens"`
	TotalTokens          int64 `json:"total_tokens"`
	CachedTokens         int64 `json:"cached_tokens"`
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"`
	LastSeenAt           int64 `json:"last_seen_at"`
}

type ChannelAffinityUsageCacheCounters struct {
	CachedTokenRateMode string `json:"cached_token_rate_mode"`

	Hit           int64 `json:"hit"`
	Total         int64 `json:"total"`
	WindowSeconds int64 `json:"window_seconds"`

	PromptTokens         int64 `json:"prompt_tokens"`
	CompletionTokens     int64 `json:"completion_tokens"`
	TotalTokens          int64 `json:"total_tokens"`
	CachedTokens         int64 `json:"cached_tokens"`
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"`
	LastSeenAt           int64 `json:"last_seen_at"`
}

var channelAffinityUsageCacheStatsLocks [64]sync.Mutex

// ObserveChannelAffinityUsageCacheByRelayFormat records usage cache stats with a stable rate mode derived from relay format.
func ObserveChannelAffinityUsageCacheByRelayFormat(c *gin.Context, usage *dto.Usage, relayFormat types.RelayFormat) {
	ObserveChannelAffinityUsageCacheFromContext(c, usage, cachedTokenRateModeByRelayFormat(relayFormat))
}

func ObserveChannelAffinityUsageCacheFromContext(c *gin.Context, usage *dto.Usage, cachedTokenRateMode string) {
	statsCtx, ok := GetChannelAffinityStatsContext(c)
	if !ok {
		return
	}
	observeChannelAffinityUsageCache(statsCtx, usage, cachedTokenRateMode)
}

func GetChannelAffinityUsageCacheStats(ruleName, usingGroup, keyFp string) ChannelAffinityUsageCacheStats {
	ruleName = strings.TrimSpace(ruleName)
	usingGroup = strings.TrimSpace(usingGroup)
	keyFp = strings.TrimSpace(keyFp)

	entryKey := channelAffinityUsageCacheEntryKey(ruleName, usingGroup, keyFp)
	if entryKey == "" {
		return ChannelAffinityUsageCacheStats{
			RuleName:       ruleName,
			UsingGroup:     usingGroup,
			KeyFingerprint: keyFp,
		}
	}

	cache := getChannelAffinityUsageCacheStatsCache()
	v, found, err := cache.Get(entryKey)
	if err != nil || !found {
		return ChannelAffinityUsageCacheStats{
			RuleName:       ruleName,
			UsingGroup:     usingGroup,
			KeyFingerprint: keyFp,
		}
	}
	return ChannelAffinityUsageCacheStats{
		CachedTokenRateMode:  v.CachedTokenRateMode,
		RuleName:             ruleName,
		UsingGroup:           usingGroup,
		KeyFingerprint:       keyFp,
		Hit:                  v.Hit,
		Total:                v.Total,
		WindowSeconds:        v.WindowSeconds,
		PromptTokens:         v.PromptTokens,
		CompletionTokens:     v.CompletionTokens,
		TotalTokens:          v.TotalTokens,
		CachedTokens:         v.CachedTokens,
		PromptCacheHitTokens: v.PromptCacheHitTokens,
		LastSeenAt:           v.LastSeenAt,
	}
}

func observeChannelAffinityUsageCache(statsCtx ChannelAffinityStatsContext, usage *dto.Usage, cachedTokenRateMode string) {
	entryKey := channelAffinityUsageCacheEntryKey(statsCtx.RuleName, statsCtx.UsingGroup, statsCtx.KeyFingerprint)
	if entryKey == "" {
		return
	}

	windowSeconds := statsCtx.TTLSeconds
	if windowSeconds <= 0 {
		return
	}

	cache := getChannelAffinityUsageCacheStatsCache()
	ttl := time.Duration(windowSeconds) * time.Second

	lock := channelAffinityUsageCacheStatsLock(entryKey)
	lock.Lock()
	defer lock.Unlock()

	prev, found, err := cache.Get(entryKey)
	if err != nil {
		return
	}
	next := prev
	if !found {
		next = ChannelAffinityUsageCacheCounters{}
	}
	currentMode := normalizeCachedTokenRateMode(cachedTokenRateMode)
	if currentMode != "" {
		if next.CachedTokenRateMode == "" {
			next.CachedTokenRateMode = currentMode
		} else if next.CachedTokenRateMode != currentMode && next.CachedTokenRateMode != cacheTokenRateModeMixed {
			next.CachedTokenRateMode = cacheTokenRateModeMixed
		}
	}
	next.Total++
	hit, cachedTokens, promptCacheHitTokens := usageCacheSignals(usage)
	if hit {
		next.Hit++
	}
	next.WindowSeconds = windowSeconds
	next.LastSeenAt = time.Now().Unix()
	next.CachedTokens += cachedTokens
	next.PromptCacheHitTokens += promptCacheHitTokens
	next.PromptTokens += int64(usagePromptTokens(usage))
	next.CompletionTokens += int64(usageCompletionTokens(usage))
	next.TotalTokens += int64(usageTotalTokens(usage))
	_ = cache.SetWithTTL(entryKey, next, ttl)
}

func normalizeCachedTokenRateMode(mode string) string {
	switch mode {
	case cacheTokenRateModeCachedOverPrompt:
		return cacheTokenRateModeCachedOverPrompt
	case cacheTokenRateModeCachedOverPromptPlusCached:
		return cacheTokenRateModeCachedOverPromptPlusCached
	case cacheTokenRateModeMixed:
		return cacheTokenRateModeMixed
	default:
		return ""
	}
}

func cachedTokenRateModeByRelayFormat(relayFormat types.RelayFormat) string {
	switch relayFormat {
	case types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		return cacheTokenRateModeCachedOverPrompt
	case types.RelayFormatClaude:
		return cacheTokenRateModeCachedOverPromptPlusCached
	default:
		return ""
	}
}

func channelAffinityUsageCacheEntryKey(ruleName, usingGroup, keyFp string) string {
	ruleName = strings.TrimSpace(ruleName)
	usingGroup = strings.TrimSpace(usingGroup)
	keyFp = strings.TrimSpace(keyFp)
	if ruleName == "" || keyFp == "" {
		return ""
	}
	return ruleName + "\n" + usingGroup + "\n" + keyFp
}

func usageCacheSignals(usage *dto.Usage) (hit bool, cachedTokens int64, promptCacheHitTokens int64) {
	if usage == nil {
		return false, 0, 0
	}

	cached := int64(0)
	if usage.PromptTokensDetails.CachedTokens > 0 {
		cached = int64(usage.PromptTokensDetails.CachedTokens)
	} else if usage.InputTokensDetails != nil && usage.InputTokensDetails.CachedTokens > 0 {
		cached = int64(usage.InputTokensDetails.CachedTokens)
	}
	pcht := int64(0)
	if usage.PromptCacheHitTokens > 0 {
		pcht = int64(usage.PromptCacheHitTokens)
	}
	return cached > 0 || pcht > 0, cached, pcht
}

func usagePromptTokens(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.PromptTokens > 0 {
		return usage.PromptTokens
	}
	return usage.InputTokens
}

func usageCompletionTokens(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.CompletionTokens > 0 {
		return usage.CompletionTokens
	}
	return usage.OutputTokens
}

func usageTotalTokens(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.TotalTokens > 0 {
		return usage.TotalTokens
	}
	pt := usagePromptTokens(usage)
	ct := usageCompletionTokens(usage)
	if pt > 0 || ct > 0 {
		return pt + ct
	}
	return 0
}

func getChannelAffinityUsageCacheStatsCache() *cachex.HybridCache[ChannelAffinityUsageCacheCounters] {
	channelAffinityUsageCacheStatsOnce.Do(func() {
		setting := operation_setting.GetChannelAffinitySetting()
		capacity := 100_000
		defaultTTLSeconds := 3600
		if setting != nil {
			if setting.MaxEntries > 0 {
				capacity = setting.MaxEntries
			}
			if setting.DefaultTTLSeconds > 0 {
				defaultTTLSeconds = setting.DefaultTTLSeconds
			}
		}

		channelAffinityUsageCacheStatsCache = cachex.NewHybridCache(cachex.HybridCacheConfig[ChannelAffinityUsageCacheCounters]{
			Namespace: cachex.Namespace(channelAffinityUsageCacheStatsNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[ChannelAffinityUsageCacheCounters]{},
			Memory: func() *hot.HotCache[string, ChannelAffinityUsageCacheCounters] {
				return hot.NewHotCache[string, ChannelAffinityUsageCacheCounters](hot.LRU, capacity).
					WithTTL(time.Duration(defaultTTLSeconds) * time.Second).
					WithJanitor().
					Build()
			},
		})
	})
	return channelAffinityUsageCacheStatsCache
}

func channelAffinityUsageCacheStatsLock(key string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	idx := h.Sum32() % uint32(len(channelAffinityUsageCacheStatsLocks))
	return &channelAffinityUsageCacheStatsLocks[idx]
}
