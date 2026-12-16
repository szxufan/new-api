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
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const testAllJSON = `{
  "provider-a": {
    "models": {
      "vision-model": {
        "limit": {"context": 128000, "output": 16384},
        "modalities": {"input": ["text", "image"], "output": ["text"]},
        "reasoning_options": [{"type": "effort", "values": ["low", "medium", "high"]}]
      },
      "text-model": {
        "limit": {"context": 32000, "output": 4096},
        "modalities": {"input": ["text"], "output": ["text"]}
      }
    }
  },
  "provider-b": {
    "models": {
      "vision-model": {
        "limit": {"context": 256000, "output": 8192},
        "modalities": {"input": ["text", "image", "video"], "output": ["text"]}
      },
      "budget-model": {
        "limit": {"context": 200000, "output": 65536},
        "reasoning_options": [{"type": "budget_tokens", "max": 32768}]
      }
    }
  }
}`

func TestFetchCapabilityMap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/all.json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(testAllJSON))
	}))
	defer server.Close()
	t.Setenv("SYNC_UPSTREAM_BASE", server.URL)

	caps, err := fetchCapabilityMap(context.Background())
	require.NoError(t, err)

	// 同名模型跨 provider 合并：取上下文/输出上限较大值，多模态标记取并集
	vision := caps["vision-model"]
	require.True(t, vision.LimitAvailable)
	require.Equal(t, 256000, vision.ContextLength)
	require.Equal(t, 16384, vision.MaxOutputTokens)
	require.True(t, vision.ModalitiesAvailable)
	require.True(t, vision.SupportImageInput)
	require.True(t, vision.SupportVideoInput)
	require.Equal(t, `["low","medium","high"]`, vision.ReasoningOptions)

	text := caps["text-model"]
	require.Equal(t, 32000, text.ContextLength)
	require.Equal(t, 4096, text.MaxOutputTokens)
	require.False(t, text.SupportImageInput)
	require.False(t, text.SupportVideoInput)
	require.Empty(t, text.ReasoningOptions)

	// 仅 budget_tokens 的模型不产生 effort 等级
	budget := caps["budget-model"]
	require.Equal(t, 200000, budget.ContextLength)
	require.Equal(t, 65536, budget.MaxOutputTokens)
	require.False(t, budget.ModalitiesAvailable)
	require.Empty(t, budget.ReasoningOptions)
}

func TestFetchCapabilityMapUpstreamError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()
	t.Setenv("SYNC_UPSTREAM_BASE", server.URL)
	t.Setenv("SYNC_HTTP_RETRY", "1")

	_, err := fetchCapabilityMap(context.Background())
	require.Error(t, err)
}

func TestSameJSONStringArray(t *testing.T) {
	require.True(t, sameJSONStringArray("", ""))
	require.False(t, sameJSONStringArray("", `["low"]`))
	require.True(t, sameJSONStringArray(`["low","high"]`, `["low","high"]`))
	require.False(t, sameJSONStringArray(`["low","high"]`, `["low","medium"]`))
	require.False(t, sameJSONStringArray("not-json", `["low"]`))
}

func TestNormalizeLocale(t *testing.T) {
	t.Setenv("SYNC_UPSTREAM_BASE", "https://example.com/base")

	modelsURL, _ := getUpstreamURLs("zh")
	require.Equal(t, "https://example.com/base/api/i18n/zh/newapi/models.json", modelsURL)

	modelsURL, _ = getUpstreamURLs("zh-CN")
	require.Equal(t, "https://example.com/base/api/i18n/zh/newapi/models.json", modelsURL)

	modelsURL, _ = getUpstreamURLs("ja")
	require.Equal(t, "https://example.com/base/api/i18n/ja/newapi/models.json", modelsURL)

	// 不支持的语言回退到默认（英文）目录
	modelsURL, _ = getUpstreamURLs("fr")
	require.Equal(t, "https://example.com/base/api/newapi/models.json", modelsURL)
}

type syncUpstreamTestResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		CreatedModels int      `json:"created_models"`
		CreatedList   []string `json:"created_list"`
	} `json:"data"`
}

func setupSyncUpstreamTestServer(t *testing.T, upstreamModels []upstreamModel) {
	t.Helper()

	modelsBody, err := common.Marshal(upstreamEnvelope[upstreamModel]{
		Success: true,
		Data:    upstreamModels,
	})
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/i18n/en/newapi/models.json":
			_, _ = w.Write(modelsBody)
		case "/api/i18n/en/newapi/vendors.json":
			_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
		case "/api/all.json":
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("SYNC_UPSTREAM_BASE", server.URL)
	t.Setenv("SYNC_HTTP_RETRY", "1")
}

func performSyncUpstreamRequest(t *testing.T, body string) syncUpstreamTestResponse {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/models/sync_upstream", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	SyncUpstreamModels(c)

	var response syncUpstreamTestResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func addSyncUpstreamEnabledModels(t *testing.T, db *gorm.DB, modelNames ...string) {
	t.Helper()
	for _, modelName := range modelNames {
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     modelName,
			ChannelId: 1,
			Enabled:   true,
		}).Error)
	}
}

func TestSyncUpstreamModelsExpectedMissingModels(t *testing.T) {
	t.Run("matching snapshot proceeds", func(t *testing.T) {
		db := setupModelListControllerTestDB(t)
		addSyncUpstreamEnabledModels(t, db, "A")
		setupSyncUpstreamTestServer(t, []upstreamModel{{ModelName: "A"}})

		response := performSyncUpstreamRequest(t, `{
			"locale":"en",
			"expected_missing_models":["A"]
		}`)
		require.True(t, response.Success, response.Message)
		require.Equal(t, 1, response.Data.CreatedModels)
		require.Equal(t, []string{"A"}, response.Data.CreatedList)

		var count int64
		require.NoError(t, db.Model(&model.Model{}).Where("model_name = ?", "A").Count(&count).Error)
		require.Equal(t, int64(1), count)
	})

	t.Run("newly missing model rejects entire sync", func(t *testing.T) {
		db := setupModelListControllerTestDB(t)
		addSyncUpstreamEnabledModels(t, db, "A", "B")
		require.NoError(t, db.Create(&model.Model{
			ModelName:    "existing-model",
			Description:  "before",
			SyncOfficial: 1,
		}).Error)
		setupSyncUpstreamTestServer(t, []upstreamModel{
			{ModelName: "A"},
			{ModelName: "B"},
			{ModelName: "existing-model", Description: "after"},
		})

		response := performSyncUpstreamRequest(t, `{
			"locale":"en",
			"expected_missing_models":["A"],
			"overwrite":[{"model_name":"existing-model","fields":["description"]}]
		}`)
		require.False(t, response.Success)
		require.Contains(t, response.Message, "重新预览")

		var count int64
		require.NoError(t, db.Model(&model.Model{}).Where("model_name IN ?", []string{"A", "B"}).Count(&count).Error)
		require.Zero(t, count, "neither the previewed nor the newly missing model may be created")

		var existing model.Model
		require.NoError(t, db.Where("model_name = ?", "existing-model").First(&existing).Error)
		require.Equal(t, "before", existing.Description, "a stale snapshot must also block overwrite operations")
	})

	t.Run("model no longer missing rejects stale snapshot", func(t *testing.T) {
		db := setupModelListControllerTestDB(t)
		addSyncUpstreamEnabledModels(t, db, "A")
		require.NoError(t, db.Create(&model.Model{ModelName: "A", SyncOfficial: 1}).Error)
		setupSyncUpstreamTestServer(t, []upstreamModel{{ModelName: "A"}})

		response := performSyncUpstreamRequest(t, `{
			"locale":"en",
			"expected_missing_models":["A"]
		}`)
		require.False(t, response.Success)
		require.Contains(t, response.Message, "重新预览")

		var count int64
		require.NoError(t, db.Model(&model.Model{}).Where("model_name = ?", "A").Count(&count).Error)
		require.Equal(t, int64(1), count)
	})

	t.Run("omitted snapshot preserves legacy sync", func(t *testing.T) {
		db := setupModelListControllerTestDB(t)
		addSyncUpstreamEnabledModels(t, db, "A")
		setupSyncUpstreamTestServer(t, []upstreamModel{{ModelName: "A"}})

		response := performSyncUpstreamRequest(t, `{"locale":"en"}`)
		require.True(t, response.Success, response.Message)
		require.Equal(t, 1, response.Data.CreatedModels)
		require.Equal(t, []string{"A"}, response.Data.CreatedList)
	})
}

func TestSameModelNameSet(t *testing.T) {
	require.True(t, sameModelNameSet([]string{"B", " A ", "A"}, []string{"A", "B"}))
	require.True(t, sameModelNameSet(nil, []string{}))
	require.False(t, sameModelNameSet([]string{"A"}, []string{"A", "B"}))
	require.False(t, sameModelNameSet([]string{"A"}, []string{"a"}))
}
