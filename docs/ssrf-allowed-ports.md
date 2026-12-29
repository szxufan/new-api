# SSRF 允许端口（allowed_ports）配置不生效修复

## 问题现象

在「系统设置 → 请求限制 / 安全 → SSRF 防护 → 允许端口」中加入 `8000` 并保存（界面提示保存成功），随后调用 `GET /v1/videos/:task_id/content` 仍返回：

```json
{"error":{"message":"request blocked: port 8000 is not allowed","type":"server_error"}}
```

## 根因

`fetch_setting.allowed_ports` 在后端是 `[]string`（`setting/system_setting/fetch_setting.go`），但前端把它当作数字数组处理：

1. `web/default/src/features/system-settings/request-limits/ssrf-section.tsx` 的 `parsePorts` 用 `Number.parseInt` 返回 `number[]`（修复后该函数移至 `request-limits/ssrf-ports.ts`）；
2. 提交时 `JSON.stringify([80,443,8080,8443,8000])` 发出 `[80,443,8080,8443,8000]`（数字数组）；
3. 后端 `setting/config/config.go` 的 `updateConfigFromMap` 用 `json.Unmarshal` 反序列化到 `[]string` 失败（`cannot unmarshal number into Go value of type string`），随后静默 `continue`；
4. `common.OptionMap` 在此之前已写入新值，因此 `/api/option/` 读回的仍是新值，页面看似保存成功，但内存中的 `system_setting.FetchSetting.AllowedPorts` 仍是旧的默认值 `["80","443","8080","8443"]`。

即使重启进程，`loadOptionsFromDatabase` 从数据库读回数字数组后同样反序列化失败，配置依然不生效。

`VideoProxy`（`controller/video_proxy.go`）在回源下载视频前调用 `common.ValidateURLWithFetchSetting` 做 SSRF 校验，其中 `SSRFProtection.isAllowedPort` 按端口白名单判定，于是 `:8000` 的视频源地址被拦成 403。

## 报错信息检查

以 `http://comfyui02.mylinkpi.cn:8000/output?...` 为例，该地址同时违反两项策略：端口 `8000` 不在白名单、域名解析到内网 `192.168.65.4`（默认 `allow_private_ip=false`、`apply_ip_filter_for_domain=true`）。

原实现只返回第一个失败原因（先检查端口，端口未放行时不会继续检查 IP），且日志只有 task ID 与错误文本，排查时容易误以为「加了端口就够」或「报了端口但其实是私网 IP」：

- 报错信息缺少当前生效配置（允许端口列表、`allow_private_ip` 状态）；
- 同时违规时只显示第一项，需要反复改配置才能看到全部原因；
- `VideoProxy` 拦截日志未记录被拦截的 URL 与当前 SSRF 配置。

修复后：

- `ValidateURL` 聚合全部违规项并附带上下文，例如：
  `port 8000 is not allowed (allowed ports: 80,443,8080,8443); private IP address not allowed: comfyui02.mylinkpi.cn resolves to 192.168.65.4 (allow_private_ip is false)`
- 端口放行但私网 IP 被拒时，只返回私网错误（`private IP address not allowed: ... (allow_private_ip is false)`）。
- `VideoProxy` 拦截日志记录脱敏后的 URL（`common.MaskSensitiveInfo`，`token` 等敏感 query 参数打码）与当前 SSRF 配置（`allowed_ports`、`allow_private_ip`、`apply_ip_filter_for_domain`）。

## 修复内容

### 后端

- `common/ssrf_protection.go`
  - `SSRFProtection` 新增 `AllowedPortSpecs []string` 保存原始端口配置，用于错误提示（保留 `8000-9000` 这类范围写法，避免展开后冗长）。
  - `ValidateURL` 改为收集全部违规项后一次返回（`joinViolations`），端口错误附带 `(allowed ports: ...)`，私网 IP 错误附带 `(allow_private_ip is false)`；IP 分支与域名分支的私网判定统一为 `isPrivateIP(ip) && !AllowPrivateIp`。
- `controller/video_proxy.go`
  - SSRF 拦截日志补充脱敏 URL 与当前 SSRF 配置，便于直接定位。
- `setting/config/config.go`
  - `updateConfigFromMap` 的切片与结构体分支：均先反序列化到临时值，解析成功才写回，失败时不覆盖原值（避免混合非法 JSON 部分覆盖原配置）。
  - 目标为字符串切片且 `json.Unmarshal` 失败时，使用 `parseStringSliceLoose` 宽松解析（兼容数字/布尔标量数组并转为字符串，数字按原值输出，不产生科学计数法）；对象、数组、`null` 等非标量元素仍拒绝并保留原值。
  - 新增 `logConfigFieldParseError`：`bool` / 整型 / 无符号整型 / 浮点 / 指针 / map / 切片与结构体字段解析失败时统一输出 `SysError` 日志，不再静默丢弃。
  - 已保存为数字数组的历史数据（如 `[80,443,8080,8443,8000]`）在修复后重启或下一次 `loadOptionsFromDatabase` 同步时即可正确加载为 `["80","443","8080","8443","8000"]`。
- `controller/option.go`
  - 新增 `normalizeOptionValue`：`/api/option/` 更新接口收到数组/对象等复杂值时用 `common.Marshal` 序列化为 JSON 字符串，不再用 `fmt.Sprintf("%v")` 产出 `[80 443]` 这类非 JSON 文本；`nil` 转为空字符串。

### 前端

- `web/default/src/features/system-settings/request-limits/ssrf-ports.ts`（新增）
  - `parsePorts` 抽为独立纯函数并返回 `string[]`，按逗号拆分并 trim，仅保留 `数字` 或 `数字-数字` 形式的条目且端口在 `1-65535` 范围内、范围起始不大于结束（保留 `8000-9000` 这类端口范围，后端 `parsePortRanges` 原生支持，超范围会导致后端校验报错并拒绝所有请求）。
- `web/default/src/features/system-settings/request-limits/ssrf-section.tsx`
  - 改为从 `./ssrf-ports` 导入 `parsePorts`；提交时 `JSON.stringify` 得到字符串数组 `["80","443",...]`，与后端 `[]string` 一致。
- `web/default/src/features/system-settings/types.ts`
  - `SecuritySettings['fetch_setting.allowed_ports']` 由 `number[]` 改为 `string[]`。

## 同类问题排查

已核对所有通过 `config.GlobalConfig.Register` 注册的配置结构体字段与前端提交格式，除 `allowed_ports` 外未发现其他类型不匹配：

| 字段 | 后端类型 | 前端提交 | 结论 |
|---|---|---|---|
| `fetch_setting.domain_list` / `ip_list` | `[]string` | `string[]`（按行拆分） | 一致 |
| `fetch_setting.allowed_ports` | `[]string` | 原为 `number[]` | **已修复** |
| `payment_setting.amount_options` | `[]int` | 数字数组 JSON | 一致 |
| `payment_setting.amount_discount` | `map[int]float64` | JSON 对象（数字字符串 key） | Go 支持解析，一致 |
| `channel_affinity_setting.rules` | `[]ChannelAffinityRule` | `AffinityRule[]`（`model_regex` 等均为 `string[]`） | 一致 |
| `global.thinking_model_blacklist`、`gemini.supported_imagine_models`、`claude.model_headers_settings`、`mcp_setting.*`、`billing_setting.*`、`tool_price_setting.prices`、`console_setting.*` | 切片 / map / struct | JSON 文本字符串 | 由后端按结构解析，一致 |
| `group_ratio_setting.*` | `*types.RWMap` | JSON 对象 | 已实现 `MarshalJSON`/`UnmarshalJSON`，一致 |
| 其余标量字段（bool / int / float / string） | 标量 | 字符串 / 数字 / 布尔 | 一致 |

前端仅 `ssrf-section.tsx` 存在 `Array.isArray(value) ? JSON.stringify(value) : value` 的数组提交方式，其余页面均以字符串、数字或布尔提交。

## 测试

- 后端 `common/ssrf_protection_test.go`：`TestValidateURLWithFetchSetting_AllowedPorts`（默认端口拒绝、显式端口/范围放行、空列表放行、非法端口配置、端口与私网 IP 同时违规时聚合报告、端口放行后仅报私网 IP、允许私网后通过）。
- 后端 `setting/config/config_test.go`：`TestUpdateConfigFromMap_StringSliceAcceptsNumericArray`、`TestUpdateConfigFromMap_StringSliceAcceptsStringArray`、`TestUpdateConfigFromMap_StringSliceKeepsValueOnUnsupportedElements`、`TestUpdateConfigFromMap_StringSliceKeepsValueOnMixedInvalidArray`、`TestUpdateConfigFromMap_StringSliceEmptyArray`、`TestUpdateConfigFromMap_StructKeepsValueOnPartialInvalid`、`TestUpdateConfigFromMap_StructValidJSONUpdates`、`TestParseStringSliceLoose`。
- 后端 `controller/option_test.go`：`TestNormalizeOptionValue`。
- 前端 `web/default/src/features/system-settings/request-limits/ssrf-section.test.ts`：`parsePorts` 输出字符串数组、保留端口范围、过滤非法项与超范围端口、空输入。
