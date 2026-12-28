package helper

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// ErrModelPriceNotConfigured 供调用方用 errors.Is 识别「模型价格未配置」这一类错误
// （例如渠道能力探测需要在未配置价格时继续请求）
var ErrModelPriceNotConfigured = errors.New("model price not configured")

// unpricedModelError 保持原有错误文案不变，仅额外携带 ErrModelPriceNotConfigured 供识别
type unpricedModelError struct {
	message string
}

func (e *unpricedModelError) Error() string { return e.message }

func (e *unpricedModelError) Unwrap() error { return ErrModelPriceNotConfigured }

func modelPriceNotConfiguredError(modelName string, userId int) error {
	if model.IsAdmin(userId) {
		return &unpricedModelError{message: fmt.Sprintf(
			"模型 %s 的价格未配置。请前往「系统设置 → 运营设置」开启自用模式，或在「系统设置 → 分组与模型定价设置」中为该模型配置价格；"+
				"Model %s price not configured. Go to System Settings → Operation Settings to enable self-use mode, or configure the model price in System Settings → Group & Model Pricing.",
			modelName, modelName,
		)}
	}
	return &unpricedModelError{message: fmt.Sprintf(
		"模型 %s 的价格尚未由管理员配置，暂时无法使用，请联系站点管理员开启该模型；"+
			"Model %s has not been priced by the administrator yet. Please contact the site administrator to enable this model.",
		modelName, modelName,
	)}
}

// priceCoefficientIsZero 判断外层价格系数（分组倍率或渠道总系数 × 时段系数）是否为 0。
// 系数为 0 时无论模型是否配置价格，最终费用恒为 0，因此未配置价格的模型也应允许调用。
func priceCoefficientIsZero(groupRatioInfo types.GroupRatioInfo, channelFactors dto.PriceFactors) bool {
	return groupRatioInfo.GroupRatio == 0 || channelFactors.Overall() == 0
}

// https://docs.claude.com/en/docs/build-with-claude/prompt-caching#1-hour-cache-duration
const claudeCacheCreation1hMultiplier = 6 / 3.75

// HandleGroupRatio checks for "auto_group" in the context and updates the group ratio and relayInfo.UsingGroup if present
func HandleGroupRatio(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) types.GroupRatioInfo {
	groupRatioInfo := types.GroupRatioInfo{
		GroupRatio:        1.0, // default ratio
		GroupSpecialRatio: -1,
	}

	// check auto group
	autoGroup, exists := ctx.Get("auto_group")
	if exists {
		logger.LogDebug(ctx, "final group: %s", autoGroup)
		relayInfo.UsingGroup = autoGroup.(string)
	}

	// check user group special ratio
	userGroupRatio, ok := ratio_setting.GetGroupGroupRatio(relayInfo.UserGroup, relayInfo.UsingGroup)
	if ok {
		// user group special ratio
		groupRatioInfo.GroupSpecialRatio = userGroupRatio
		groupRatioInfo.GroupRatio = userGroupRatio
		groupRatioInfo.HasSpecialRatio = true
	} else {
		// normal group ratio
		groupRatioInfo.GroupRatio = ratio_setting.GetGroupRatio(relayInfo.UsingGroup)
	}

	return groupRatioInfo
}

func ModelPriceHelper(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) (types.PriceData, error) {
	groupRatioInfo := HandleGroupRatio(c, info)
	channelFactors := relaycommon.ResolveChannelPriceFactors(c, info)

	// "follow" billing: resolve the follow chain to its target model and
	// bill against the target, scaled by the accumulated coefficient.
	// Unset/cyclic configs return ok=false and fall through to normal billing.
	if targetModel, coefficient, isFollow := billing_setting.ResolveFollow(info.OriginModelName); isFollow {
		return modelPriceHelperFollow(c, info, promptTokens, meta, groupRatioInfo, channelFactors, targetModel, coefficient)
	}

	modelPrice, usePrice := ratio_setting.GetModelPrice(info.OriginModelName, false)

	// Check if this model uses tiered_expr billing
	if billing_setting.GetBillingMode(info.OriginModelName) == billing_setting.BillingModeTieredExpr {
		return modelPriceHelperTiered(c, info, promptTokens, meta, groupRatioInfo)
	}

	var preConsumedQuota int
	var modelRatio float64
	var completionRatio float64
	var cacheRatio float64
	var imageRatio float64
	var cacheCreationRatio float64
	var cacheCreationRatio5m float64
	var cacheCreationRatio1h float64
	var audioRatio float64
	var audioCompletionRatio float64
	var freeModel bool
	if !usePrice {
		preConsumedInputTokens := common.Max(promptTokens, common.PreConsumedQuota)
		preConsumedOutputTokens := 0
		if meta.MaxTokens != 0 {
			preConsumedOutputTokens = meta.MaxTokens
		}
		var success bool
		var matchName string
		modelRatio, success, matchName = ratio_setting.GetModelRatio(info.OriginModelName)
		if !success {
			if priceCoefficientIsZero(groupRatioInfo, channelFactors) {
				// 价格系数为 0 时最终费用恒为 0，日志按 0 倍率展示
				modelRatio = 0
			} else if !info.UserSetting.AcceptUnsetRatioModel {
				return types.PriceData{}, modelPriceNotConfiguredError(matchName, info.UserId)
			}
		}
		completionRatio = ratio_setting.GetCompletionRatio(info.OriginModelName)
		cacheRatio, _ = ratio_setting.GetCacheRatio(info.OriginModelName)
		cacheCreationRatio, _ = ratio_setting.GetCreateCacheRatio(info.OriginModelName)
		cacheCreationRatio5m = cacheCreationRatio
		// 固定1h和5min缓存写入价格的比例
		cacheCreationRatio1h = cacheCreationRatio * claudeCacheCreation1hMultiplier
		imageRatio, _ = ratio_setting.GetImageRatio(info.OriginModelName)
		audioRatio = ratio_setting.GetAudioRatio(info.OriginModelName)
		audioCompletionRatio = ratio_setting.GetAudioCompletionRatio(info.OriginModelName)
		ratio := modelRatio * groupRatioInfo.GroupRatio * channelFactors.Overall()
		// 渠道单项系数：估算输入/输出分别按对应项系数调整（未配置为 1，与旧公式等价）
		preConsumedQuota = int((float64(preConsumedInputTokens)*channelFactors.Input + float64(preConsumedOutputTokens)*channelFactors.Completion) * ratio)
	} else {
		if meta.ImagePriceRatio != 0 {
			modelPrice = modelPrice * meta.ImagePriceRatio
		}
		preConsumedQuota = int(modelPrice * common.QuotaPerUnit * groupRatioInfo.GroupRatio * channelFactors.Overall())
	}

	// check if free model pre-consume is disabled
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		// if model price or ratio is 0, do not pre-consume quota
		if priceCoefficientIsZero(groupRatioInfo, channelFactors) {
			preConsumedQuota = 0
			freeModel = true
		} else if usePrice {
			if modelPrice == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		} else {
			if modelRatio == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		}
	}

	priceData := types.PriceData{
		FreeModel:            freeModel,
		ModelPrice:           modelPrice,
		ModelRatio:           modelRatio,
		CompletionRatio:      completionRatio,
		GroupRatioInfo:       groupRatioInfo,
		UsePrice:             usePrice,
		CacheRatio:           cacheRatio,
		ImageRatio:           imageRatio,
		AudioRatio:           audioRatio,
		AudioCompletionRatio: audioCompletionRatio,
		CacheCreationRatio:   cacheCreationRatio,
		CacheCreation5mRatio: cacheCreationRatio5m,
		CacheCreation1hRatio: cacheCreationRatio1h,
		QuotaToPreConsume:    preConsumedQuota,
	}

	if common.DebugEnabled {
		logger.LogDebug(c, "model_price_helper result: %s", priceData.ToSetting())
	}
	info.PriceData = priceData
	return priceData, nil
}

// ModelPriceHelperPerCall 按次/按量计费的 PriceHelper (MJ、Task)
func ModelPriceHelperPerCall(c *gin.Context, info *relaycommon.RelayInfo) (types.PriceData, error) {
	groupRatioInfo := HandleGroupRatio(c, info)
	channelFactors := relaycommon.ResolveChannelPriceFactors(c, info)

	// 跟随计费：按跟随目标的价格/倍率计费，再乘以累计系数
	// （与 ModelPriceHelper 的 follow 语义保持一致，避免视频等按次任务报「价格未配置」）
	billingModel := info.OriginModelName
	coefficient := 1.0
	if targetModel, coef, isFollow := billing_setting.ResolveFollow(info.OriginModelName); isFollow {
		billingModel = targetModel
		coefficient = coef
	}

	modelPrice, success := ratio_setting.GetModelPrice(billingModel, true)
	usePrice := success
	var modelRatio float64

	if !success {
		defaultPrice, ok := ratio_setting.GetDefaultModelPriceMap()[billingModel]
		if ok {
			modelPrice = defaultPrice
			usePrice = true
		} else {
			var ratioSuccess bool
			var matchName string
			modelRatio, ratioSuccess, matchName = ratio_setting.GetModelRatio(billingModel)
			if !ratioSuccess {
				if priceCoefficientIsZero(groupRatioInfo, channelFactors) {
					// 价格系数为 0 时最终费用恒为 0，日志按 0 倍率展示
					modelRatio = 0
				} else if !info.UserSetting.AcceptUnsetRatioModel {
					return types.PriceData{}, modelPriceNotConfiguredError(matchName, info.UserId)
				}
			}
		}
	}

	// 跟随系数作用在目标价格/倍率上（未配置跟随时为 1，与旧公式等价）
	if usePrice {
		modelPrice *= coefficient
	} else {
		modelRatio *= coefficient
	}

	var quota int
	freeModel := false

	if usePrice {
		quota = int(modelPrice * common.QuotaPerUnit * groupRatioInfo.GroupRatio * channelFactors.Overall())
		if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
			if priceCoefficientIsZero(groupRatioInfo, channelFactors) || modelPrice == 0 {
				quota = 0
				freeModel = true
			}
		}
	} else {
		// 按量计费：以模型倍率的一半作为预扣额度
		quota = int(modelRatio / 2 * common.QuotaPerUnit * groupRatioInfo.GroupRatio * channelFactors.Overall())
		modelPrice = -1
		if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
			if priceCoefficientIsZero(groupRatioInfo, channelFactors) || modelRatio == 0 {
				quota = 0
				freeModel = true
			}
		}
	}

	priceData := types.PriceData{
		FreeModel:      freeModel,
		ModelPrice:     modelPrice,
		ModelRatio:     modelRatio,
		UsePrice:       usePrice,
		Quota:          quota,
		GroupRatioInfo: groupRatioInfo,
	}
	return priceData, nil
}

func HasModelBillingConfig(modelName string) bool {
	if _, ok := ratio_setting.GetModelPrice(modelName, false); ok {
		return true
	}
	if _, ok, _ := ratio_setting.GetModelRatio(modelName); ok {
		return true
	}
	if billing_setting.GetBillingMode(modelName) != billing_setting.BillingModeTieredExpr {
		// follow-configured models bill against their resolved target
		if _, _, ok := billing_setting.ResolveFollow(modelName); ok {
			return true
		}
		return false
	}
	expr, ok := billing_setting.GetBillingExpr(modelName)
	return ok && strings.TrimSpace(expr) != ""
}

func modelPriceHelperTiered(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta, groupRatioInfo types.GroupRatioInfo) (types.PriceData, error) {
	exprStr, ok := billing_setting.GetBillingExpr(info.OriginModelName)
	if !ok {
		return types.PriceData{}, fmt.Errorf("model %s is configured as tiered_expr but has no billing expression", info.OriginModelName)
	}
	return modelPriceHelperTieredWithExpr(c, info, promptTokens, meta, groupRatioInfo, exprStr)
}

// modelPriceHelperFollow 按跟随配置以目标模型计费，再乘以累计系数：
// 按次目标乘 model_price；按 Token 目标乘 model_ratio（cache/image/audio 等
// lane 均为相对倍率，随基础倍率一同被缩放）；tiered_expr 目标将系数包装进
// 表达式，随 BillingSnapshot 在结算时同样生效。
func modelPriceHelperFollow(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta, groupRatioInfo types.GroupRatioInfo, channelFactors dto.PriceFactors, targetModel string, coefficient float64) (types.PriceData, error) {
	if billing_setting.GetBillingMode(targetModel) == billing_setting.BillingModeTieredExpr {
		exprStr, ok := billing_setting.GetBillingExpr(targetModel)
		if !ok || strings.TrimSpace(exprStr) == "" {
			return types.PriceData{}, fmt.Errorf("模型 %s 跟随的目标模型 %s 为表达式计费但未配置表达式；Model %s follows %s which is configured as tiered_expr but has no billing expression",
				info.OriginModelName, targetModel, info.OriginModelName, targetModel)
		}
		if coefficient != 1 {
			// Keep any version prefix at the head of the string so
			// ParseExprVersion still applies to the wrapped expression.
			_, body := billingexpr.ParseExprVersion(exprStr)
			prefix := ""
			if body != exprStr {
				prefix = exprStr[:len(exprStr)-len(body)] // "v1:"
			}
			exprStr = fmt.Sprintf("%s(%s) * %s", prefix, body, strconv.FormatFloat(coefficient, 'f', -1, 64))
		}
		return modelPriceHelperTieredWithExpr(c, info, promptTokens, meta, groupRatioInfo, exprStr)
	}

	if targetPrice, usePrice := ratio_setting.GetModelPrice(targetModel, false); usePrice {
		if meta.ImagePriceRatio != 0 {
			targetPrice = targetPrice * meta.ImagePriceRatio
		}
		targetPrice *= coefficient
		preConsumedQuota := int(targetPrice * common.QuotaPerUnit * groupRatioInfo.GroupRatio * channelFactors.Overall())
		freeModel := false
		if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
			if priceCoefficientIsZero(groupRatioInfo, channelFactors) || targetPrice == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		}
		priceData := types.PriceData{
			FreeModel:         freeModel,
			ModelPrice:        targetPrice,
			ModelRatio:        0,
			UsePrice:          true,
			GroupRatioInfo:    groupRatioInfo,
			QuotaToPreConsume: preConsumedQuota,
		}
		info.PriceData = priceData
		return priceData, nil
	}

	targetRatio, success, matchName := ratio_setting.GetModelRatio(targetModel)
	if !success {
		if priceCoefficientIsZero(groupRatioInfo, channelFactors) {
			// 价格系数为 0 时最终费用恒为 0，日志按 0 倍率展示
			targetRatio = 0
		} else if !info.UserSetting.AcceptUnsetRatioModel {
			return types.PriceData{}, modelPriceNotConfiguredError(matchName, info.UserId)
		}
	}
	targetRatio *= coefficient
	completionRatio := ratio_setting.GetCompletionRatio(targetModel)
	cacheRatio, _ := ratio_setting.GetCacheRatio(targetModel)
	cacheCreationRatio, _ := ratio_setting.GetCreateCacheRatio(targetModel)
	cacheCreationRatio5m := cacheCreationRatio
	// 固定1h和5min缓存写入价格的比例
	cacheCreationRatio1h := cacheCreationRatio * claudeCacheCreation1hMultiplier
	imageRatio, _ := ratio_setting.GetImageRatio(targetModel)
	audioRatio := ratio_setting.GetAudioRatio(targetModel)
	audioCompletionRatio := ratio_setting.GetAudioCompletionRatio(targetModel)

	preConsumedInputTokens := common.Max(promptTokens, common.PreConsumedQuota)
	preConsumedOutputTokens := 0
	if meta.MaxTokens != 0 {
		preConsumedOutputTokens = meta.MaxTokens
	}
	ratio := targetRatio * groupRatioInfo.GroupRatio * channelFactors.Overall()
	// 渠道单项系数：估算输入/输出分别按对应项系数调整（未配置为 1，与旧公式等价）
	preConsumedQuota := int((float64(preConsumedInputTokens)*channelFactors.Input + float64(preConsumedOutputTokens)*channelFactors.Completion) * ratio)

	freeModel := false
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		if priceCoefficientIsZero(groupRatioInfo, channelFactors) || targetRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		}
	}

	priceData := types.PriceData{
		FreeModel:            freeModel,
		ModelPrice:           -1,
		ModelRatio:           targetRatio,
		CompletionRatio:      completionRatio,
		GroupRatioInfo:       groupRatioInfo,
		CacheRatio:           cacheRatio,
		ImageRatio:           imageRatio,
		AudioRatio:           audioRatio,
		AudioCompletionRatio: audioCompletionRatio,
		CacheCreationRatio:   cacheCreationRatio,
		CacheCreation5mRatio: cacheCreationRatio5m,
		CacheCreation1hRatio: cacheCreationRatio1h,
		QuotaToPreConsume:    preConsumedQuota,
	}

	if common.DebugEnabled {
		logger.LogDebug(c, "model_price_helper_follow result: model=%s target=%s coefficient=%.4f %s", info.OriginModelName, targetModel, coefficient, priceData.ToSetting())
	}
	info.PriceData = priceData
	return priceData, nil
}

func modelPriceHelperTieredWithExpr(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta, groupRatioInfo types.GroupRatioInfo, exprStr string) (types.PriceData, error) {
	estimatedCompletionTokens := 0
	if meta.MaxTokens != 0 {
		estimatedCompletionTokens = meta.MaxTokens
	}

	requestInput, err := ResolveIncomingBillingExprRequestInput(c, info)
	if err != nil {
		return types.PriceData{}, err
	}

	rawCost, trace, err := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{
		P:   float64(promptTokens),
		C:   float64(estimatedCompletionTokens),
		Len: float64(promptTokens),
	}, requestInput)
	if err != nil {
		return types.PriceData{}, fmt.Errorf("model %s tiered expr run failed: %w", info.OriginModelName, err)
	}

	// Expression coefficients are $/1M tokens prices; convert to quota the same way per-call billing does.
	quotaBeforeGroup := rawCost / 1_000_000 * common.QuotaPerUnit
	// 渠道价格系数（总系数 × 时间段系数）在表达式结果外层累乘
	channelFactors := relaycommon.ResolveChannelPriceFactors(c, info)
	preConsumedQuota := billingexpr.QuotaRound(quotaBeforeGroup * groupRatioInfo.GroupRatio * channelFactors.Overall())

	freeModel := false
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		if priceCoefficientIsZero(groupRatioInfo, channelFactors) {
			preConsumedQuota = 0
			freeModel = true
		}
	}

	exprHash := billingexpr.ExprHashString(exprStr)
	snapshot := &billingexpr.BillingSnapshot{
		BillingMode:               billing_setting.BillingModeTieredExpr,
		ModelName:                 info.OriginModelName,
		ExprString:                exprStr,
		ExprHash:                  exprHash,
		GroupRatio:                groupRatioInfo.GroupRatio,
		EstimatedPromptTokens:     promptTokens,
		EstimatedCompletionTokens: estimatedCompletionTokens,
		EstimatedQuotaBeforeGroup: quotaBeforeGroup,
		EstimatedQuotaAfterGroup:  preConsumedQuota,
		EstimatedTier:             trace.MatchedTier,
		QuotaPerUnit:              common.QuotaPerUnit,
		ExprVersion:               billingexpr.ExprVersion(exprStr),
	}
	info.TieredBillingSnapshot = snapshot
	info.BillingRequestInput = &requestInput

	priceData := types.PriceData{
		FreeModel:         freeModel,
		GroupRatioInfo:    groupRatioInfo,
		QuotaToPreConsume: preConsumedQuota,
	}

	logger.LogDebug(c, "model_price_helper_tiered result: model=%s preConsume=%d quotaBeforeGroup=%.2f groupRatio=%.2f tier=%s", info.OriginModelName, preConsumedQuota, quotaBeforeGroup, groupRatioInfo.GroupRatio, trace.MatchedTier)

	info.PriceData = priceData
	return priceData, nil
}
