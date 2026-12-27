package model

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func TestInitTaskRecordsServedByModel(t *testing.T) {
	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gpt-4o-2024-08-06",
			ServedByModel:     "gpt-4o-2024-11-20",
		},
	}
	task := InitTask(constant.TaskPlatform("suno"), relayInfo)
	require.Equal(t, "gpt-4o-2024-11-20", task.Properties.ServedByModel)
	require.Equal(t, "gpt-4o-2024-08-06", task.Properties.UpstreamModelName)
	require.Equal(t, "gpt-4o", task.Properties.OriginModelName)

	// 与当前请求模型一致时不写入（防御性过滤）
	relayInfoSame := &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gpt-4o",
			ServedByModel:     "gpt-4o",
		},
	}
	taskSame := InitTask(constant.TaskPlatform("suno"), relayInfoSame)
	require.Empty(t, taskSame.Properties.ServedByModel)

	// 未捕获到 ServedByModel 时不写入
	taskNoServed := InitTask(constant.TaskPlatform("suno"), &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gpt-4o",
		},
	})
	require.Empty(t, taskNoServed.Properties.ServedByModel)
}
