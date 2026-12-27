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
import { z } from 'zod'

// ============================================================================
// Channel Schema & Types
// ============================================================================

export const channelInfoSchema = z.object({
  is_multi_key: z.boolean().default(false),
  multi_key_size: z.number().default(0),
  multi_key_status_list: z.record(z.string(), z.number()).optional(),
  multi_key_disabled_reason: z.record(z.string(), z.string()).optional(),
  multi_key_disabled_time: z.record(z.string(), z.number()).optional(),
  multi_key_rate_limited_until: z.record(z.string(), z.number()).optional(),
  multi_key_polling_index: z.number().default(0),
  multi_key_mode: z.enum(['random', 'polling']).default('random'),
  disable_429_ban: z.boolean().default(false), // 是否禁用429自动限流；true=跳过限流走正常重试
})

export type ChannelInfo = z.infer<typeof channelInfoSchema>

export const channelSchema = z.object({
  id: z.number(),
  type: z.number(),
  key: z.string(),
  openai_organization: z.string().nullish(),
  test_model: z.string().nullish(),
  status: z.number(), // 1: enabled, 0: manual disabled, 2: auto disabled
  name: z.string(),
  weight: z.number().nullish(),
  created_time: z.number(),
  test_time: z.number(),
  response_time: z.number(), // in milliseconds
  base_url: z.string().nullish(),
  other: z.string().default(''),
  balance: z.number().default(0), // in USD
  balance_updated_time: z.number(),
  // 周期重置余额配置：next_time 为空或 <=0 表示未启用
  balance_reset_amount: z.number().nullish(), // 重置目标金额（USD，绝对值）
  balance_reset_period_days: z.number().nullish(), // 重置周期（天）
  balance_reset_next_time: z.number().nullish(), // 下次重置时间（unix 秒）
  // 重置余额时是否同时将消耗额度（含共享本渠道余额的渠道）清零
  balance_reset_used_quota: z.boolean().nullish(),
  // 共享余额目标渠道 ID：>0 时计费扣减重定向到目标渠道，null/0 表示未启用
  balance_share_channel_id: z.number().nullish(),
  models: z.string().default(''),
  group: z.string().default('default'),
  group_blacklist: z.string().nullish(), // 用户分组黑名单，逗号分隔
  used_quota: z.number().default(0),
  affinity_count: z.number().default(0), // 当前亲和性缓存条目数（后端列表接口回填）
  model_mapping: z.string().nullish(),
  // 工具调用降级映射：{"模型名": "解析模型名"}，命中的模型走 prompt 注入 + 解析模型提取工具调用
  model_parser_mapping: z.string().nullish(),
  status_code_mapping: z.string().nullish(),
  priority: z.number().nullish(),
  auto_ban: z.number().nullish(),
  retry_times: z.number().nullish(), // 渠道专属重试次数：0=使用全局，-1=禁止重试，N>0=覆盖
  other_info: z.string().default(''),
  tag: z.string().nullish(),
  setting: z.string().nullish(),
  param_override: z.string().nullish(),
  header_override: z.string().nullish(),
  time_windows: z.string().nullish(), // 定时开启时段 JSON 数组 [{"start":"22:00","end":"08:00"}]
  remark: z.string().default(''),
  max_input_tokens: z.number().default(0),
  channel_info: channelInfoSchema.default({
    is_multi_key: false,
    multi_key_size: 0,
    multi_key_polling_index: 0,
    multi_key_mode: 'random',
    disable_429_ban: false,
  }),
  settings: z.string().default('{}'), // other_settings JSON
})

export type Channel = z.infer<typeof channelSchema>

// ============================================================================
// Channel Time Window Types (scheduled on/off)
// ============================================================================

export interface ChannelTimeWindow {
  start: string // HH:mm
  end: string // HH:mm，早于 start 表示跨天（次日）
}

// ============================================================================
// Channel Price Factor Types (总/单项/时间段价格系数)
// ============================================================================

export interface ChannelPriceTimeWindow {
  start: string // HH:mm
  end: string // HH:mm，早于 start 表示跨天（次日）
  ratio: number // 该时段价格系数（>= 0，0=免费）
}

export interface ChannelPriceSettings {
  total?: number // 总价格系数
  input?: number // 输入
  completion?: number // 补全
  cache_read?: number // 缓存读
  cache_write?: number // 缓存写
  image_input?: number // 图像输入
  audio_input?: number // 音频输入
  audio_output?: number // 音频输出
  time_windows?: ChannelPriceTimeWindow[] // 时间段系数（按顺序取第一个命中）
}

// ============================================================================
// Channel Settings Types
// ============================================================================

export interface ChannelSettings {
  force_format?: boolean
  thinking_to_content?: boolean
  proxy?: string
  pass_through_body_enabled?: boolean
  system_prompt?: string
  system_prompt_override?: boolean
  response_detection?: ResponseDetection
  anti_cache_test?: boolean
  anti_cache_retry_enabled?: boolean
  anti_cache_retry_content?: string
  price?: ChannelPriceSettings
}

export interface ResponseDetection {
  enabled?: boolean
  keywords?: string[]
  max_retries?: number
  on_hit?: 'retry' | 'abort'
  treat_empty_as_hit?: boolean
}

export interface ChannelOtherSettings {
  azure_responses_version?: string
  vertex_key_type?: 'json' | 'api_key'
  openrouter_enterprise?: boolean
  aws_key_type?: 'ak_sk' | 'api_key'
  allow_service_tier?: boolean
  disable_store?: boolean
  allow_safety_identifier?: boolean
  allow_include_obfuscation?: boolean
  allow_inference_geo?: boolean
  allow_speed?: boolean
  claude_beta_query?: boolean
  upstream_model_update_check_enabled?: boolean
  upstream_model_update_auto_sync_enabled?: boolean
  upstream_model_update_ignored_models?: string[]
  upstream_model_update_last_check_time?: number
  upstream_model_update_last_detected_models?: string[]
}

// ============================================================================
// API Response Types
// ============================================================================

export interface GetChannelsResponse {
  success: boolean
  message?: string
  data?: {
    items: Channel[]
    total: number
    page: number
    page_size: number
    type_counts?: Record<string, number>
  }
}

export interface SearchChannelsResponse {
  success: boolean
  message?: string
  data?: {
    items: Channel[]
    total: number
    type_counts?: Record<string, number>
  }
}

export interface FallbackChannelInfo {
  id: number
  name: string
  type: number
}

export interface GetChannelResponse {
  success: boolean
  message?: string
  data?: Channel
  fallback_channels?: FallbackChannelInfo[]
}

export interface ChannelTestResponse {
  success: boolean
  message?: string
  error_code?: string
  // 后端成功响应顶层字段：响应耗时（单位：秒）。
  time?: number
  // embedding 端点测试时返回的向量 MD5 指纹，用于人工对比不同 embedding 模型/渠道是否兼容。
  // 非 embedding 测试不携带该字段。
  fingerprint?: string
  // embedding 端点测试时返回的向量维度（base64 响应按 float32 换算；0/缺省表示未知）。
  // 非 embedding 测试不携带该字段。
  dimension?: number
  data?: {
    response_time?: number
    error?: string
  }
}

export type ChannelDetailedTestStatus =
  | 'passed'
  | 'partial'
  | 'failed'
  | 'skipped'

/** 多模态子项 */
export type ChannelDetailedModalityItem = 'image' | 'pdf' | 'audio' | 'video'

/** 详细测试的子项，取值与后端 tests 参数一致 */
export type ChannelDetailedTestItem =
  | 'performance'
  | 'tool_call'
  | ChannelDetailedModalityItem

/** 子项未通过或被跳过的归类 */
export type ChannelDetailedFailureReason =
  | 'not_selected'
  | 'unsupported_endpoint'
  | 'canceled'
  | 'upstream_error'
  | 'answer_mismatch'
  | 'empty_response'
  | 'truncated'
  | string

export interface ChannelDetailedPerformanceResult {
  status: ChannelDetailedTestStatus
  error?: string
  error_code?: string
  failure_reason?: ChannelDetailedFailureReason
  first_event_ms: number | null
  first_token_ms: number | null
  generation_ms: number | null
  total_duration_ms: number
  prompt_tokens: number
  completion_tokens: number
  prefill_tokens_per_second: number | null
  decode_tokens_per_second: number | null
  usage_source: 'adapter' | 'estimated' | 'unavailable' | string
  stream_end_reason?: string
}

export interface ChannelDetailedToolCallResult {
  status: ChannelDetailedTestStatus
  error?: string
  error_code?: string
  failure_reason?: ChannelDetailedFailureReason
  duration_ms: number
  expected_function: string
  function_name?: string
  arguments?: string
  arguments_valid: boolean
  location?: string
}

/** 多模态子项的结果：一次非流式请求，校验模型是否真正读取了媒体内容 */
export interface ChannelDetailedModalityResult {
  status: ChannelDetailedTestStatus
  error?: string
  error_code?: string
  failure_reason?: ChannelDetailedFailureReason
  duration_ms: number
  question?: string
  expected?: string
  response_text?: string
  /** 仅图片子项：发给模型的测试图片（data URL） */
  image_url?: string
}

export interface ChannelDetailedMultimodalResult {
  image: ChannelDetailedModalityResult
  pdf: ChannelDetailedModalityResult
  audio: ChannelDetailedModalityResult
  video: ChannelDetailedModalityResult
}

export interface ChannelDetailedTestResult {
  model: string
  upstream_model?: string
  endpoint_type?: string
  status: ChannelDetailedTestStatus
  total_duration_ms: number
  performance: ChannelDetailedPerformanceResult
  tool_call: ChannelDetailedToolCallResult
  /** 旧版本后端不返回该字段 */
  multimodal?: ChannelDetailedMultimodalResult
}

export interface ChannelDetailedTestResponse {
  success: boolean
  message?: string
  data?: ChannelDetailedTestResult
}

/** 能力探测的步骤，取值与后端 step.kind 一致 */
export type ChannelCapabilityProbeKind =
  | 'metadata'
  | 'endpoint'
  | 'modality'
  | 'reasoning'
  | 'max_output'
  | 'context'

export type ChannelCapabilityProbeStep = {
  kind: ChannelCapabilityProbeKind
  endpoint_types?: string[]
  item?: 'image' | 'video'
  levels?: string[]
  prompt_chars?: number
}

/** 上游 /models 接口给出的能力提示，0 表示未提供 */
export interface ChannelCapabilityHints {
  context_length: number
  max_output_tokens: number
}

export interface ChannelCapabilityExistingMeta {
  id: number
  context_length: number
  max_output_tokens: number
  support_image_input: boolean
  support_video_input: boolean
  reasoning_options: string[]
  endpoints: string[]
  status: number
  sync_official: number
}

/** 没有精确记录时实际生效的非精确规则（优先级与定价匹配一致）。
 * name_rule 与后端 NameRule 常量一致：1 前缀、2 包含、3 后缀 */
export interface ChannelCapabilityMatchedRule {
  id: number
  /** 规则的匹配文本，如前缀规则 "gpt-4o" */
  model_name: string
  name_rule: number
  /** 同样生效到这条规则的启用模型名（含被探测的模型） */
  matched_models: string[]
  /** 只覆盖被探测的这一个模型：写入时等同于精确匹配 */
  only_this: boolean
}

export interface ChannelCapabilityMetadataResult {
  hints: ChannelCapabilityHints
  upstream_name?: string
  upstream_error?: string
  existing?: ChannelCapabilityExistingMeta
  existing_error?: string
  rule?: ChannelCapabilityMatchedRule
  rule_error?: string
}

export type ChannelCapabilityEndpointStatus =
  | 'supported'
  | 'unsupported'
  | 'inconclusive'

export interface ChannelCapabilityEndpointResult {
  type: string
  status: ChannelCapabilityEndpointStatus
  status_code?: number
  error_code?: string
  message?: string
  duration_ms: number
}

export interface ChannelCapabilityModalityResult {
  item: 'image' | 'video'
  supported: boolean
  status: ChannelDetailedTestStatus
  failure_reason?: string
  error?: string
  duration_ms: number
}

export interface ChannelCapabilityReasoningLevel {
  level: string
  accepted: boolean
  reasoning_tokens: number
  message?: string
}

export interface ChannelCapabilityReasoningResult {
  levels: ChannelCapabilityReasoningLevel[]
  /** null 表示证据不足，不写入 */
  options: string[] | null
  confidence: 'verified' | 'none' | 'uncertain'
  error?: string
}

/** 搜索过程中的一次请求记录 */
export interface ChannelCapabilityTrace {
  label: string
  accepted: boolean
  tokens: number
  reported_tokens?: number
  reported_limit?: number
  status_code?: number
  message?: string
  duration_ms: number
}

/** 上限类指标的来源 */
export type ChannelCapabilitySource =
  | 'upstream_metadata'
  | 'error_message'
  | 'binary_search'
  | 'functional_test'

export interface ChannelCapabilityLimitResult {
  /** null 表示未能确定上限，此时 lower_bound 为已验证的最小值 */
  value: number | null
  source?: ChannelCapabilitySource
  lower_bound?: number
  error?: string
  trace: ChannelCapabilityTrace[]
}

/** 上下文探测的单次请求结果；搜索循环由前端驱动 */
export interface ChannelCapabilityContextStep {
  accepted: boolean
  prompt_chars: number
  prompt_tokens?: number
  reported_tokens?: number
  reported_limit?: number
  status_code?: number
  /** 失败原因不是上下文超限（请求体过大、限流、网络错误），应停止搜索 */
  inconclusive?: boolean
  message?: string
  duration_ms: number
}

export interface ChannelCapabilityProbeResult {
  model: string
  upstream_model?: string
  kind: ChannelCapabilityProbeKind
  duration_ms: number
  metadata?: ChannelCapabilityMetadataResult
  endpoints?: ChannelCapabilityEndpointResult[]
  modality?: ChannelCapabilityModalityResult
  reasoning?: ChannelCapabilityReasoningResult
  max_output?: ChannelCapabilityLimitResult
  context?: ChannelCapabilityContextStep
}

export interface ChannelCapabilityProbeResponse {
  success: boolean
  message?: string
  data?: ChannelCapabilityProbeResult
}

/** 需要写入的能力字段；缺省表示不改动 */
export interface ChannelCapabilityApplyFields {
  context_length?: number
  max_output_tokens?: number
  support_image_input?: boolean
  support_video_input?: boolean
  /** 空数组表示清空 */
  reasoning_options?: string[]
  /** 与已有端点取并集 */
  endpoints?: string[]
}

/** 写入目标：auto = 精确记录 > 只覆盖本模型的规则 > 新建；rule = 更新生效的规则；exact = 只写精确记录 */
export type ChannelCapabilityApplyTarget = 'auto' | 'rule' | 'exact'

export interface ChannelCapabilityApplyModel {
  model_name: string
  create_if_missing?: boolean
  target?: ChannelCapabilityApplyTarget
  fields: ChannelCapabilityApplyFields
}

export type ChannelCapabilityApplyAction =
  | 'created'
  | 'updated'
  | 'unchanged'
  | 'skipped'
  | 'error'

export interface ChannelCapabilityApplyResult {
  model_name: string
  action: ChannelCapabilityApplyAction
  /** 实际写入的是精确记录还是规则记录 */
  target?: 'exact' | 'rule'
  id?: number
  message?: string
  changes?: Record<string, { from: unknown; to: unknown }>
}

export interface ChannelCapabilityApplyResponse {
  success: boolean
  message?: string
  data?: { results?: ChannelCapabilityApplyResult[] }
}

export interface ChannelBalanceResponse {
  success: boolean
  message?: string
  balance?: number
  currency?: string
}

export interface FetchModelsResponse {
  success: boolean
  message?: string
  data?: string[]
}

export interface CopyChannelResponse {
  success: boolean
  message?: string
  data?: {
    id: number
  }
}

// ============================================================================
// Multi-Key Management Types
// ============================================================================

export interface KeyStatus {
  index: number
  status: number // 1: enabled, 2: manual disabled, 3: auto disabled
  disabled_time?: number
  reason?: string
  key_preview?: string
}

export type MultiKeyConfirmAction = {
  type:
    | 'enable'
    | 'disable'
    | 'delete'
    | 'enable-all'
    | 'disable-all'
    | 'delete-disabled'
  keyIndex?: number
}

export interface MultiKeyStatusResponse {
  success: boolean
  message?: string
  data?: {
    keys: KeyStatus[]
    total: number
    page: number
    page_size: number
    total_pages: number
    enabled_count: number
    manual_disabled_count: number
    auto_disabled_count: number
  }
}

// ============================================================================
// API Request Parameters
// ============================================================================

export type ChannelSortBy =
  | 'id'
  | 'name'
  | 'priority'
  | 'balance'
  | 'response_time'
  | 'test_time'
  | 'affinity_count'

export type ChannelSortOrder = 'asc' | 'desc'

export interface GetChannelsParams {
  p?: number
  page_size?: number
  status?: string // 'enabled', 'disabled', or empty for all
  type?: number
  group?: string
  id_sort?: boolean
  tag_mode?: boolean
  sort_by?: ChannelSortBy
  sort_order?: ChannelSortOrder
}

export interface SearchChannelsParams {
  keyword?: string
  group?: string
  model?: string
  status?: string
  type?: number
  id_sort?: boolean
  tag_mode?: boolean
  sort_by?: ChannelSortBy
  sort_order?: ChannelSortOrder
  p?: number
  page_size?: number
}

export interface ChannelTestParams {
  test_model?: string
}

export interface CopyChannelParams {
  suffix?: string
  reset_balance?: boolean
}

export interface MultiKeyManageParams {
  channel_id: number
  action:
    | 'get_key_status'
    | 'disable_key'
    | 'enable_key'
    | 'enable_all_keys'
    | 'disable_all_keys'
    | 'delete_key'
    | 'delete_disabled_keys'
  key_index?: number
  page?: number
  page_size?: number
  status?: number // 1=enabled, 2=manual_disabled, 3=auto_disabled
}

export interface BatchDeleteParams {
  ids: number[]
}

export interface BatchSetTagParams {
  ids: number[]
  tag: string | null
}

export interface TagOperationParams {
  tag: string
  new_tag?: string
  priority?: number
  weight?: number
  model_mapping?: string
  models?: string
  groups?: string
}

// ============================================================================
// Form Data Types
// ============================================================================

export interface ChannelFormData {
  name: string
  type: number
  base_url: string
  key: string
  openai_organization?: string
  models: string
  group: string
  group_blacklist?: string
  model_mapping?: string
  model_parser_mapping?: string
  priority?: number
  weight?: number
  test_model?: string
  auto_ban?: number
  status: number
  status_code_mapping?: string
  tag?: string
  remark?: string
  setting?: string
  param_override?: string
  header_override?: string
  settings?: string
  other?: string
  // Multi-key specific
  multi_key_mode?: 'single' | 'batch' | 'multi_to_single'
  multi_key_type?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
  // Fallback channels
  fallback_channel_ids?: number[]
}

// ============================================================================
// Add Channel Request (special structure)
// ============================================================================

export interface AddChannelRequest {
  mode: 'single' | 'batch' | 'multi_to_single'
  multi_key_mode?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
  channel: Partial<Channel>
}
