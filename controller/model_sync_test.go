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
	"testing"

	"github.com/stretchr/testify/require"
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
