package perfmetrics

import (
	"context"
	"fmt"
	"maps"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
)

var (
	hotBuckets      sync.Map
	hotBucketsMu    sync.RWMutex
	flushMu         sync.Mutex
	recordPurgeMu   sync.RWMutex
	purgeTokenCache sync.Map // model name -> purgeToken
)

// seriesSchema is a stable client cache/schema marker. Do not change it when
// hiding fields or making response-only privacy hardening changes.
const (
	seriesSchema              = "dbcd0a3c01b55203"
	maxPurgeTokenQueryRetries = 3
)

func Init() {
	go flushLoop()
}

func RecordRelaySample(info *relaycommon.RelayInfo, success bool, outputTokens int64) {
	if info == nil {
		return
	}
	now := time.Now()
	hasTtft := info.IsStream && info.HasSendResponse()
	ttftMs := int64(0)
	if hasTtft {
		ttftMs = info.FirstResponseTime.Sub(info.StartTime).Milliseconds()
	}
	latencyMs := now.Sub(info.StartTime).Milliseconds()
	generationMs := latencyMs
	if hasTtft {
		generationMs = now.Sub(info.FirstResponseTime).Milliseconds()
	}
	if generationMs <= 0 {
		generationMs = latencyMs
	}
	Record(Sample{
		Model:        info.OriginModelName,
		Group:        info.UsingGroup,
		LatencyMs:    latencyMs,
		TtftMs:       ttftMs,
		HasTtft:      hasTtft,
		Success:      success,
		OutputTokens: outputTokens,
		GenerationMs: generationMs,
	})
}

func purgeTokenForModel(snapshot model.PerfMetricPurgeSnapshot, modelName string) purgeToken {
	return purgeToken{Global: snapshot.Global, Model: snapshot.Models[modelName]}
}

func maxPurgeToken(a, b purgeToken) purgeToken {
	if b.Global > a.Global {
		a.Global = b.Global
	}
	if b.Model > a.Model {
		a.Model = b.Model
	}
	return a
}

func stalePurgeToken(bucketToken, current purgeToken) bool {
	return bucketToken.Global < current.Global || bucketToken.Model < current.Model
}

func removeStaleHotBuckets(modelName string, snapshot model.PerfMetricPurgeSnapshot) {
	hotBucketsMu.Lock()
	defer hotBucketsMu.Unlock()
	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if modelName != "" && k.model != modelName {
			return true
		}
		bucket := value.(*atomicBucket)
		if stalePurgeToken(bucket.purgeToken, purgeTokenForModel(snapshot, k.model)) {
			hotBuckets.Delete(key)
		}
		return true
	})
}

// notePurgeToken records a freshly observed purge token (from a database
// read or a local purge) and drops hot buckets whose tokens it supersedes.
// When force is set the observation is always merged and stale buckets are
// removed even if the token is unchanged; otherwise a newer cached token wins.
// The effective merged token is returned so callers cannot insert older data.
func notePurgeToken(modelName string, token purgeToken, force bool) purgeToken {
	if cached, ok := purgeTokenCache.Load(modelName); ok {
		cachedToken := cached.(purgeToken)
		merged := maxPurgeToken(cachedToken, token)
		if merged != token && !force {
			token = cachedToken
		} else {
			token = merged
		}
	}
	snapshot := model.PerfMetricPurgeSnapshot{
		Global: token.Global,
		Models: map[string]uint64{modelName: token.Model},
	}
	removeStaleHotBuckets(modelName, snapshot)
	purgeTokenCache.Store(modelName, token)
	return token
}

func notePurgeSnapshot(snapshot model.PerfMetricPurgeSnapshot) {
	removeStaleHotBuckets("", snapshot)
	purgeTokenCache.Range(func(key, value any) bool {
		modelName := key.(string)
		token := maxPurgeToken(value.(purgeToken), purgeTokenForModel(snapshot, modelName))
		purgeTokenCache.Store(modelName, token)
		return true
	})
}

func addHotBucketSample(key bucketKey, token purgeToken, sample Sample) {
	hotBucketsMu.RLock()
	actual, _ := hotBuckets.LoadOrStore(key, &atomicBucket{purgeToken: token})
	bucket := actual.(*atomicBucket)
	if bucket.purgeToken == token {
		bucket.add(sample)
		hotBucketsMu.RUnlock()
		return
	}
	hotBucketsMu.RUnlock()

	hotBucketsMu.Lock()
	defer hotBucketsMu.Unlock()
	actual, _ = hotBuckets.LoadOrStore(key, &atomicBucket{purgeToken: token})
	bucket = actual.(*atomicBucket)
	if bucket.purgeToken != token {
		// Replace only a strictly older bucket. If the existing bucket is
		// newer, this sample belongs to an older purge generation and must
		// not be mixed into post-purge statistics.
		if stalePurgeToken(bucket.purgeToken, token) && !stalePurgeToken(token, bucket.purgeToken) {
			bucket = &atomicBucket{purgeToken: token}
			hotBuckets.Store(key, bucket)
		} else {
			return
		}
	}
	bucket.add(sample)
}

func Record(sample Sample) {
	setting := perf_metrics_setting.GetSetting()
	if !setting.Enabled || sample.Model == "" {
		return
	}
	if sample.Group == "" {
		sample.Group = "default"
	}
	if sample.LatencyMs < 0 {
		sample.LatencyMs = 0
	}

	recordPurgeMu.RLock()
	token := purgeToken{}
	if cached, ok := purgeTokenCache.Load(sample.Model); ok {
		token = cached.(purgeToken)
	}
	if current, err := model.GetPerfMetricPurgeToken(sample.Model); err == nil {
		token = current
		if cached, ok := purgeTokenCache.Load(sample.Model); !ok || cached.(purgeToken) != current {
			token = notePurgeToken(sample.Model, current, false)
		}
	}

	key := bucketKey{
		model:    sample.Model,
		group:    sample.Group,
		bucketTs: bucketStart(time.Now().Unix()),
	}
	addHotBucketSample(key, token, sample)
	recordPurgeMu.RUnlock()
	recordRedis(key, sample)
}

func Query(params QueryParams) (QueryResult, error) {
	if params.Hours <= 0 {
		params.Hours = 24
	}
	if params.Hours > 24*30 {
		params.Hours = 24 * 30
	}
	endTs := time.Now().Unix()
	startTs := endTs - int64(params.Hours)*3600

	var rows []model.PerfMetric
	var queryToken purgeToken
	for attempt := 0; ; attempt++ {
		before, err := model.GetPerfMetricPurgeToken(params.Model)
		if err != nil {
			return QueryResult{}, err
		}
		rows, err = model.GetPerfMetrics(params.Model, params.Group, startTs, endTs)
		if err != nil {
			return QueryResult{}, err
		}
		after, err := model.GetPerfMetricPurgeToken(params.Model)
		if err != nil {
			return QueryResult{}, err
		}
		if before != after {
			if attempt >= maxPurgeTokenQueryRetries-1 {
				return QueryResult{}, fmt.Errorf("performance metrics purge generation changed repeatedly; please retry")
			}
			continue
		}
		queryToken = after
		notePurgeToken(params.Model, after, true)
		break
	}

	merged := map[bucketKey]counters{}
	for _, row := range rows {
		mergeCounters(merged, bucketKey{
			model:    row.ModelName,
			group:    row.Group,
			bucketTs: row.BucketTs,
		}, counters{
			requestCount:   row.RequestCount,
			successCount:   row.SuccessCount,
			totalLatencyMs: row.TotalLatencyMs,
			ttftSumMs:      row.TtftSumMs,
			ttftCount:      row.TtftCount,
			outputTokens:   row.OutputTokens,
			generationMs:   row.GenerationMs,
		})
	}

	hotBucketsMu.RLock()
	defer hotBucketsMu.RUnlock()
	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if k.model != params.Model || k.bucketTs < startTs || k.bucketTs > endTs {
			return true
		}
		if params.Group != "" && k.group != params.Group {
			return true
		}
		bucket := value.(*atomicBucket)
		if stalePurgeToken(bucket.purgeToken, queryToken) {
			return true
		}
		mergeCounters(merged, k, bucket.snapshot())
		return true
	})

	return buildQueryResult(params.Model, merged, startTs, endTs, int64(perf_metrics_setting.GetMinSamples())), nil
}

func QuerySummaryAll(hours int, groups []string) (SummaryAllResult, error) {
	if hours <= 0 {
		hours = 24
	}
	if hours > 24*30 {
		hours = 24 * 30
	}
	endTs := time.Now().Unix()
	startTs := endTs - int64(hours)*3600
	allowedGroups := allowedGroupSet(groups)

	var rows []model.PerfMetricSummary
	var querySnapshot model.PerfMetricPurgeSnapshot
	for attempt := 0; ; attempt++ {
		before, err := model.GetPerfMetricPurgeSnapshot()
		if err != nil {
			return SummaryAllResult{}, err
		}
		rows, err = model.GetPerfMetricsSummaryAll(startTs, endTs, groups)
		if err != nil {
			return SummaryAllResult{}, err
		}
		after, err := model.GetPerfMetricPurgeSnapshot()
		if err != nil {
			return SummaryAllResult{}, err
		}
		if before.Global != after.Global || !maps.Equal(before.Models, after.Models) {
			if attempt >= maxPurgeTokenQueryRetries-1 {
				return SummaryAllResult{}, fmt.Errorf("performance metrics purge generation changed repeatedly; please retry")
			}
			continue
		}
		querySnapshot = after
		notePurgeSnapshot(after)
		break
	}

	modelBuckets := map[string]map[int64]counters{}
	for _, row := range rows {
		buckets := modelBuckets[row.ModelName]
		if buckets == nil {
			buckets = map[int64]counters{}
			modelBuckets[row.ModelName] = buckets
		}
		buckets[row.BucketTs] = counters{
			requestCount:   row.RequestCount,
			successCount:   row.SuccessCount,
			totalLatencyMs: row.TotalLatencyMs,
			outputTokens:   row.OutputTokens,
			generationMs:   row.GenerationMs,
		}
	}

	hotBucketsMu.RLock()
	defer hotBucketsMu.RUnlock()
	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if k.bucketTs < startTs || k.bucketTs > endTs {
			return true
		}
		if allowedGroups != nil {
			if _, ok := allowedGroups[k.group]; !ok {
				return true
			}
		}
		bucket := value.(*atomicBucket)
		if stalePurgeToken(bucket.purgeToken, purgeTokenForModel(querySnapshot, k.model)) {
			return true
		}
		snap := bucket.snapshot()
		if snap.requestCount == 0 {
			return true
		}
		buckets := modelBuckets[k.model]
		if buckets == nil {
			buckets = map[int64]counters{}
			modelBuckets[k.model] = buckets
		}
		cur := buckets[k.bucketTs]
		cur.requestCount += snap.requestCount
		cur.successCount += snap.successCount
		cur.totalLatencyMs += snap.totalLatencyMs
		cur.outputTokens += snap.outputTokens
		cur.generationMs += snap.generationMs
		buckets[k.bucketTs] = cur
		return true
	})

	minSamples := int64(perf_metrics_setting.GetMinSamples())
	models := make([]ModelSummary, 0, len(modelBuckets))
	for name, buckets := range modelBuckets {
		cutoff, reached := dynamicCutoff(buckets, minSamples)
		total := counters{}
		for ts, value := range buckets {
			if ts < cutoff {
				continue
			}
			total.requestCount += value.requestCount
			total.successCount += value.successCount
			total.totalLatencyMs += value.totalLatencyMs
			total.outputTokens += value.outputTokens
			total.generationMs += value.generationMs
		}
		if total.requestCount == 0 {
			continue
		}
		avgLatency := total.totalLatencyMs / total.requestCount
		successRate := float64(total.successCount) / float64(total.requestCount) * 100
		avgTps := 0.0
		if total.generationMs > 0 {
			avgTps = float64(total.outputTokens) / (float64(total.generationMs) / 1000.0)
		}
		models = append(models, ModelSummary{
			ModelName:     name,
			AvgLatencyMs:  avgLatency,
			SuccessRate:   math.Round(successRate*100) / 100,
			AvgTps:        math.Round(avgTps*100) / 100,
			RequestCount:  total.requestCount,
			WindowSeconds: effectiveWindowSeconds(startTs, endTs, cutoff, reached),
		})
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].RequestCount > models[j].RequestCount
	})

	return SummaryAllResult{Models: models}, nil
}

func allowedGroupSet(groups []string) map[string]struct{} {
	if groups == nil {
		return nil
	}
	allowed := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		allowed[group] = struct{}{}
	}
	return allowed
}

// PurgeMetrics clears persisted perf metric rows and the matching in-memory
// hot buckets for the given model (or every model when all is true), so
// rolling averages restart from zero. Returns the number of deleted DB rows.
//
// Redis bucket hashes are intentionally left alone: queries never read them
// and the keys expire within an hour. The shared database purge token makes
// stale hot buckets on every other node ineligible for queries and flushes.
func PurgeMetrics(modelName string, all bool) (int64, error) {
	flushMu.Lock()
	defer flushMu.Unlock()
	recordPurgeMu.Lock()
	defer recordPurgeMu.Unlock()
	hotBucketsMu.Lock()
	defer hotBucketsMu.Unlock()

	deleted, token, err := model.PurgePerfMetrics(modelName, all)
	if err != nil {
		return 0, err
	}
	if all {
		purgeTokenCache.Range(func(key, _ any) bool {
			purgeTokenCache.Delete(key)
			return true
		})
	} else {
		purgeTokenCache.Store(modelName, token)
	}

	hotBuckets.Range(func(key, _ any) bool {
		k := key.(bucketKey)
		if all || k.model == modelName {
			hotBuckets.Delete(key)
		}
		return true
	})
	return deleted, nil
}

func bucketStart(ts int64) int64 {
	bucketSeconds := perf_metrics_setting.GetBucketSeconds()
	if bucketSeconds <= 0 {
		bucketSeconds = 3600
	}
	return ts - (ts % bucketSeconds)
}

func mergeCounters(merged map[bucketKey]counters, key bucketKey, value counters) {
	if value.requestCount == 0 {
		return
	}
	current := merged[key]
	current.requestCount += value.requestCount
	current.successCount += value.successCount
	current.totalLatencyMs += value.totalLatencyMs
	current.ttftSumMs += value.ttftSumMs
	current.ttftCount += value.ttftCount
	current.outputTokens += value.outputTokens
	current.generationMs += value.generationMs
	merged[key] = current
}

// dynamicCutoff walks buckets newest-first and returns the oldest bucket ts
// to include so the cumulative request count reaches minSamples, plus whether
// the threshold was reached. When the window never accumulates that many
// samples, or minSamples <= 0 (dynamic window disabled), the oldest bucket ts
// is returned with false so callers report the full window. Returns (0, false)
// for an empty bucket set.
func dynamicCutoff(buckets map[int64]counters, minSamples int64) (int64, bool) {
	if len(buckets) == 0 {
		return 0, false
	}
	timestamps := make([]int64, 0, len(buckets))
	for ts := range buckets {
		timestamps = append(timestamps, ts)
	}
	sort.Slice(timestamps, func(i, j int) bool {
		return timestamps[i] > timestamps[j]
	})
	cutoff := timestamps[len(timestamps)-1]
	if minSamples <= 0 {
		return cutoff, false
	}
	var seen int64
	for _, ts := range timestamps {
		seen += buckets[ts].requestCount
		cutoff = ts
		if seen >= minSamples {
			return cutoff, true
		}
	}
	return cutoff, false
}

func effectiveWindowSeconds(startTs, endTs, cutoff int64, reached bool) int64 {
	if reached {
		if window := endTs - cutoff; window > 0 {
			return window
		}
		return 1
	}
	return endTs - startTs
}

func buildQueryResult(modelName string, merged map[bucketKey]counters, startTs, endTs int64, minSamples int64) QueryResult {
	groupBuckets := map[string]map[int64]counters{}
	for key, value := range merged {
		if value.requestCount == 0 {
			continue
		}
		if _, ok := groupBuckets[key.group]; !ok {
			groupBuckets[key.group] = map[int64]counters{}
		}
		groupBuckets[key.group][key.bucketTs] = value
	}

	groups := make([]string, 0, len(groupBuckets))
	for group := range groupBuckets {
		groups = append(groups, group)
	}
	sort.Strings(groups)

	results := make([]GroupResult, 0, len(groups))
	for _, group := range groups {
		buckets := groupBuckets[group]
		timestamps := make([]int64, 0, len(buckets))
		for ts := range buckets {
			timestamps = append(timestamps, ts)
		}
		sort.Slice(timestamps, func(i, j int) bool {
			return timestamps[i] < timestamps[j]
		})

		cutoff, reached := dynamicCutoff(buckets, minSamples)
		total := counters{}
		series := make([]BucketPoint, 0, len(timestamps))
		for _, ts := range timestamps {
			value := buckets[ts]
			// Averages follow the dynamic window; the series keeps the full
			// window so trend charts still show history with their time axis.
			if ts >= cutoff {
				total.requestCount += value.requestCount
				total.successCount += value.successCount
				total.totalLatencyMs += value.totalLatencyMs
				total.ttftSumMs += value.ttftSumMs
				total.ttftCount += value.ttftCount
				total.outputTokens += value.outputTokens
				total.generationMs += value.generationMs
			}
			series = append(series, bucketPoint(ts, value))
		}

		results = append(results, GroupResult{
			Group:         group,
			AvgTtftMs:     avg(total.ttftSumMs, total.ttftCount),
			AvgLatencyMs:  avg(total.totalLatencyMs, total.requestCount),
			SuccessRate:   successRate(total),
			AvgTps:        avgTps(total),
			RequestCount:  total.requestCount,
			WindowSeconds: effectiveWindowSeconds(startTs, endTs, cutoff, reached),
			Series:        series,
		})
	}

	return QueryResult{
		ModelName:    modelName,
		SeriesSchema: seriesSchema,
		Groups:       results,
	}
}

func bucketPoint(ts int64, value counters) BucketPoint {
	return BucketPoint{
		Ts:           ts,
		AvgTtftMs:    avg(value.ttftSumMs, value.ttftCount),
		AvgLatencyMs: avg(value.totalLatencyMs, value.requestCount),
		SuccessRate:  successRate(value),
		AvgTps:       avgTps(value),
	}
}

func avg(sum int64, count int64) int64 {
	if count <= 0 {
		return 0
	}
	return sum / count
}

func successRate(value counters) float64 {
	if value.requestCount <= 0 {
		return 0
	}
	return float64(value.successCount) / float64(value.requestCount) * 100
}

func avgTps(value counters) float64 {
	if value.outputTokens <= 0 || value.generationMs <= 0 {
		return 0
	}
	return float64(value.outputTokens) / (float64(value.generationMs) / 1000)
}

func recordRedis(key bucketKey, sample Sample) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	redisKey := redisBucketKey(key)
	pipe := common.RDB.TxPipeline()
	pipe.HIncrBy(ctx, redisKey, "req", 1)
	if sample.Success {
		pipe.HIncrBy(ctx, redisKey, "ok", 1)
	}
	if sample.LatencyMs > 0 {
		pipe.HIncrBy(ctx, redisKey, "lat", sample.LatencyMs)
	}
	if sample.HasTtft && sample.TtftMs >= 0 {
		pipe.HIncrBy(ctx, redisKey, "ttft", sample.TtftMs)
		pipe.HIncrBy(ctx, redisKey, "ttft_n", 1)
	}
	if sample.OutputTokens > 0 && sample.GenerationMs > 0 {
		pipe.HIncrBy(ctx, redisKey, "out", sample.OutputTokens)
		pipe.HIncrBy(ctx, redisKey, "gen_ms", sample.GenerationMs)
	}
	pipe.Expire(ctx, redisKey, time.Hour)
	_, _ = pipe.Exec(ctx)
}

func mergeRedisActiveBuckets(merged map[bucketKey]counters, params QueryParams, startTs int64, endTs int64) {
	if !common.RedisEnabled || common.RDB == nil || params.Model == "" || params.Group == "" {
		return
	}
	active := bucketStart(time.Now().Unix())
	if active < startTs || active > endTs {
		return
	}
	key := bucketKey{model: params.Model, group: params.Group, bucketTs: active}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	values, err := common.RDB.HGetAll(ctx, redisBucketKey(key)).Result()
	if err != nil || len(values) == 0 {
		return
	}
	mergeCounters(merged, key, redisCounters(values))
}

func redisBucketKey(key bucketKey) string {
	return fmt.Sprintf("perf:%s:%s:%d", key.model, key.group, key.bucketTs)
}
