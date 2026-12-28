package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestResolveXServedByModel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		info *relaycommon.RelayInfo
		want string
	}{
		{
			name: "nil info",
			info: nil,
			want: "",
		},
		{
			name: "nil channel meta",
			info: &relaycommon.RelayInfo{OriginModelName: "gpt-4o"},
			want: "",
		},
		{
			name: "same model",
			info: &relaycommon.RelayInfo{
				OriginModelName: "gpt-4o",
				ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"},
			},
			want: "",
		},
		{
			name: "mapped model",
			info: &relaycommon.RelayInfo{
				OriginModelName: "gpt-4o",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gpt-4o-2024-08-06",
					IsModelMapped:     true,
				},
			},
			want: "gpt-4o-2024-08-06",
		},
		{
			name: "unmapped adaptor model is not exposed",
			info: &relaycommon.RelayInfo{
				OriginModelName: "gpt-4o-thinking",
				ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"},
			},
			want: "",
		},
		{
			name: "upstream served header is ignored",
			info: &relaycommon.RelayInfo{
				OriginModelName: "gpt-4o",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gpt-4o-2024-08-06",
					IsModelMapped:     true,
					ServedByModel:     "gpt-4o-2024-11-20",
				},
			},
			want: "gpt-4o-2024-08-06",
		},
		{
			name: "upstream served header only without mapping is ignored",
			info: &relaycommon.RelayInfo{
				OriginModelName: "gpt-4o",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gpt-4o",
					ServedByModel:     "gpt-4o-2024-11-20",
				},
			},
			want: "",
		},
		{
			name: "trims whitespace",
			info: &relaycommon.RelayInfo{
				OriginModelName: "gpt-4o",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "  gpt-4o-2024-08-06  ",
					IsModelMapped:     true,
				},
			},
			want: "gpt-4o-2024-08-06",
		},
		{
			name: "virtual branch compares client requested model",
			info: &relaycommon.RelayInfo{
				OriginModelName: "gpt-4o",
				ClientModelName: "virtual-auto",
				ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"},
			},
			want: "gpt-4o",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ResolveXServedByModel(tt.info))
		})
	}
}

func TestSetXServedByHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newCtx := func(enabled bool) *gin.Context {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(ctx, constant.ContextKeyTokenReturnXServedBy, enabled)
		return ctx
	}
	mappedInfo := &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gpt-4o-2024-08-06",
			IsModelMapped:     true,
		},
	}

	// 未开启开关：不返回响应头
	ctx := newCtx(false)
	SetXServedByHeader(ctx, mappedInfo)
	assert.Empty(t, ctx.Writer.Header().Get(common.UpstreamServedByHeader))

	// 开启开关 + 模型不一致：返回实际模型
	ctx2 := newCtx(true)
	SetXServedByHeader(ctx2, mappedInfo)
	assert.Equal(t, "gpt-4o-2024-08-06", ctx2.Writer.Header().Get(common.UpstreamServedByHeader))

	// 开启开关但模型一致：清除已有响应头
	ctx3 := newCtx(true)
	ctx3.Writer.Header().Set(common.UpstreamServedByHeader, "stale-model")
	SetXServedByHeader(ctx3, &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"},
	})
	assert.Empty(t, ctx3.Writer.Header().Get(common.UpstreamServedByHeader))

	// 关闭开关时清除已有响应头
	ctx4 := newCtx(false)
	ctx4.Writer.Header().Set(common.UpstreamServedByHeader, "stale-model")
	SetXServedByHeader(ctx4, mappedInfo)
	assert.Empty(t, ctx4.Writer.Header().Get(common.UpstreamServedByHeader))

	// nil 上下文/信息不 panic
	assert.NotPanics(t, func() {
		SetXServedByHeader(nil, mappedInfo)
		SetXServedByHeader(newCtx(true), nil)
	})
}
