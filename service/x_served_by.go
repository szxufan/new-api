package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

// XServedByEnabled 当前请求是否允许向客户端返回 X-Served-By 响应头。
// 需同时满足：API 密钥属于管理员用户，且密钥开启 return_x_served_by（默认关闭）。
func XServedByEnabled(c *gin.Context) bool {
	if c == nil {
		return false
	}
	return common.GetContextKeyBool(c, constant.ContextKeyTokenReturnXServedBy)
}

// ResolveXServedByModel 解析应通过 X-Served-By 返回给客户端的「实际模型」名。
// 仅返回渠道模型映射后的实际模型（虚拟模型分支为分支目标模型）；
// 上游 X-Served-By 响应头仅用于使用日志记录，不对客户端可见。
// 与客户端请求模型一致时返回空串（无需返回响应头）。
func ResolveXServedByModel(info *relaycommon.RelayInfo) string {
	if info == nil || info.ChannelMeta == nil {
		return ""
	}
	requested := strings.TrimSpace(info.ClientModelName)
	if requested == "" {
		requested = strings.TrimSpace(info.OriginModelName)
	}
	// 普通请求需渠道配置了模型映射；虚拟模型分支通过 ClientModelName != OriginModelName 表示路由映射
	isMapped := info.IsModelMapped ||
		(info.ClientModelName != "" && info.ClientModelName != info.OriginModelName)
	if !isMapped {
		return ""
	}
	realModel := strings.TrimSpace(info.UpstreamModelName)
	if realModel == "" || realModel == requested {
		return ""
	}
	return realModel
}

// SetXServedByHeader 在满足开关条件且请求模型与实际模型不一致时设置 X-Served-By 响应头；
// 不满足条件或模型一致时清除该响应头，避免上游同名响应头被透传。
func SetXServedByHeader(c *gin.Context, info *relaycommon.RelayInfo) {
	if c == nil || c.Writer == nil {
		return
	}
	if !XServedByEnabled(c) {
		c.Writer.Header().Del(common.UpstreamServedByHeader)
		return
	}
	realModel := ResolveXServedByModel(info)
	if realModel == "" {
		c.Writer.Header().Del(common.UpstreamServedByHeader)
		return
	}
	c.Writer.Header().Set(common.UpstreamServedByHeader, realModel)
}
