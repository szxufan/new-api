package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestShouldIgnoreAffinityForPriorityGap_SettingDisabled(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = false
	})
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"default": {probeTestChannel(2, 100)},
	}, nil)

	require.False(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 10), "gpt-4o", "default", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_NilPreferred(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
	})
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"default": {probeTestChannel(2, 100)},
	}, nil)

	require.False(t, ShouldIgnoreAffinityForPriorityGap(nil, "gpt-4o", "default", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_NoChannels(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
	})
	stubProbeChannelSources(t, map[string][]*model.Channel{}, nil)

	require.False(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 10), "gpt-4o", "default", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_NoHigherPriority(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
	})
	// 亲和渠道本身即最高优先级
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"default": {probeTestChannel(1, 100), probeTestChannel(2, 50)},
	}, nil)

	require.False(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 100), "gpt-4o", "default", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_BelowThreshold(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
	})
	// 差距 9，未达到阈值 10
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"default": {probeTestChannel(2, 19), probeTestChannel(1, 10)},
	}, nil)

	require.False(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 10), "gpt-4o", "default", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_AtThreshold(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
		// 确定性规则不依赖概率回探开关
		s.ProbeEnabled = false
		s.ProbePercent = 0
	})
	// 差距恰好 10，应无视亲和性
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"default": {probeTestChannel(2, 20), probeTestChannel(1, 10)},
	}, nil)

	require.True(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 10), "gpt-4o", "default", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_AboveThreshold(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
	})
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"default": {probeTestChannel(2, 100), probeTestChannel(1, 10)},
	}, nil)

	require.True(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 10), "gpt-4o", "default", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_AutoGroup(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
	})
	// auto 模式：亲和渠道所在分组无更高优先级，但另一分组差距 >= 10
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"group-a": {probeTestChannel(1, 10)},
		"group-b": {probeTestChannel(3, 20)},
	}, []string{"group-a", "group-b"})

	require.True(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 10), "gpt-4o", "auto", "default"))
}

func TestShouldIgnoreAffinityForPriorityGap_BlacklistedTopChannelSkipped(t *testing.T) {
	withChannelAffinityProbeSetting(t, func(s *operation_setting.ChannelAffinitySetting) {
		s.Enabled = true
	})
	// 最高优先级渠道拉黑了用户分组，实际最高可用渠道差距只有 5，未达阈值
	stubProbeChannelSources(t, map[string][]*model.Channel{
		"default": {
			probeTestChannelWithBlacklist(2, 100, "vip"),
			probeTestChannel(3, 45),
			probeTestChannel(1, 40),
		},
	}, nil)

	require.False(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 40), "gpt-4o", "default", "vip"))
	// 未拉黑的分组仍取 100，差距 60，达到阈值
	require.True(t, ShouldIgnoreAffinityForPriorityGap(probeTestChannel(1, 40), "gpt-4o", "default", "default"))
}

func TestClearChannelAffinitySkipRetryForRequest(t *testing.T) {
	ctx := buildProbeContextForTest(probeTestCacheKey(t), true)
	require.True(t, ShouldSkipRetryAfterChannelAffinityFailure(ctx))

	ClearChannelAffinitySkipRetryForRequest(ctx)
	require.False(t, ShouldSkipRetryAfterChannelAffinityFailure(ctx))
}
