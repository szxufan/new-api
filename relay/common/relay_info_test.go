package common

import (
	"testing"

	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestRelayInfoGetFinalRequestRelayFormatPrefersExplicitFinal(t *testing.T) {
	info := &RelayInfo{
		RelayFormat:             types.RelayFormatOpenAI,
		RequestConversionChain:  []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude},
		FinalRequestRelayFormat: types.RelayFormatOpenAIResponses,
	}

	require.Equal(t, types.RelayFormat(types.RelayFormatOpenAIResponses), info.GetFinalRequestRelayFormat())
}

func TestRelayInfoGetFinalRequestRelayFormatFallsBackToConversionChain(t *testing.T) {
	info := &RelayInfo{
		RelayFormat:            types.RelayFormatOpenAI,
		RequestConversionChain: []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude},
	}

	require.Equal(t, types.RelayFormat(types.RelayFormatClaude), info.GetFinalRequestRelayFormat())
}

func TestRelayInfoGetFinalRequestRelayFormatFallsBackToRelayFormat(t *testing.T) {
	info := &RelayInfo{
		RelayFormat: types.RelayFormatGemini,
	}

	require.Equal(t, types.RelayFormat(types.RelayFormatGemini), info.GetFinalRequestRelayFormat())
}

func TestRelayInfoGetFinalRequestRelayFormatNilReceiver(t *testing.T) {
	var info *RelayInfo
	require.Equal(t, types.RelayFormat(""), info.GetFinalRequestRelayFormat())
}

func TestRelayInfoSetServedByModel(t *testing.T) {
	tests := []struct {
		name       string
		origin     string
		upstream   string
		servedBy   string
		wantServed string
	}{
		{
			name:       "records model different from request model",
			origin:     "gpt-4o",
			upstream:   "gpt-4o",
			servedBy:   "gpt-4o-2024-11-20",
			wantServed: "gpt-4o-2024-11-20",
		},
		{
			name:       "trims surrounding whitespace",
			origin:     "gpt-4o",
			upstream:   "gpt-4o",
			servedBy:   "  gpt-4o-2024-11-20  ",
			wantServed: "gpt-4o-2024-11-20",
		},
		{
			name:       "ignores same as request model",
			origin:     "gpt-4o",
			upstream:   "gpt-4o",
			servedBy:   "gpt-4o",
			wantServed: "",
		},
		{
			name:       "ignores same as mapped upstream model",
			origin:     "gpt-4o",
			upstream:   "gpt-4o-2024-08-06",
			servedBy:   "gpt-4o-2024-08-06",
			wantServed: "",
		},
		{
			name:       "ignores same as original model when channel mapped",
			origin:     "gpt-4o",
			upstream:   "gpt-4o-2024-08-06",
			servedBy:   "gpt-4o",
			wantServed: "",
		},
		{
			name:       "records model different from mapped upstream model",
			origin:     "gpt-4o",
			upstream:   "gpt-4o-2024-08-06",
			servedBy:   "gpt-4o-2024-11-20",
			wantServed: "gpt-4o-2024-11-20",
		},
		{
			name:       "ignores blank header",
			origin:     "gpt-4o",
			upstream:   "gpt-4o",
			servedBy:   "   ",
			wantServed: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &RelayInfo{
				OriginModelName: tt.origin,
				ChannelMeta:     &ChannelMeta{UpstreamModelName: tt.upstream},
			}
			info.SetServedByModel(tt.servedBy)
			require.Equal(t, tt.wantServed, info.ServedByModel)
		})
	}

	// nil receiver / 未初始化 ChannelMeta 不 panic
	var nilInfo *RelayInfo
	require.NotPanics(t, func() {
		nilInfo.SetServedByModel("gpt-4o-other")
	})
	noMeta := &RelayInfo{OriginModelName: "gpt-4o"}
	require.NotPanics(t, func() {
		noMeta.SetServedByModel("gpt-4o-other")
	})
	require.Nil(t, noMeta.ChannelMeta)

	// 后续响应与当前模型一致时清除之前记录；空响应头不覆盖已有记录
	info := &RelayInfo{
		OriginModelName: "gpt-4o",
		ChannelMeta:     &ChannelMeta{UpstreamModelName: "gpt-4o"},
	}
	info.SetServedByModel("gpt-4o-other")
	require.Equal(t, "gpt-4o-other", info.ServedByModel)
	info.SetServedByModel("")
	require.Equal(t, "gpt-4o-other", info.ServedByModel)
	info.SetServedByModel("gpt-4o")
	require.Empty(t, info.ServedByModel)
}
