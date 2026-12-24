package perfmetrics

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupPurgeTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:perf_metrics_purge_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	require.NoError(t, db.AutoMigrate(&model.PerfMetric{}, &model.PerfMetricPurgeState{}))

	originalDB := model.DB
	originalSQLite := common.UsingSQLite
	originalRedis := common.RedisEnabled
	model.DB = db
	common.UsingSQLite = true
	common.RedisEnabled = false
	hotBuckets = sync.Map{}
	purgeTokenCache = sync.Map{}
	t.Cleanup(func() {
		model.DB = originalDB
		common.UsingSQLite = originalSQLite
		common.RedisEnabled = originalRedis
		hotBuckets = sync.Map{}
		purgeTokenCache = sync.Map{}
		_ = sqlDB.Close()
	})
	return db
}

func storePurgeTestBucket(key bucketKey) *atomicBucket {
	bucket := &atomicBucket{}
	bucket.add(Sample{Model: key.model, Group: key.group, LatencyMs: 100, Success: true})
	hotBuckets.Store(key, bucket)
	return bucket
}

func TestPurgeMetricsDeletesDatabaseAndHotBuckets(t *testing.T) {
	db := setupPurgeTestDB(t)
	targetKey := bucketKey{model: "target", group: "default", bucketTs: 100}
	otherKey := bucketKey{model: "other", group: "default", bucketTs: 100}
	storePurgeTestBucket(targetKey)
	storePurgeTestBucket(otherKey)
	require.NoError(t, db.Create(&model.PerfMetric{
		ModelName: targetKey.model, Group: targetKey.group, BucketTs: targetKey.bucketTs, RequestCount: 1,
	}).Error)
	require.NoError(t, db.Create(&model.PerfMetric{
		ModelName: otherKey.model, Group: otherKey.group, BucketTs: otherKey.bucketTs, RequestCount: 1,
	}).Error)

	deleted, err := PurgeMetrics(targetKey.model, false)
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)
	_, ok := hotBuckets.Load(targetKey)
	require.False(t, ok)
	_, ok = hotBuckets.Load(otherKey)
	require.True(t, ok)

	deleted, err = PurgeMetrics("", true)
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)
	_, ok = hotBuckets.Load(otherKey)
	require.False(t, ok)
	var count int64
	require.NoError(t, db.Model(&model.PerfMetric{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestPurgeMetricsPreservesHotBucketsOnDatabaseFailure(t *testing.T) {
	db := setupPurgeTestDB(t)
	key := bucketKey{model: "target", group: "default", bucketTs: 100}
	bucket := storePurgeTestBucket(key)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	deleted, err := PurgeMetrics(key.model, false)
	require.Error(t, err)
	require.Zero(t, deleted)
	value, ok := hotBuckets.Load(key)
	require.True(t, ok)
	require.Equal(t, bucket, value)
	require.Equal(t, int64(1), value.(*atomicBucket).snapshot().requestCount)
}

func TestPurgeMetricsWaitsForInFlightFlush(t *testing.T) {
	db := setupPurgeTestDB(t)
	key := bucketKey{
		model:    "target",
		group:    "default",
		bucketTs: bucketStart(time.Now().Unix()) - 1,
	}
	storePurgeTestBucket(key)

	flushStarted := make(chan struct{})
	releaseFlush := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFlush) }) }
	defer release()
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(
		"test:block_perf_metric_flush",
		func(tx *gorm.DB) {
			if tx.Statement.Table != "perf_metrics" {
				return
			}
			close(flushStarted)
			<-releaseFlush
		},
	))

	flushDone := make(chan struct{})
	go func() {
		flushCompletedBuckets()
		close(flushDone)
	}()
	select {
	case <-flushStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("flush did not reach the database callback")
	}

	purgeDone := make(chan error, 1)
	go func() {
		_, err := PurgeMetrics(key.model, false)
		purgeDone <- err
	}()
	purgeFinishedEarly := false
	select {
	case err := <-purgeDone:
		purgeFinishedEarly = true
		require.NoError(t, err)
	case <-time.After(50 * time.Millisecond):
	}
	release()

	select {
	case <-flushDone:
	case <-time.After(2 * time.Second):
		t.Fatal("flush did not finish")
	}
	if !purgeFinishedEarly {
		select {
		case err := <-purgeDone:
			require.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("purge did not finish")
		}
	}
	require.False(t, purgeFinishedEarly, "purge must wait for the in-flight flush")

	var count int64
	require.NoError(t, db.Model(&model.PerfMetric{}).Count(&count).Error)
	require.Zero(t, count, "a flushed pre-purge bucket must not be resurrected")
}

func TestPurgeMetricsRejectsStaleBucketFromAnotherNode(t *testing.T) {
	db := setupPurgeTestDB(t)
	key := bucketKey{
		model:    "target",
		group:    "default",
		bucketTs: bucketStart(time.Now().Unix()) - 1,
	}
	storePurgeTestBucket(key)

	// Simulate node A purging through the shared database without touching
	// this node's hotBuckets, which represents node B.
	_, currentToken, err := model.PurgePerfMetrics(key.model, false)
	require.NoError(t, err)
	_, ok := hotBuckets.Load(key)
	require.True(t, ok)

	flushCompletedBuckets()
	var count int64
	require.NoError(t, db.Model(&model.PerfMetric{}).Count(&count).Error)
	require.Zero(t, count, "node B must not flush its stale pre-purge bucket")
	_, ok = hotBuckets.Load(key)
	require.False(t, ok)

	// A bucket created after the purge carries the new token and can flush.
	bucket := storePurgeTestBucket(key)
	bucket.purgeToken = currentToken
	flushCompletedBuckets()
	require.NoError(t, db.Model(&model.PerfMetric{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

func TestPurgeMetricsQueryDropsStaleBucketFromAnotherNode(t *testing.T) {
	setupPurgeTestDB(t)
	key := bucketKey{model: "target", group: "default", bucketTs: time.Now().Unix()}
	storePurgeTestBucket(key)
	_, _, err := model.PurgePerfMetrics(key.model, false)
	require.NoError(t, err)

	result, err := Query(QueryParams{Model: key.model, Hours: 24})
	require.NoError(t, err)
	require.Empty(t, result.Groups)
	_, ok := hotBuckets.Load(key)
	require.False(t, ok)
}

func TestRecordRefreshesPurgeTokenAfterEveryRemotePurge(t *testing.T) {
	setupPurgeTestDB(t)
	_, firstToken, err := model.PurgePerfMetrics("target", false)
	require.NoError(t, err)
	Record(Sample{Model: "target", Group: "default", LatencyMs: 100, Success: true})

	_, secondToken, err := model.PurgePerfMetrics("target", false)
	require.NoError(t, err)
	require.Greater(t, secondToken.Model, firstToken.Model)
	Record(Sample{Model: "target", Group: "default", LatencyMs: 100, Success: true})

	key := bucketKey{model: "target", group: "default", bucketTs: bucketStart(time.Now().Unix())}
	value, ok := hotBuckets.Load(key)
	require.True(t, ok)
	bucket := value.(*atomicBucket)
	require.Equal(t, secondToken, bucket.purgeToken)
	require.Equal(t, int64(1), bucket.snapshot().requestCount,
		"the post-purge sample must survive instead of being mixed into a stale bucket")
}

func TestAddHotBucketSampleAtomicallyReplacesStaleBucket(t *testing.T) {
	setupPurgeTestDB(t)
	key := bucketKey{model: "target", group: "default", bucketTs: time.Now().Unix()}
	oldBucket := storePurgeTestBucket(key)
	newToken := purgeToken{Model: 1}

	addHotBucketSample(key, newToken, Sample{Model: key.model, Group: key.group, LatencyMs: 100, Success: true})
	value, ok := hotBuckets.Load(key)
	require.True(t, ok)
	require.NotSame(t, oldBucket, value)
	require.Equal(t, newToken, value.(*atomicBucket).purgeToken)
	require.Equal(t, int64(1), value.(*atomicBucket).snapshot().requestCount)

	// An overlapping record from the old generation cannot contaminate the
	// replacement bucket created after the purge.
	addHotBucketSample(key, purgeToken{}, Sample{Model: key.model, Group: key.group, LatencyMs: 100, Success: true})
	require.Equal(t, int64(1), value.(*atomicBucket).snapshot().requestCount)
}

func TestRecordAndLocalPurgeAreAtomic(t *testing.T) {
	db := setupPurgeTestDB(t)
	recordStarted := make(chan struct{})
	releaseRecord := make(chan struct{})
	var callbackOnce sync.Once
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(
		"test:pause_perf_token_read",
		func(tx *gorm.DB) {
			if tx.Statement.Table != "perf_metric_purge_states" {
				return
			}
			callbackOnce.Do(func() {
				close(recordStarted)
				<-releaseRecord
			})
		},
	))

	key := bucketKey{model: "target", group: "default", bucketTs: bucketStart(time.Now().Unix())}
	recordDone := make(chan struct{})
	go func() {
		Record(Sample{Model: key.model, Group: key.group, LatencyMs: 100, Success: true})
		close(recordDone)
	}()
	select {
	case <-recordStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("record did not reach the token query")
	}

	purgeDone := make(chan error, 1)
	go func() {
		_, err := PurgeMetrics(key.model, false)
		purgeDone <- err
	}()
	select {
	case err := <-purgeDone:
		require.NoError(t, err)
		t.Fatal("purge completed while Record held the read generation")
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseRecord)

	select {
	case <-recordDone:
	case <-time.After(2 * time.Second):
		t.Fatal("record did not finish")
	}
	select {
	case err := <-purgeDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("purge did not finish")
	}
	_, ok := hotBuckets.Load(key)
	require.False(t, ok, "the overlapping pre-purge record must be cleared before purge returns")
}

func TestPurgeMetricsConcurrentRemoteFlushNeverResurrectsRows(t *testing.T) {
	db := setupPurgeTestDB(t)
	for i := 0; i < 20; i++ {
		token, err := model.GetPerfMetricPurgeToken("target")
		require.NoError(t, err)
		metric := &model.PerfMetric{
			ModelName: "target", Group: "default", BucketTs: int64(i + 1), RequestCount: 1,
		}
		flushDone := make(chan error, 1)
		go func() {
			_, err := model.UpsertPerfMetricIfCurrent(metric, token)
			flushDone <- err
		}()
		purgeDone := make(chan error, 1)
		go func() {
			_, _, err := model.PurgePerfMetrics("target", false)
			purgeDone <- err
		}()
		require.NoError(t, <-flushDone)
		require.NoError(t, <-purgeDone)
		var count int64
		require.NoError(t, db.Model(&model.PerfMetric{}).Count(&count).Error)
		require.Zero(t, count, "iteration %d left a pre-purge row behind", i)
	}
}
