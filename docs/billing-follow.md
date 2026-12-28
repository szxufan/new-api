# 跟随计费（Follow Billing）

## 功能概述

允许管理员为某个模型配置「跟随」另一个模型的计费：本模型不单独配置价格/倍率，而是按跟随目标的计费结果乘以累计系数结算。

典型场景：

- 新模型 `MiniMax-H3-Turbo` 与已定价的 `MiniMax-H3` 计费一致，直接跟随 `MiniMax-H3`（系数 `1`），无需重复配置价格；
- 新模型相对目标模型有溢价/折扣（如系数 `1.2` / `0.8`）。

## 配置结构

配置存储在全局配置 `billing_setting.billing_follow`（`setting/billing_setting/follow_billing.go`）：

```json
{
  "billing_setting.billing_follow": {
    "MiniMax-H3-Turbo": { "target_model": "MiniMax-H3", "coefficient": 1 }
  }
}
```

- `target_model`：跟随目标模型名（必填，留空视为未配置跟随）；
- `coefficient`：系数，`<= 0` 视为 `1.0`（与前端默认值一致）。

## 解析规则

`billing_setting.ResolveFollow(model)` 沿跟随链解析最终落点与累计系数：

- 支持链式跟随（A → B → C），系数逐级相乘；
- 自跟随、环、超过 5 跳（`maxFollowDepth`）的链路按未配置处理（`ok=false`），调用方回退到模型自身计费配置；
- 解析结果 `(target, coefficient, ok)` 供所有计费入口复用。

## 各计费链路的行为

| 链路 | 入口 | 行为 |
|---|---|---|
| 按 Token | `helper.ModelPriceHelper`（`relay/helper/price.go`） | 目标按次价格 × 系数；目标倍率 × 系数；目标 `tiered_expr` 将系数包装进表达式，结算重放同样生效 |
| 按次/任务（视频、MJ、Suno 等） | `helper.ModelPriceHelperPerCall` | 目标按次价格（含默认价格表）× 系数；否则目标倍率 × 系数（预扣一半）。**修复前该入口未解析跟随，配置了跟随的视频模型会报「价格未配置」** |
| 异步任务 token 重算 | `service.RecalculateTaskQuotaByTokens` | 目标倍率 × 系数（与提交期预扣公式一致） |
| 旧版视频任务轮询重算 | `controller.updateVideoSingleTask` | 同上，按目标倍率 × 系数重算 |
| 模型广场展示 | `model/pricing.go` | 展示目标价格/倍率 × 系数，并标记 `billing_mode = follow`、`follow_target`、`follow_coefficient`；能力与用途信息缺失时沿用目标模型 |
| 结算相对倍率 | `service/quota.go` `billingLookupModel` | 补全/缓存/音频等相对倍率查跟随目标模型；基础倍率/价格已在预扣时随系数缩放并冻结在 `PriceData` |

## 错误与放行规则

- 跟随目标未配置价格/倍率时，按未配置价格处理：管理员报「价格未配置」，普通用户报「尚未由管理员配置」；
- 开启自用模式（`GetModelRatio` 兜底倍率可用）、用户接受未设置倍率模型（`AcceptUnsetRatioModel`）、或价格系数为 0（分组倍率为 0 / 渠道总系数 × 时段系数为 0）时放行，后者日志按 0 倍率记录；
- 跟随配置本身不影响 `HasModelBillingConfig`（配置了有效跟随即视为有计费配置）。

## 测试

- `relay/helper/price_follow_test.go`：按 Token（价格/倍率/tiered_expr/未配置/环）、按次（价格目标、倍率目标、链式系数、未配置目标）、`HasModelBillingConfig`
- `setting/billing_setting/follow_billing_test.go`：`ResolveFollow` 解析规则
- `service/task_billing_test.go`：`RecalculateTaskQuotaByTokens` 跟随目标重算
