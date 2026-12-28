# X-Served-By 响应头适配（上游模型）

本文档说明对上游 `X-Served-By` 响应头的适配：当部分渠道在请求模型与实际服务模型不一致时返回该响应头，网关会记录并在使用日志界面展示「上游模型」。

## 背景

部分渠道在请求模型与实际上游服务模型不一致时，会通过响应头 `X-Served-By` 告知实际提供服务的模型名。例如：

- 请求模型 `gpt-4o`，渠道未配置模型映射，上游实际返回 `X-Served-By: gpt-4o-2024-11-20`；
- 渠道模型映射 `gpt-4o -> gpt-4o-2024-08-06`，上游实际返回 `X-Served-By: gpt-4o-2024-11-20`。

使用日志中已有的「实际模型」仅反映渠道模型映射后的请求模型（`other.upstream_model_name`），无法体现上游实际服务的模型，因此新增「上游模型」字段。

## 采集与过滤

在 `relay/channel/api_request.go` 的 `doRequest` 中，收到上游响应后读取 `X-Served-By` 响应头（常量 `common.UpstreamServedByHeader`），调用 `RelayInfo.SetServedByModel`：

- 去除首尾空白；空值不覆盖已记录的值；
- 若 `X-Served-By` 与当前请求模型一致（等于 `RelayInfo.OriginModelName` 或模型映射后的 `RelayInfo.UpstreamModelName`），则清除已记录值、不写入日志，避免重复展示；
- 否则记录到 `ChannelMeta.ServedByModel`。

每次请求尝试开始时 `InitChannelMeta` 会重建 `ChannelMeta`，因此重试/切换渠道不会残留上一次尝试的 `X-Served-By`。虚拟模型分支通过 `inheritBranchModelInfo` 继承分支渠道的 `ChannelMeta`，也会一并继承上游模型。

> 生效范围：所有经过 `relay/channel` 的 `doRequest` 发出的 HTTP 请求（`DoApiRequest`、`DoFormRequest`、`DoTaskApiRequest` 等）。WebSocket 握手以及渠道内直接使用 `http.Client` 的辅助请求（如模型列表拉取、文件上传、异步轮询）不在此范围内。

## 日志记录

日志 `other` 中新增字段 `served_by_model`（仅在与当前请求模型不一致时写入）：

- 消费日志：`service.GenerateTextOtherInfo` 调用 `AppendServedByModelInfo`，覆盖文本、Claude、音频、实时、嵌入等走该入口的请求；
- 错误日志：`controller.recordFinalErrorLog` 在渠道匹配时调用 `AppendServedByModelInfo`；
- 任务提交消费日志：`service.LogTaskConsumption` 调用 `AppendServedByModelInfo`；
- 任务退款/差额日志：`model.InitTask` 将值持久化到 `task.Properties.ServedByModel`（JSON 字段 `served_by_model`），`service.taskBillingOther` 再写入日志 `other.served_by_model`。

非管理员用户在通用日志中不可见上游模型信息：`model.formatUserLogs` 会删除 `is_model_mapped`、`upstream_model_name` 与 `served_by_model`。

## 向客户端返回 X-Served-By

当请求模型与实际模型不一致时，网关还可以通过响应头 `X-Served-By` 告诉客户端真实模型。该能力需同时满足两个条件：

1. 请求使用的 API 密钥属于管理员用户（`user.Role >= RoleAdminUser`，由 `SetupContextForToken` 校验并写入 `ContextKeyTokenReturnXServedBy`）；
2. 该 API 密钥在密钥设置中开启「返回 X-Served-By 响应头」（`tokens.return_x_served_by`，默认关闭，API 密钥粒度）。

响应头取值（`service.ResolveXServedByModel`）：

- 仅返回渠道模型映射后的「实际模型」（`UpstreamModelName`，需 `IsModelMapped=true`；虚拟模型分支为分支目标模型，通过 `ClientModelName != OriginModelName` 识别）；
- 上游返回的 `X-Served-By` 仅用于使用日志记录（`other.served_by_model` / 「上游模型」），不会返回给客户端；上游同名响应头也不会被自动透传（`ShouldCopyUpstreamHeader` 与视频代理均跳过 `X-Served-By`）；
- 与客户端请求模型（`ClientModelName`；普通请求即 `OriginModelName`，虚拟模型分支为虚拟模型名）一致时不返回该响应头；未开启开关、非管理员密钥或模型一致时会清除该响应头。

时序：`InitChannelMeta` 在每次请求尝试开始时清除旧响应头；`ModelMappedHelper` 与 `doRequest` 发送前按模型映射结果写入；`doRequest` 收到上游响应后仍按映射后的实际模型刷新（非 2xx/请求失败时清除）。虚拟模型分支通过 `ClientModelName` 记录客户端原始请求模型，并在 `raceWriter`/聚合分支上设置该响应头。

## 前端展示

- 模型列徽章：`formatModelName` 解析 `other.served_by_model` 为 `servedByModel`；`ModelBadge` 在存在「实际模型」或「上游模型」时展示路由图标与浮层，浮层中按需显示「请求模型」「实际模型」「上游模型」；
- 日志详情弹窗：`DetailsDialog` 的「模型映射」区块（仅管理员可见）按需显示「请求模型」「实际模型」「上游模型」；
- 任务日志详情弹窗：`TaskDetailsDialog` 按需显示「上游模型」；
- 前端同时做防御性过滤：`served_by_model` 为空、与日志模型名相同或与实际模型相同时不展示；
- API 密钥设置（高级设置）新增「返回 X-Served-By 响应头」开关，对应 `return_x_served_by`（默认关闭）。

## i18n

六语言新增文案键：

- `Upstream Model`（详情/任务详情标签）
- `Upstream Model:`（模型徽章浮层标签）
- `Return X-Served-By Header`（API 密钥设置开关标签）
- `When the requested model differs from the actual model, return the actual model in the X-Served-By response header (only effective for admin users' API keys)`（开关说明）

## 相关代码与测试

- 后端采集与模型：`common/constants.go`、`relay/common/relay_info.go`（`ChannelMeta.ServedByModel`、`RelayInfo.ClientModelName`、`RelayInfo.SetServedByModel`）、`relay/channel/api_request.go`
- 后端日志：`service/log_info_generate.go`（`AppendServedByModelInfo`）、`controller/relay.go`、`service/task_billing.go`、`model/task.go`、`model/log.go`
- 客户端响应头：`model/token.go`（`ReturnXServedBy`）、`controller/token.go`、`middleware/auth.go`（管理员 + 密钥开关校验）、`service/x_served_by.go`（`ResolveXServedByModel`、`SetXServedByHeader`）、`relay/helper/model_mapped.go`、`service/http.go`、`controller/video_proxy.go`、`relay/virtual_handler.go`
- 前端：`web/default/src/features/usage-logs/types.ts`、`lib/format.ts`、`components/model-badge.tsx`、`components/columns/common-logs-columns.tsx`、`components/dialogs/details-dialog.tsx`、`components/dialogs/task-details-dialog.tsx`、`features/keys/types.ts`、`features/keys/lib/api-key-form.ts`、`features/keys/components/api-keys-mutate-drawer.tsx`
- 测试：
  - `relay/common/relay_info_test.go`：`TestRelayInfoSetServedByModel`
  - `relay/channel/api_request_served_by_test.go`：`TestDoRequestCapturesXServedByModel`
  - `relay/helper/model_mapped_served_by_test.go`：`TestModelMappedHelperSetsXServedByHeader`
  - `service/log_info_generate_test.go`：`TestGenerateTextOtherInfoIncludesServedByModel`、`TestAppendServedByModelInfo`
  - `service/x_served_by_test.go`：`TestResolveXServedByModel`、`TestSetXServedByHeader`
  - `service/http_headers_test.go`：`TestShouldCopyUpstreamHeaderSkipsXServedBy`、`TestIOCopyBytesGracefullyDoesNotCopyUpstreamXServedBy`
  - `middleware/token_x_served_by_test.go`：`TestSetupContextForTokenReturnXServedByRequiresAdmin`
  - `controller/token_test.go`：`TestTokenReturnXServedByPersisted`
  - `service/task_billing_test.go`：`TestTaskBillingOtherIncludesServedByModel`、`TestLogTaskConsumptionIncludesServedByModel`
  - `model/log_format_test.go`、`model/task_served_by_test.go`
  - `controller/relay_error_log_test.go`
  - `relay/virtual_handler_test.go`
  - 前端：`format.test.ts`、`details-dialog.test.tsx`、`model-badge.test.tsx`、`task-details-dialog.test.tsx`、`features/keys/lib/api-key-form.test.ts`
