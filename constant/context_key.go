package constant

type ContextKey string

const (
	ContextKeyTokenCountMeta  ContextKey = "token_count_meta"
	ContextKeyPromptTokens    ContextKey = "prompt_tokens"
	ContextKeyEstimatedTokens ContextKey = "estimated_tokens"

	ContextKeyOriginalModel               ContextKey = "original_model"
	ContextKeyOriginalModelBeforeFallback ContextKey = "original_model_before_fallback"
	ContextKeyFallbackModel               ContextKey = "fallback_model"
	ContextKeyRequestStartTime            ContextKey = "request_start_time"

	/* token related keys */
	ContextKeyTokenUnlimited         ContextKey = "token_unlimited_quota"
	ContextKeyTokenKey               ContextKey = "token_key"
	ContextKeyTokenId                ContextKey = "token_id"
	ContextKeyTokenGroup             ContextKey = "token_group"
	ContextKeyTokenSpecificChannelId ContextKey = "specific_channel_id"
	ContextKeyTokenModelLimitEnabled ContextKey = "token_model_limit_enabled"
	ContextKeyTokenModelLimit        ContextKey = "token_model_limit"
	ContextKeyTokenCrossGroupRetry   ContextKey = "token_cross_group_retry"
	// ContextKeyTokenReturnConsumedQuota 令牌开启"响应返回消耗金额"（非流式响应头/流式最终usage chunk）
	ContextKeyTokenReturnConsumedQuota ContextKey = "token_return_consumed_quota"
	// ContextKeyTokenReturnXServedBy 令牌开启"响应返回 X-Served-By"（仅管理员用户的 API 密钥生效）
	ContextKeyTokenReturnXServedBy ContextKey = "token_return_x_served_by"

	/* channel related keys */
	ContextKeyChannelId             ContextKey = "channel_id"
	ContextKeyChannelName           ContextKey = "channel_name"
	ContextKeyChannelCreateTime     ContextKey = "channel_create_time"
	ContextKeyChannelBaseUrl        ContextKey = "base_url"
	ContextKeyUpstreamRequestPath   ContextKey = "upstream_request_path"
	ContextKeyReasoningFillStats    ContextKey = "reasoning_fill_stats"
	ContextKeyChannelType           ContextKey = "channel_type"
	ContextKeyChannelSetting        ContextKey = "channel_setting"
	ContextKeyChannelOtherSetting   ContextKey = "channel_other_setting"
	ContextKeyChannelParamOverride  ContextKey = "param_override"
	ContextKeyChannelHeaderOverride ContextKey = "header_override"
	ContextKeyChannelOrganization   ContextKey = "channel_organization"
	ContextKeyChannelAutoBan        ContextKey = "auto_ban"
	ContextKeyChannelDisable429Ban  ContextKey = "disable_429_ban"
	// ContextKeyChannelRetryTimes 渠道专属重试次数：0=使用全局，-1=禁止重试，N>0=覆盖全局
	ContextKeyChannelRetryTimes         ContextKey = "channel_retry_times"
	ContextKeyChannelModelMapping       ContextKey = "model_mapping"
	ContextKeyChannelModelParserMapping ContextKey = "model_parser_mapping"
	ContextKeyChannelStatusCodeMapping  ContextKey = "status_code_mapping"
	ContextKeyChannelIsMultiKey         ContextKey = "channel_is_multi_key"
	ContextKeyChannelMultiKeyIndex      ContextKey = "channel_multi_key_index"
	ContextKeyChannelKey                ContextKey = "channel_key"

	// ContextKeyFallbackFromChannelId 记录触发后备的原始渠道 ID（当请求通过后备渠道转发时）
	ContextKeyFallbackFromChannelId ContextKey = "fallback_from_channel_id"
	// ContextKeyFallbackToChannelId 记录实际使用的后备渠道 ID
	ContextKeyFallbackToChannelId ContextKey = "fallback_to_channel_id"
	// ContextKeyOriginalChannelId 记录本次请求首次选中的渠道 ID（distributor 设置，重试时保持不变）
	ContextKeyOriginalChannelId ContextKey = "original_channel_id"

	ContextKeyAutoGroup           ContextKey = "auto_group"
	ContextKeyAutoGroupIndex      ContextKey = "auto_group_index"
	ContextKeyAutoGroupRetryIndex ContextKey = "auto_group_retry_index"

	/* user related keys */
	ContextKeyUserId      ContextKey = "id"
	ContextKeyUserSetting ContextKey = "user_setting"
	ContextKeyUserQuota   ContextKey = "user_quota"
	ContextKeyUserStatus  ContextKey = "user_status"
	ContextKeyUserEmail   ContextKey = "user_email"
	ContextKeyUserGroup   ContextKey = "user_group"
	ContextKeyUsingGroup  ContextKey = "group"
	ContextKeyUserName    ContextKey = "username"

	ContextKeyLocalCountTokens ContextKey = "local_count_tokens"

	ContextKeySystemPromptOverride ContextKey = "system_prompt_override"

	// ContextKeyFileSourcesToCleanup stores file sources that need cleanup when request ends
	ContextKeyFileSourcesToCleanup ContextKey = "file_sources_to_cleanup"

	// ContextKeyAdminRejectReason stores an admin-only reject/block reason extracted from upstream responses.
	// It is not returned to end users, but can be persisted into consume/error logs for debugging.
	ContextKeyAdminRejectReason ContextKey = "admin_reject_reason"

	// ContextKeyLanguage stores the user's language preference for i18n
	ContextKeyLanguage ContextKey = "language"
	ContextKeyIsStream ContextKey = "is_stream"

	// ContextKeyRetryCount 记录当前请求的重试次数（不含首次请求）
	ContextKeyRetryCount ContextKey = "retry_count"
	// ContextKeyRetryDurationMs 记录从首次请求开始到最终结束的总耗时（毫秒）
	ContextKeyRetryDurationMs ContextKey = "retry_duration_ms"

	// ContextKeyVirtualModelId 记录请求命中的虚拟模型 ID（distributor 设置）
	ContextKeyVirtualModelId ContextKey = "virtual_model_id"
	// ContextKeyVirtualBranch 标记当前为虚拟模型分支请求，分支内跳过独立计费
	ContextKeyVirtualBranch ContextKey = "virtual_branch"
	// ContextKeyToolShimParserCall 标记当前为工具调用降级 shim 的解析模型分支，解析器自身不再叠加 shim（避免递归）
	ContextKeyToolShimParserCall ContextKey = "tool_shim_parser_call"
)
