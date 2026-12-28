package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestShouldCopyUpstreamHeaderSkipsXServedBy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	assert.False(t, ShouldCopyUpstreamHeader(ctx, "X-Served-By", []string{"gpt-4o"}))
	assert.True(t, ShouldCopyUpstreamHeader(ctx, "Content-Type", []string{"application/json"}))
}

func TestIOCopyBytesGracefullyDoesNotCopyUpstreamXServedBy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	src := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": {"application/json"},
			"X-Served-By":  {"upstream-real-model"},
		},
		Body: http.NoBody,
	}

	// 上游 X-Served-By 不会被无条件复制给客户端
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	IOCopyBytesGracefully(ctx, src, []byte(`{"ok":true}`))
	assert.Empty(t, recorder.Header().Get(common.UpstreamServedByHeader))

	// 网关按开关设置的同名响应头不被上游值覆盖
	recorder2 := httptest.NewRecorder()
	ctx2, _ := gin.CreateTestContext(recorder2)
	ctx2.Writer.Header().Set(common.UpstreamServedByHeader, "controlled-model")
	IOCopyBytesGracefully(ctx2, src, []byte(`{"ok":true}`))
	assert.Equal(t, "controlled-model", recorder2.Header().Get(common.UpstreamServedByHeader))
}
