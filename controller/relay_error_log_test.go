/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupErrorLogTestDB 将主库与日志库都指向同一个内存 SQLite，并开启错误日志。
func setupErrorLogTestDB(t *testing.T) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.User{}))

	origDB, origLogDB := model.DB, model.LOG_DB
	model.DB, model.LOG_DB = db, db
	t.Cleanup(func() {
		model.DB, model.LOG_DB = origDB, origLogDB
	})

	origEnabled := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = origEnabled })
}

func newErrorLogTestContext(channelId int) *gin.Context {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, channelId)
	return ctx
}

// TestRecordFinalErrorLogIncludesUpstreamModel 验证错误日志与消费日志一样记录实际请求的上游模型
func TestRecordFinalErrorLogIncludesUpstreamModel(t *testing.T) {
	setupErrorLogTestDB(t)

	tests := []struct {
		name          string
		channelId     int
		relayInfo     *relaycommon.RelayInfo
		wantUpstream  string
		wantServedBy  string
		wantNoMapping bool
	}{
		{
			name:      "mapped channel writes upstream model",
			channelId: 7,
			relayInfo: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:         7,
				UpstreamModelName: "gpt-4o-2024-11-20",
				IsModelMapped:     true,
			}},
			wantUpstream: "gpt-4o-2024-11-20",
		},
		{
			name:      "writes served by model from x-served-by header",
			channelId: 7,
			relayInfo: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:         7,
				UpstreamModelName: "gpt-4o-2024-11-20",
				IsModelMapped:     true,
				ServedByModel:     "gpt-4o-2024-12-01",
			}},
			wantUpstream: "gpt-4o-2024-11-20",
			wantServedBy: "gpt-4o-2024-12-01",
		},
		{
			name:      "unmapped channel writes no mapping info",
			channelId: 7,
			relayInfo: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:         7,
				UpstreamModelName: "gpt-4o",
				IsModelMapped:     false,
			}},
			wantNoMapping: true,
		},
		{
			// 渠道 setup 失败时 relayInfo 仍停留在上一次尝试的渠道，不得写入其映射
			name:      "stale relay info from previous channel is skipped",
			channelId: 8,
			relayInfo: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:         7,
				UpstreamModelName: "gpt-4o-2024-11-20",
				IsModelMapped:     true,
				ServedByModel:     "gpt-4o-2024-12-01",
			}},
			wantNoMapping: true,
		},
		{
			name:          "nil relay info does not panic",
			channelId:     7,
			relayInfo:     nil,
			wantNoMapping: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := newErrorLogTestContext(tt.channelId)
			apiErr := types.NewErrorWithStatusCode(errors.New("upstream error"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError)

			assert.NotPanics(t, func() {
				recordFinalErrorLog(ctx, tt.relayInfo, apiErr)
			})

			var log model.Log
			require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeError).Order("id desc").First(&log).Error)
			assert.Equal(t, tt.channelId, log.ChannelId)

			other, err := common.StrToMap(log.Other)
			require.NoError(t, err)
			if tt.wantNoMapping {
				assert.NotContains(t, other, "is_model_mapped")
				assert.NotContains(t, other, "upstream_model_name")
				assert.NotContains(t, other, "served_by_model")
				return
			}
			assert.Equal(t, true, other["is_model_mapped"])
			assert.Equal(t, tt.wantUpstream, other["upstream_model_name"])
			if tt.wantServedBy == "" {
				assert.NotContains(t, other, "served_by_model")
			} else {
				assert.Equal(t, tt.wantServedBy, other["served_by_model"])
			}
		})
	}
}
