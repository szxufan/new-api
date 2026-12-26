package perfmetrics

import (
	"slices"
	"testing"
)

func TestDynamicCutoff_ReachesThresholdAtBoundary(t *testing.T) {
	buckets := map[int64]counters{
		0:    {requestCount: 500},
		3600: {requestCount: 30},
		7200: {requestCount: 50},
	}
	// newest first: 7200(50) -> 3600(80 >= 80) -> cutoff at 3600
	got, reached := dynamicCutoff(buckets, 80)
	if got != 3600 || !reached {
		t.Fatalf("expected cutoff=3600 reached=true, got cutoff=%d reached=%v", got, reached)
	}
}

func TestDynamicCutoff_SingleBucketSatisfies(t *testing.T) {
	buckets := map[int64]counters{
		0:    {requestCount: 10},
		7200: {requestCount: 200},
	}
	got, reached := dynamicCutoff(buckets, 100)
	if got != 7200 || !reached {
		t.Fatalf("expected cutoff=7200 reached=true, got cutoff=%d reached=%v", got, reached)
	}
}

func TestDynamicCutoff_FallsBackToFullWindow(t *testing.T) {
	buckets := map[int64]counters{
		0:    {requestCount: 5},
		3600: {requestCount: 5},
	}
	got, reached := dynamicCutoff(buckets, 1000)
	if got != 0 || reached {
		t.Fatalf("expected full-window cutoff=0 reached=false, got cutoff=%d reached=%v", got, reached)
	}
}

func TestDynamicCutoff_Disabled(t *testing.T) {
	buckets := map[int64]counters{
		0:    {requestCount: 500},
		7200: {requestCount: 500},
	}
	for _, minSamples := range []int64{0, -1} {
		got, reached := dynamicCutoff(buckets, minSamples)
		if got != 0 || reached {
			t.Fatalf("minSamples=%d must aggregate the whole window, got cutoff=%d reached=%v", minSamples, got, reached)
		}
	}
}

func TestDynamicCutoff_Empty(t *testing.T) {
	got, reached := dynamicCutoff(map[int64]counters{}, 100)
	if got != 0 || reached {
		t.Fatalf("expected (0, false) for empty buckets, got (%d, %v)", got, reached)
	}
}

func sampleMerged() map[bucketKey]counters {
	return map[bucketKey]counters{
		{model: "m", group: "default", bucketTs: 0}: {
			requestCount: 500, successCount: 500, totalLatencyMs: 500000,
		},
		{model: "m", group: "default", bucketTs: 3600}: {
			requestCount: 30, successCount: 30, totalLatencyMs: 60000,
		},
		{model: "m", group: "default", bucketTs: 7200}: {
			requestCount: 50, successCount: 50, totalLatencyMs: 150000,
		},
	}
}

func TestBuildQueryResult_DynamicWindowAveragesOnly(t *testing.T) {
	endTs := int64(9000)
	result := buildQueryResult("m", sampleMerged(), 0, endTs, 80)

	if len(result.Groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(result.Groups))
	}
	g := result.Groups[0]
	// cutoff=3600: only buckets 3600+7200 feed the averages.
	if g.RequestCount != 80 {
		t.Fatalf("expected request_count=80, got %d", g.RequestCount)
	}
	if g.AvgLatencyMs != 2625 {
		t.Fatalf("expected avg_latency_ms=2625, got %d", g.AvgLatencyMs)
	}
	if g.WindowSeconds != endTs-3600 {
		t.Fatalf("expected window_seconds=%d, got %d", endTs-3600, g.WindowSeconds)
	}
	// series keeps the full window for trend charts.
	if len(g.Series) != 3 {
		t.Fatalf("expected full-window series of 3 points, got %d", len(g.Series))
	}
	wantTs := []int64{0, 3600, 7200}
	for i, p := range g.Series {
		if p.Ts != wantTs[i] {
			t.Fatalf("series[%d].ts=%d, want %d", i, p.Ts, wantTs[i])
		}
	}
}

func TestBuildQueryResult_DisabledUsesFullWindow(t *testing.T) {
	result := buildQueryResult("m", sampleMerged(), 0, 9000, 0)

	g := result.Groups[0]
	if g.RequestCount != 580 {
		t.Fatalf("expected request_count=580, got %d", g.RequestCount)
	}
	if g.AvgLatencyMs != 710000/580 {
		t.Fatalf("expected avg_latency_ms=%d, got %d", 710000/580, g.AvgLatencyMs)
	}
	if g.WindowSeconds != 9000 {
		t.Fatalf("expected window_seconds=9000, got %d", g.WindowSeconds)
	}
}

func TestBuildQueryResult_FallbackReportsConfiguredWindow(t *testing.T) {
	// Oldest bucket with traffic is at 3600, well after startTs=0, and total
	// samples (85) never reach minSamples (1000).
	merged := map[bucketKey]counters{
		{model: "m", group: "default", bucketTs: 3600}: {
			requestCount: 35, successCount: 35, totalLatencyMs: 35000,
		},
		{model: "m", group: "default", bucketTs: 7200}: {
			requestCount: 50, successCount: 50, totalLatencyMs: 150000,
		},
	}
	result := buildQueryResult("m", merged, 0, 9000, 1000)

	g := result.Groups[0]
	if g.RequestCount != 85 {
		t.Fatalf("expected request_count=85, got %d", g.RequestCount)
	}
	if g.WindowSeconds != 9000 {
		t.Fatalf("fallback should report full window_seconds=9000, got %d", g.WindowSeconds)
	}
}

func TestBuildQueryResult_PerGroupCutoff(t *testing.T) {
	merged := sampleMerged()
	merged[bucketKey{model: "m", group: "vip", bucketTs: 3600}] = counters{
		requestCount: 10, successCount: 10, totalLatencyMs: 10000,
	}
	result := buildQueryResult("m", merged, 0, 9000, 80)

	names := make([]string, 0, len(result.Groups))
	for _, g := range result.Groups {
		names = append(names, g.Group)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"default", "vip"}) {
		t.Fatalf("expected groups [default vip], got %v", names)
	}
	for _, g := range result.Groups {
		switch g.Group {
		case "default":
			if g.RequestCount != 80 {
				t.Fatalf("default: expected request_count=80, got %d", g.RequestCount)
			}
		case "vip":
			// Low traffic group falls back to its full window.
			if g.RequestCount != 10 {
				t.Fatalf("vip: expected request_count=10, got %d", g.RequestCount)
			}
			if g.WindowSeconds != 9000 {
				t.Fatalf("vip: expected full window_seconds=9000, got %d", g.WindowSeconds)
			}
		}
	}
}
