# 阿里云百炼 HappyWan 视频生成适配

## 背景

HappyWan 是阿里云百炼（Model Studio）的**全能参考视频生成模型**，支持文生视频、图生视频（首帧/尾帧/首尾帧）、参考生视频（图/视频/音频混合）、视频编辑与视频延长，最长 45 秒。模型系列：

| 模型 | 说明 |
|---|---|
| `happywan` | 标准版 |
| `happywan-prime` | 优速版（更快，能力对齐标准版） |
| `happywan-prime-us` | 优速版（-us 变体，地域以模型广场为准） |

该接口在协议层面与万相视频生成**完全同构**——同一个提交端点、同一个查询端点、同一套状态枚举，差异仅在请求体字段语义。因此本次适配**不新增渠道类型、不新增 TaskAdaptor、不新增路由**，只在现有阿里云渠道的视频任务适配器 `relay/channel/task/ali/` 内新增一个请求转换分支（`convertHappyWanRequest`）、参数字段与计费档位，并实现按实际用量的完成期差额结算。

上游文档：<https://docs.bailian.console.aliyun.com/zh/model-studio/happywan-video-generation-api-reference>

客户端使用标准 OpenAI 视频端点，与万相、可灵、豆包等渠道完全一致：

| 操作 | 端点 |
|---|---|
| 提交任务 | `POST /v1/videos` |
| 查询任务 | `GET /v1/videos/{task_id}` |
| 视频代理 | `GET /v1/videos/{task_id}/content` |
| Playground | `POST /pg/videos` / `GET /pg/videos/{task_id}` |

## 复用的协议环节（零改动）

| 环节 | HappyWan | 现有实现 |
|---|---|---|
| 提交 | `POST {base}/api/v1/services/aigc/video-generation/video-synthesis` | `BuildRequestURL` |
| 请求头 | `Authorization: Bearer` + `Content-Type: application/json` + `X-DashScope-Async: enable` | `BuildRequestHeader` |
| 查询 | `GET {base}/api/v1/tasks/{task_id}` | `FetchTask` |
| 提交响应 | `output.task_id` / `output.task_status`，失败为顶层 `code` / `message` | `AliVideoResponse` + `DoResponse` |
| 状态枚举 | `PENDING` / `RUNNING` / `SUCCEEDED` / `FAILED` / `CANCELED` / `UNKNOWN` | `ParseTaskResult` + `convertAliStatus` |
| 结果地址 | `output.video_url`（MP4/H.264 直链） | `TaskInfo.Url` |
| OpenAI 转换 | — | `ConvertToOpenAIVideo` |

## 与万相3.0 的差异

HappyWan 与万相3.0 同为全能参考模型（`input.media[]` 素材数组），但：

| | HappyWan | 万相3.0 |
|---|---|---|
| 素材 type | 5 种全支持（含 `last_frame` / `reference_video` / `reference_audio`，已对照官方文档核实） | 仅映射首帧与参考图（其余 type 待核实） |
| 任务类型 | `parameters.reference_task_type`：`auto` / `reference` / `edit` / `extend` | 无此参数 |
| 时长 | 2-45 秒或 `-1` 智能时长（**默认 -1**） | 2-30 秒或 `-1`（默认 5） |
| 宽高比 | 另支持 `21:9` | 无 `21:9` |
| 额外参数 | `return_last_frame`（无水印尾帧 JPEG）、`output_format`（mp4/mov） | 无 |
| 素材上限 | 首/尾帧各 1、参考图 50、参考视频 10、参考音频 10，总数 70 | 无明确上限 |

`AliVideoParameters` 为此新增 `ReferenceTaskType` / `ReturnLastFrame`（`*bool`，保留显式 false）/ `OutputFormat` 三个字段（均 `omitempty`，其他模型序列化不变，且自动接入 metadata 逃生通道）。

## 素材映射规则

`input_reference` 在 `ValidateMultipartDirect` 阶段已被并入 `images`，映射经统一解析层 `relaycommon.BuildMediaPlan`（`happyWanMediaPlanOptions`）：

| 输入 | 映射结果 | 生成场景 |
|---|---|---|
| 无图 | `media` 省略 | 文生视频 |
| 1 张图 | `[{first_frame}]` | 图生视频-首帧 |
| 2 张图 | 全部 `reference_image` | 参考生视频（与万相3.0 一致，§9 决策） |
| ≥3 张图 | 全部 `reference_image` | 参考生视频 |
| `metadata.first_frame_image` / `last_frame_image` | `first_frame` / `last_frame` | 首帧/尾帧/首尾帧生视频 |
| `metadata.reference_images` / `reference_videos` / `reference_audios` | `reference_image` / `reference_video` / `reference_audio` | 多模态参考生视频 |

数量上限（超出按顺序保留靠前者）：首帧 1、尾帧 1、参考图 50、参考视频 10、参考音频 10、**总数 70**。

需要首尾帧语义时请用具名键（2 张图的隐式推导是「2 个参考图」而非首尾帧）。

### 互斥降级

HappyWan 规定 `first_frame` / `last_frame` 与 `reference_*` **互斥，不可混用**。客户端同时传入时，后端**自动降级为参考生视频模式**（首尾帧降级为参考图，保留素材优先，与万相3.0 策略一致），并写一条系统日志：

```
video media plan: first_frame/last_frame downgraded to reference images (model=happywan)
```

不返回 400，避免中断请求。

## 参数自动收敛

### reference_task_type

| 场景 | 取值 |
|---|---|
| 文生 / 图生视频（含首尾帧） | 省略（上游默认 `auto`，文档要求必须为 auto） |
| 存在参考素材（图/视频/音频）且无显式值 | `reference`（文档示例口径） |
| `metadata.parameters.reference_task_type=edit` | `edit`，并强制 `ratio=adaptive`、`duration=-1`（文档约束） |
| `metadata.parameters.reference_task_type=extend` | `extend`，并强制 `ratio=adaptive`（文档约束；素材应仅为 reference_video，由上游校验） |

edit / extend **只能**经 metadata 显式指定（模型名不编码模式，与 HappyHorse 的变体命名不同）。metadata 覆盖发生在分支转换之后，客户端显式值最终优先。

### resolution

优先级：`metadata.parameters.resolution` → `size` 推导 → 默认 `1080P`（文档默认，**显式设置**使计费档位可见）。

| 输入 `size` | 结果 |
|---|---|
| `480P` / `720P` / `1080P` | 对应档位 |
| 像素尺寸（如 `1920*1080`、`1280x720`） | 按长边判档（复用 `sizeToWan3Resolution`） |
| 比例串（含 `:`） | 不决定档位，回落默认 `1080P` |

### ratio

官方支持：`adaptive`（上游默认）/ `21:9` / `16:9` / `4:3` / `1:1` / `3:4` / `9:16`。

- 比例串或 `adaptive` 直接透传；像素尺寸经 `sizeToHappyWanRatio` 换算为最接近的官方比例
- 未指定时留空（上游默认 `adaptive`）
- edit / extend 强制 `adaptive`

### duration

| 输入 | 结果 |
|---|---|
| `<= 0`（含未指定与 `-1`） | `-1`（智能时长，文档默认） |
| `< 2` | `2` |
| `2` ~ `45` | 原值 |
| `> 45` | `45` |

`duration` 为 0 时回落读取 `seconds` 字段（OpenAI 视频 API 用 `seconds` 表达时长）。edit 模式恒为 `-1`。

### 不输出的字段

HappyWan 未文档化的参数**一律不设置**（依赖 `omitempty` 省略）：`parameters.size`、`parameters.prompt_extend`、`parameters.seed`、`input.img_url`、`input.first_frame_url`、`input.last_frame_url`、`input.audio_url`、`input.negative_prompt`、`input.template`、`input.video_url`。

`audio`（默认 true）、`watermark`（默认 false）、`return_last_frame`（默认 false）、`output_format`（默认 mp4）未指定时不输出，与上游默认一致；可经 `metadata.parameters.*` 显式指定。

`prompt` **不做截断**：超过 25000 字符交由上游报错，避免静默篡改用户输入。

## metadata 逃生通道

`convertToAliRequest` 在分支转换**之后**统一用 `metadata` 覆盖请求体（并禁止改写 `model`，防止计费绕过）：

```json
{
  "model": "happywan",
  "prompt": "把视频中的背景换成雪山，保持人物动作不变",
  "metadata": {
    "parameters": { "reference_task_type": "edit" },
    "input": {
      "media": [{ "type": "reference_video", "url": "https://example.com/src.mp4" }]
    }
  }
}
```

- `metadata.input.media`：**原样透传，优先级最高**，可精确指定任意素材组合
- `metadata.parameters.*`：字段级合并，只覆盖出现的键（含新增的 `reference_task_type` / `return_last_frame` / `output_format`）
- `metadata.model`：会被拒绝（`can't change model with metadata`）

## 计费

### 提交期预扣（EstimateBilling）

| key | 取值 |
|---|---|
| `seconds` | 收敛后的 `duration`；**智能时长（-1）按名义秒数 5 预扣**（`happyWanNominalSeconds`） |
| `resolution-480P` | `1` |
| `resolution-720P` | `2` |
| `resolution-1080P` | `4` |

档位表按 `aliReq.Model` **精确匹配**，三个模型名各登记一条（`happyWanResolutionRatios`）。

> **倍率为相对档位，需按实际价格校准**：官方 API 文档无价格表。基础模型倍率应按 `480P` 档定价，`720P` / `1080P` 分别取 2 / 4 倍。上线前请对照百炼控制台模型市场的实际单价调整 `happyWanResolutionRatios`。

### 完成期差额结算（AdjustBillingOnComplete，仅 happywan）

智能时长的实际时长由模型决定，edit / extend 模式**输入视频也计费**（`usage.duration` 为输入+输出之和），预扣无法准确反映实际消耗。因此 ali TaskAdaptor 覆写了 `AdjustBillingOnComplete`（此前全部适配器均为 no-op）：

1. 轮询器在结算前已把最新上游响应写入 `task.Data`（`service/task_polling.go`），从中解析 `usage.duration`（`dto.StringValue` 兼容数字/字符串，**支持非整数秒**——edit 输出可能为非整数）与 `usage.SR`。
2. 以提交期 `BillingContext` 快照重算：`base = ModelRatio/2 × QuotaPerUnit × GroupRatio`，`seconds` 替换为实际时长；`usage.SR`（如 `720`）可解析为已知档位时替换提交期估算的分辨率倍率，否则沿用。
3. 返回值**不含渠道价格系数**（由 `settleTaskBillingOnComplete` 统一叠加），经 `RecalculateTaskQuota` 多退少补。倍率按键排序固定乘法顺序，避免浮点舍入差异。

门槛与边界：

- **仅 happywan 系列生效**（按 `BillingContext.OriginModelName` 或 `Properties.UpstreamModelName` 判定，覆盖模型映射）；万相 / HappyHorse / MiniMax 保持「预扣即最终」现状不变。
- **固定价格模型（`PerCallBilling=true`）整体跳过轮询结算**，保持管理员按次定价语义。**要启用实际时长结算，请为 happywan 配置倍率（model ratio）而非固定价格。**
- 无 usage / duration ≤ 0 / 解析失败 → 返回 0，保持预扣。
- 任务失败不走此钩子，由独立的 `RefundTaskQuota` 全额退款。

### 顺带修复的既有缺陷

`convertWanRequest`（wan2.x 兜底分支）的 `req.Seconds` 解析 `if err != nil` 写反，导致合法 `seconds` 字符串被忽略、解析失败才赋值。已修正为 `err == nil`（`TestConvertWanRequest_SecondsParsing` 回归锚点）。

## 已知限制

1. **prompt 必填**：共享校验层 `ValidateMultipartDirect` 要求 prompt 非空，比上游「prompt 与 media 至少填一个」更严格。纯素材无提示词的请求会被 400 拒绝。
2. **前端调试台无 `21:9` 选项**：通用比例列表未含 21:9，API 客户端可经 `size: "21:9"` 或 `metadata.parameters.ratio` 使用。时长上限（45 秒）与图片上限（50 张）已按模型族适配（`getVideoDurationMax` / `getVideoImageMax`）。
3. **万相3.0 智能时长少计费现状不在本次范围**：wan3.0 的 `-1` 仍被 `AddOtherRatio` 丢弃（按 1 秒计费且无结算），结算机制仅对 happywan 生效。
4. `task_id` 与结果 URL 均 **24 小时有效**，超时后查询返回 `UNKNOWN`，需及时转存。
5. 查询接口默认 RPS 为 20；本项目后台轮询间隔 15 秒且渠道内任务间 sleep 1 秒，正常不会触限。
6. 模型需先在百炼控制台开通并授权，且模型、Endpoint URL、API Key 必须同地域。

## 部署配置

HappyWan **仅支持业务空间专属域名**，不能使用默认的 `https://dashscope.aliyuncs.com`。渠道 base URL 必须配成：

```
https://{WorkspaceId}.{region}.maas.aliyuncs.com
```

地域含 `cn-beijing`、`ap-southeast-1`、`ap-northeast-1`、`eu-central-1`、`us-east-1`、`cn-hongkong`。`{WorkspaceId}` 为百炼业务空间 ID。渠道密钥填该地域的 DashScope API Key。

渠道模型列表中登记 `happywan` / `happywan-prime` / `happywan-prime-us`（已加入 `relay/channel/task/ali/constants.go` 的 `ModelList`），并**建议配置倍率价格**以启用实际时长差额结算（见「计费」）。

## 验证方式

文生视频（智能时长）：

```bash
curl -X POST http://localhost:3000/v1/videos \
  -H "Authorization: Bearer $NEW_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "happywan",
    "prompt": "无人机航拍雪山日出，云海翻涌",
    "size": "16:9"
  }'
```

图生视频（首帧）：

```bash
curl -X POST http://localhost:3000/v1/videos \
  -H "Authorization: Bearer $NEW_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "happywan-prime",
    "prompt": "让图片中的人物动起来，头发被微风吹动",
    "input_reference": "https://example.com/portrait.png",
    "duration": 5
  }'
```

视频编辑（metadata 指定 edit 模式）：

```bash
curl -X POST http://localhost:3000/v1/videos \
  -H "Authorization: Bearer $NEW_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "happywan",
    "prompt": "把背景换成雪山",
    "metadata": {
      "parameters": { "reference_task_type": "edit" },
      "reference_videos": ["https://example.com/src.mp4"]
    }
  }'
```

排障要点：

- 提交响应头 `X-New-Api-Other-Ratios`：智能时长应含 `seconds: 5`（名义预扣）与 `resolution-1080P: 4`。
- 任务完成后消费日志出现「adaptor计费调整」差额结算记录（多退少补）；任务详情 `PollRecord` 记录每轮轮询的原始请求与响应（含 usage）。

## 测试

`relay/channel/task/ali/adaptor_test.go` 中的 HappyWan 用例：

```bash
go test ./relay/channel/task/ali/... -run HappyWan -v
```

覆盖：模型识别（大小写/变体）、文生默认值（1080P / -1 / 无 prompt_extend）、单图首帧与 input_reference 归一、多图参考 + reference_task_type、具名首尾帧、混合参考素材（图/视频/音频）、互斥降级、数量上限截断（50/10/10）、edit/extend 约束、size 映射（21:9/像素/档位）、时长归一表、metadata 逃生通道（含 return_last_frame 显式 false）、分支路由与模型映射、metadata 改写 model 被拒、计费档位、智能时长名义预扣（及非 happywan 不受影响）、完成期结算（实际用量/小数秒/SR 换档/无 usage/按次计费/非 happywan/失败态/模型映射）。