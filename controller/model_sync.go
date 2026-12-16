package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func normalizeLocale(locale string) (string, bool) {
	l := strings.ToLower(strings.TrimSpace(locale))
	switch l {
	case "en", "ja":
		return l, true
	case "zh", "zh-cn", "zh-tw", "zh-hans", "zh-hant":
		// 上游 i18n 目录仅提供 zh，繁简/区域变体统一归一到 zh
		return "zh", true
	default:
		return "", false
	}
}

func getUpstreamBase() string {
	return common.GetEnvOrDefaultString("SYNC_UPSTREAM_BASE", "https://basellm.github.io/llm-metadata")
}

func getUpstreamURLs(locale string) (modelsURL, vendorsURL string) {
	base := strings.TrimRight(getUpstreamBase(), "/")
	if l, ok := normalizeLocale(locale); ok && l != "" {
		return fmt.Sprintf("%s/api/i18n/%s/newapi/models.json", base, l),
			fmt.Sprintf("%s/api/i18n/%s/newapi/vendors.json", base, l)
	}
	return fmt.Sprintf("%s/api/newapi/models.json", base), fmt.Sprintf("%s/api/newapi/vendors.json", base)
}

type upstreamEnvelope[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    []T    `json:"data"`
}

type upstreamModel struct {
	Description string          `json:"description"`
	Endpoints   json.RawMessage `json:"endpoints"`
	Icon        string          `json:"icon"`
	ModelName   string          `json:"model_name"`
	NameRule    int             `json:"name_rule"`
	Status      int             `json:"status"`
	Tags        string          `json:"tags"`
	VendorName  string          `json:"vendor_name"`
}

type upstreamVendor struct {
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Name        string `json:"name"`
	Status      int    `json:"status"`
}

// 上游 api/all.json 中的富元数据（按 provider 分组），仅取同步需要的模型能力字段
type richLimit struct {
	Context int `json:"context"`
	Output  int `json:"output"`
}

type richModalities struct {
	Input  []string `json:"input"`
	Output []string `json:"output"`
}

type richReasoningOption struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

type richModel struct {
	Limit            *richLimit            `json:"limit"`
	Modalities       *richModalities       `json:"modalities"`
	ReasoningOptions []richReasoningOption `json:"reasoning_options"`
}

type richProvider struct {
	Models map[string]richModel `json:"models"`
}

// upstreamCapability 是从上游富元数据归一化后的模型能力信息
type upstreamCapability struct {
	LimitAvailable      bool
	ContextLength       int
	MaxOutputTokens     int
	ModalitiesAvailable bool
	SupportImageInput   bool
	SupportVideoInput   bool
	ReasoningOptions    string // JSON 数组字符串，如 ["low","medium","high"]
}

var (
	etagCache  = make(map[string]string)
	bodyCache  = make(map[string][]byte)
	cacheMutex sync.RWMutex
)

type overwriteField struct {
	ModelName string   `json:"model_name"`
	Fields    []string `json:"fields"`
}

type syncRequest struct {
	Overwrite             []overwriteField `json:"overwrite"`
	Locale                string           `json:"locale"`
	ExpectedMissingModels *[]string        `json:"expected_missing_models,omitempty"`
}

func filterMissingModels(missing []string, modelByName map[string]upstreamModel) []string {
	filtered := make([]string, 0, len(missing))
	for _, name := range missing {
		if _, ok := modelByName[name]; ok {
			filtered = append(filtered, name)
		}
	}
	return filtered
}

func sameModelNameSet(a, b []string) bool {
	normalize := func(models []string) []string {
		set := make(map[string]struct{}, len(models))
		for _, name := range models {
			name = strings.TrimSpace(name)
			if name != "" {
				set[name] = struct{}{}
			}
		}
		normalized := make([]string, 0, len(set))
		for name := range set {
			normalized = append(normalized, name)
		}
		sort.Strings(normalized)
		return normalized
	}

	left, right := normalize(a), normalize(b)
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func newHTTPClient() *http.Client {
	timeoutSec := common.GetEnvOrDefault("SYNC_HTTP_TIMEOUT_SECONDS", 10)
	dialer := &net.Dialer{Timeout: time.Duration(timeoutSec) * time.Second}
	transport := &http.Transport{
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   time.Duration(timeoutSec) * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: time.Duration(timeoutSec) * time.Second,
	}
	if common.TLSInsecureSkipVerify {
		transport.TLSClientConfig = common.InsecureTLSConfig
	}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
		}
		if strings.HasSuffix(host, "github.io") {
			if conn, err := dialer.DialContext(ctx, "tcp4", addr); err == nil {
				return conn, nil
			}
			return dialer.DialContext(ctx, "tcp6", addr)
		}
		return dialer.DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: transport}
}

var (
	httpClientOnce sync.Once
	httpClient     *http.Client
)

func getHTTPClient() *http.Client {
	httpClientOnce.Do(func() {
		httpClient = newHTTPClient()
	})
	return httpClient
}

// fetchBody 负责带重试/ETag 缓存的上游请求，返回响应体
func fetchBody(ctx context.Context, url string) ([]byte, error) {
	var lastErr error
	attempts := common.GetEnvOrDefault("SYNC_HTTP_RETRY", 3)
	if attempts < 1 {
		attempts = 1
	}
	baseDelay := 200 * time.Millisecond
	maxMB := common.GetEnvOrDefault("SYNC_HTTP_MAX_MB", 10)
	maxBytes := int64(maxMB) << 20
	for attempt := 0; attempt < attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		// ETag conditional request
		cacheMutex.RLock()
		if et := etagCache[url]; et != "" {
			req.Header.Set("If-None-Match", et)
		}
		cacheMutex.RUnlock()

		resp, err := getHTTPClient().Do(req)
		if err != nil {
			lastErr = err
			// backoff with jitter
			sleep := baseDelay * time.Duration(1<<attempt)
			jitter := time.Duration(rand.Intn(150)) * time.Millisecond
			time.Sleep(sleep + jitter)
			continue
		}
		func() {
			defer resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusOK:
				limited := io.LimitReader(resp.Body, maxBytes)
				buf, err := io.ReadAll(limited)
				if err != nil {
					lastErr = err
					return
				}
				cacheMutex.Lock()
				if et := resp.Header.Get("ETag"); et != "" {
					etagCache[url] = et
				}
				bodyCache[url] = buf
				cacheMutex.Unlock()
				lastErr = nil
			case http.StatusNotModified:
				cacheMutex.RLock()
				buf := bodyCache[url]
				cacheMutex.RUnlock()
				if len(buf) == 0 {
					lastErr = errors.New("cache miss for 304 response")
					return
				}
				lastErr = nil
			default:
				lastErr = errors.New(resp.Status)
			}
		}()
		if lastErr == nil {
			cacheMutex.RLock()
			buf := bodyCache[url]
			cacheMutex.RUnlock()
			return buf, nil
		}
		sleep := baseDelay * time.Duration(1<<attempt)
		jitter := time.Duration(rand.Intn(150)) * time.Millisecond
		time.Sleep(sleep + jitter)
	}
	return nil, lastErr
}

func fetchJSON[T any](ctx context.Context, url string, out *upstreamEnvelope[T]) error {
	buf, err := fetchBody(ctx, url)
	if err != nil {
		return err
	}
	// Try decode as envelope first
	if err := common.Unmarshal(buf, out); err != nil {
		// Try decode as pure array
		var arr []T
		if err2 := common.Unmarshal(buf, &arr); err2 != nil {
			return err
		}
		out.Success = true
		out.Data = arr
		out.Message = ""
	} else if !out.Success && len(out.Data) == 0 && out.Message == "" {
		out.Success = true
	}
	return nil
}

// fetchRawJSON 解析非 envelope 结构的上游 JSON
func fetchRawJSON(ctx context.Context, url string, out any) error {
	buf, err := fetchBody(ctx, url)
	if err != nil {
		return err
	}
	return common.Unmarshal(buf, out)
}

func getCapabilitiesURL() string {
	return strings.TrimRight(getUpstreamBase(), "/") + "/api/all.json"
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if strings.EqualFold(strings.TrimSpace(v), target) {
			return true
		}
	}
	return false
}

// effortValues 提取 reasoning_options 中的 effort 等级列表（如 ["low","medium","high"]）
func effortValues(options []richReasoningOption) []string {
	for _, opt := range options {
		if strings.EqualFold(opt.Type, "effort") && len(opt.Values) > 0 {
			return opt.Values
		}
	}
	return nil
}

// fetchCapabilityMap 拉取 api/all.json 并按模型名归一化能力信息。
// 同名模型可能出现在多个 provider 下，取上下文/输出上限的较大值并合并多模态标记。
func fetchCapabilityMap(ctx context.Context) (map[string]upstreamCapability, error) {
	var providers map[string]richProvider
	if err := fetchRawJSON(ctx, getCapabilitiesURL(), &providers); err != nil {
		return nil, err
	}
	// 排序 provider id，保证同名模型合并结果确定
	providerIDs := make([]string, 0, len(providers))
	for id := range providers {
		providerIDs = append(providerIDs, id)
	}
	sort.Strings(providerIDs)

	caps := make(map[string]upstreamCapability)
	for _, id := range providerIDs {
		for modelName, rm := range providers[id].Models {
			capability := caps[modelName]
			if rm.Limit != nil {
				capability.LimitAvailable = true
				if rm.Limit.Context > capability.ContextLength {
					capability.ContextLength = rm.Limit.Context
				}
				if rm.Limit.Output > capability.MaxOutputTokens {
					capability.MaxOutputTokens = rm.Limit.Output
				}
			}
			if rm.Modalities != nil {
				capability.ModalitiesAvailable = true
				if containsString(rm.Modalities.Input, "image") {
					capability.SupportImageInput = true
				}
				if containsString(rm.Modalities.Input, "video") {
					capability.SupportVideoInput = true
				}
			}
			if capability.ReasoningOptions == "" {
				if values := effortValues(rm.ReasoningOptions); len(values) > 0 {
					if data, err := common.Marshal(values); err == nil {
						capability.ReasoningOptions = string(data)
					}
				}
			}
			caps[modelName] = capability
		}
	}
	return caps, nil
}

func ensureVendorID(vendorName string, vendorByName map[string]upstreamVendor, vendorIDCache map[string]int, createdVendors *int) int {
	if vendorName == "" {
		return 0
	}
	if id, ok := vendorIDCache[vendorName]; ok {
		return id
	}
	var existing model.Vendor
	if err := model.DB.Where("name = ?", vendorName).First(&existing).Error; err == nil {
		vendorIDCache[vendorName] = existing.Id
		return existing.Id
	}
	uv := vendorByName[vendorName]
	v := &model.Vendor{
		Name:        vendorName,
		Description: uv.Description,
		Icon:        coalesce(uv.Icon, ""),
		Status:      chooseStatus(uv.Status, 1),
	}
	if err := v.Insert(); err == nil {
		*createdVendors++
		vendorIDCache[vendorName] = v.Id
		return v.Id
	}
	vendorIDCache[vendorName] = 0
	return 0
}

// SyncUpstreamModels 同步上游模型与供应商：
// - 默认仅创建「未配置模型」
// - 可通过 overwrite 选择性覆盖更新本地已有模型的字段（前提：sync_official <> 0）
func SyncUpstreamModels(c *gin.Context) {
	var req syncRequest
	// 允许空体
	_ = c.ShouldBindJSON(&req)
	// 1) 获取未配置模型列表
	missing, err := model.GetMissingModels()
	if err != nil {
		common.SysError("failed to get missing models: " + err.Error())
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取模型列表失败，请稍后重试"})
		return
	}

	// 若既无缺失模型需要创建，也未指定覆盖更新字段，则无需请求上游数据，直接返回
	// 提供预览快照时仍需拉取上游并校验，避免快照中的模型已不再缺失时被误判为成功
	if req.ExpectedMissingModels == nil && len(missing) == 0 && len(req.Overwrite) == 0 {
		modelsURL, vendorsURL := getUpstreamURLs(req.Locale)
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"created_models":  0,
				"created_vendors": 0,
				"updated_models":  0,
				"skipped_models":  []string{},
				"created_list":    []string{},
				"updated_list":    []string{},
				"source": gin.H{
					"locale":      req.Locale,
					"models_url":  modelsURL,
					"vendors_url": vendorsURL,
				},
			},
		})
		return
	}

	// 2) 拉取上游 vendors、models 与富元数据（能力信息）
	timeoutSec := common.GetEnvOrDefault("SYNC_HTTP_TIMEOUT_SECONDS", 15)
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeoutSec)*time.Second)
	defer cancel()

	modelsURL, vendorsURL := getUpstreamURLs(req.Locale)
	var vendorsEnv upstreamEnvelope[upstreamVendor]
	var modelsEnv upstreamEnvelope[upstreamModel]
	var capsByName map[string]upstreamCapability
	var capsErr error
	var fetchErr error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		// vendor 失败不拦截
		_ = fetchJSON(ctx, vendorsURL, &vendorsEnv)
	}()
	go func() {
		defer wg.Done()
		if err := fetchJSON(ctx, modelsURL, &modelsEnv); err != nil {
			fetchErr = err
		}
	}()
	go func() {
		defer wg.Done()
		// 能力信息失败不拦截，退化为仅同步基础元数据
		capsByName, capsErr = fetchCapabilityMap(ctx)
	}()
	wg.Wait()
	if fetchErr != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取上游模型失败: " + fetchErr.Error(), "locale": req.Locale, "source_urls": gin.H{"models_url": modelsURL, "vendors_url": vendorsURL}})
		return
	}
	capabilitiesAvailable := capsErr == nil
	if capsErr != nil {
		common.SysError("failed to fetch upstream capabilities: " + capsErr.Error())
	}

	// 建立映射
	vendorByName := make(map[string]upstreamVendor)
	for _, v := range vendorsEnv.Data {
		if v.Name != "" {
			vendorByName[v.Name] = v
		}
	}
	modelByName := make(map[string]upstreamModel)
	for _, m := range modelsEnv.Data {
		if m.ModelName != "" {
			modelByName[m.ModelName] = m
		}
	}

	// 与预览使用同一 locale 的上游数据和相同的缺失模型过滤逻辑。
	// 快照不一致时必须在任何模型、vendor 创建或覆盖更新之前终止。
	if req.ExpectedMissingModels != nil {
		missing, err = model.GetMissingModels()
		if err != nil {
			common.SysError("failed to get missing models: " + err.Error())
			c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取模型列表失败，请稍后重试"})
			return
		}
		currentMissing := filterMissingModels(missing, modelByName)
		if !sameModelNameSet(*req.ExpectedMissingModels, currentMissing) {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "上游模型差异已发生变化，请重新预览后再同步",
			})
			return
		}
	}

	// 3) 执行同步：仅创建缺失模型；若上游缺失该模型则跳过
	createdModels := 0
	createdVendors := 0
	updatedModels := 0
	skipped := make([]string, 0)
	createdList := make([]string, 0)
	updatedList := make([]string, 0)

	// 本地缓存：vendorName -> id
	vendorIDCache := make(map[string]int)

	for _, name := range missing {
		up, ok := modelByName[name]
		if !ok {
			skipped = append(skipped, name)
			continue
		}

		// 若本地已存在且设置为不同步，则跳过（极端情况：缺失列表与本地状态不同步时）
		var existing model.Model
		if err := model.DB.Where("model_name = ?", name).First(&existing).Error; err == nil {
			if existing.SyncOfficial == 0 {
				skipped = append(skipped, name)
				continue
			}
		}

		// 确保 vendor 存在
		vendorID := ensureVendorID(up.VendorName, vendorByName, vendorIDCache, &createdVendors)

		// 创建模型
		mi := &model.Model{
			ModelName:   name,
			Description: up.Description,
			Icon:        up.Icon,
			Tags:        up.Tags,
			VendorID:    vendorID,
			Status:      chooseStatus(up.Status, 1),
			NameRule:    up.NameRule,
		}
		// 写入上游能力信息（上下文长度、最大输出、多模态输入、推理等级）
		if caps, ok := capsByName[name]; ok {
			if caps.LimitAvailable {
				mi.ContextLength = caps.ContextLength
				mi.MaxOutputTokens = caps.MaxOutputTokens
			}
			if caps.ModalitiesAvailable {
				mi.SupportImageInput = caps.SupportImageInput
				mi.SupportVideoInput = caps.SupportVideoInput
			}
			if caps.ReasoningOptions != "" {
				mi.ReasoningOptions = caps.ReasoningOptions
			}
		}
		if err := mi.Insert(); err == nil {
			createdModels++
			createdList = append(createdList, name)
		} else {
			skipped = append(skipped, name)
		}
	}

	// 4) 处理可选覆盖（更新本地已有模型的差异字段）
	if len(req.Overwrite) > 0 {
		// vendorIDCache 已用于创建阶段，可复用
		for _, ow := range req.Overwrite {
			up, ok := modelByName[ow.ModelName]
			if !ok {
				continue
			}
			var local model.Model
			if err := model.DB.Where("model_name = ?", ow.ModelName).First(&local).Error; err != nil {
				continue
			}

			// 跳过被禁用官方同步的模型
			if local.SyncOfficial == 0 {
				continue
			}

			// 映射 vendor
			newVendorID := ensureVendorID(up.VendorName, vendorByName, vendorIDCache, &createdVendors)
			caps, hasCaps := capsByName[ow.ModelName]

			// 应用字段覆盖（事务）
			_ = model.DB.Transaction(func(tx *gorm.DB) error {
				needUpdate := false
				if containsField(ow.Fields, "description") {
					local.Description = up.Description
					needUpdate = true
				}
				if containsField(ow.Fields, "icon") {
					local.Icon = up.Icon
					needUpdate = true
				}
				if containsField(ow.Fields, "tags") {
					local.Tags = up.Tags
					needUpdate = true
				}
				if containsField(ow.Fields, "vendor") {
					local.VendorID = newVendorID
					needUpdate = true
				}
				if containsField(ow.Fields, "name_rule") {
					local.NameRule = up.NameRule
					needUpdate = true
				}
				if containsField(ow.Fields, "status") {
					local.Status = chooseStatus(up.Status, local.Status)
					needUpdate = true
				}
				if hasCaps && caps.LimitAvailable {
					if containsField(ow.Fields, "context_length") {
						local.ContextLength = caps.ContextLength
						needUpdate = true
					}
					if containsField(ow.Fields, "max_output_tokens") {
						local.MaxOutputTokens = caps.MaxOutputTokens
						needUpdate = true
					}
				}
				if hasCaps && caps.ModalitiesAvailable {
					if containsField(ow.Fields, "support_image_input") {
						local.SupportImageInput = caps.SupportImageInput
						needUpdate = true
					}
					if containsField(ow.Fields, "support_video_input") {
						local.SupportVideoInput = caps.SupportVideoInput
						needUpdate = true
					}
				}
				if hasCaps && caps.ReasoningOptions != "" && containsField(ow.Fields, "reasoning_options") {
					local.ReasoningOptions = caps.ReasoningOptions
					needUpdate = true
				}
				if !needUpdate {
					return nil
				}
				if err := tx.Save(&local).Error; err != nil {
					return err
				}
				updatedModels++
				updatedList = append(updatedList, ow.ModelName)
				return nil
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"created_models":         createdModels,
			"created_vendors":        createdVendors,
			"updated_models":         updatedModels,
			"skipped_models":         skipped,
			"created_list":           createdList,
			"updated_list":           updatedList,
			"capabilities_available": capabilitiesAvailable,
			"source": gin.H{
				"locale":      req.Locale,
				"models_url":  modelsURL,
				"vendors_url": vendorsURL,
			},
		},
	})
}

func containsField(fields []string, key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	for _, f := range fields {
		if strings.ToLower(strings.TrimSpace(f)) == key {
			return true
		}
	}
	return false
}

// sameJSONStringArray 比较两个 JSON 字符串数组是否等价（空字符串视为空数组）
func sameJSONStringArray(a, b string) bool {
	var left, right []string
	if strings.TrimSpace(a) != "" {
		if err := common.UnmarshalJsonStr(a, &left); err != nil {
			return false
		}
	}
	if strings.TrimSpace(b) != "" {
		if err := common.UnmarshalJsonStr(b, &right); err != nil {
			return false
		}
	}
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func coalesce(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func chooseStatus(primary, fallback int) int {
	if primary == 0 && fallback != 0 {
		return fallback
	}
	if primary != 0 {
		return primary
	}
	return 1
}

// SyncUpstreamPreview 预览上游与本地的差异（仅用于弹窗选择）
func SyncUpstreamPreview(c *gin.Context) {
	// 1) 拉取上游数据
	timeoutSec := common.GetEnvOrDefault("SYNC_HTTP_TIMEOUT_SECONDS", 15)
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeoutSec)*time.Second)
	defer cancel()

	locale := c.Query("locale")
	modelsURL, vendorsURL := getUpstreamURLs(locale)

	var vendorsEnv upstreamEnvelope[upstreamVendor]
	var modelsEnv upstreamEnvelope[upstreamModel]
	var capsByName map[string]upstreamCapability
	var capsErr error
	var fetchErr error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		_ = fetchJSON(ctx, vendorsURL, &vendorsEnv)
	}()
	go func() {
		defer wg.Done()
		if err := fetchJSON(ctx, modelsURL, &modelsEnv); err != nil {
			fetchErr = err
		}
	}()
	go func() {
		defer wg.Done()
		capsByName, capsErr = fetchCapabilityMap(ctx)
	}()
	wg.Wait()
	if fetchErr != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取上游模型失败: " + fetchErr.Error(), "locale": locale, "source_urls": gin.H{"models_url": modelsURL, "vendors_url": vendorsURL}})
		return
	}
	capabilitiesAvailable := capsErr == nil
	if capsErr != nil {
		common.SysError("failed to fetch upstream capabilities: " + capsErr.Error())
	}

	vendorByName := make(map[string]upstreamVendor)
	for _, v := range vendorsEnv.Data {
		if v.Name != "" {
			vendorByName[v.Name] = v
		}
	}
	modelByName := make(map[string]upstreamModel)
	upstreamNames := make([]string, 0, len(modelsEnv.Data))
	for _, m := range modelsEnv.Data {
		if m.ModelName != "" {
			modelByName[m.ModelName] = m
			upstreamNames = append(upstreamNames, m.ModelName)
		}
	}

	// 2) 本地已有模型
	var locals []model.Model
	if len(upstreamNames) > 0 {
		_ = model.DB.Where("model_name IN ? AND sync_official <> 0", upstreamNames).Find(&locals).Error
	}

	// 本地 vendor 名称映射
	vendorIdSet := make(map[int]struct{})
	for _, m := range locals {
		if m.VendorID != 0 {
			vendorIdSet[m.VendorID] = struct{}{}
		}
	}
	vendorIDs := make([]int, 0, len(vendorIdSet))
	for id := range vendorIdSet {
		vendorIDs = append(vendorIDs, id)
	}
	idToVendorName := make(map[int]string)
	if len(vendorIDs) > 0 {
		var dbVendors []model.Vendor
		_ = model.DB.Where("id IN ?", vendorIDs).Find(&dbVendors).Error
		for _, v := range dbVendors {
			idToVendorName[v.Id] = v.Name
		}
	}

	// 3) 缺失且上游存在的模型
	missingList, _ := model.GetMissingModels()
	missing := filterMissingModels(missingList, modelByName)

	// 3.1) 缺失模型对应的待创建 vendor
	missingVendors := make([]string, 0)
	vendorNames := make([]string, 0)
	vendorNameSet := make(map[string]struct{})
	for _, name := range missing {
		up, ok := modelByName[name]
		if !ok || strings.TrimSpace(up.VendorName) == "" {
			continue
		}
		if _, exists := vendorNameSet[up.VendorName]; exists {
			continue
		}
		vendorNameSet[up.VendorName] = struct{}{}
		vendorNames = append(vendorNames, up.VendorName)
	}
	if len(vendorNames) > 0 {
		var existingVendors []model.Vendor
		_ = model.DB.Where("name IN ?", vendorNames).Find(&existingVendors).Error
		existingSet := make(map[string]struct{}, len(existingVendors))
		for _, v := range existingVendors {
			existingSet[v.Name] = struct{}{}
		}
		for _, name := range vendorNames {
			if _, ok := existingSet[name]; !ok {
				missingVendors = append(missingVendors, name)
			}
		}
		sort.Strings(missingVendors)
	}

	// 4) 计算冲突字段
	type conflictField struct {
		Field    string      `json:"field"`
		Local    interface{} `json:"local"`
		Upstream interface{} `json:"upstream"`
	}
	type conflictItem struct {
		ModelName string          `json:"model_name"`
		Fields    []conflictField `json:"fields"`
	}

	var conflicts []conflictItem
	for _, local := range locals {
		up, ok := modelByName[local.ModelName]
		if !ok {
			continue
		}
		fields := make([]conflictField, 0, 11)
		if strings.TrimSpace(local.Description) != strings.TrimSpace(up.Description) {
			fields = append(fields, conflictField{Field: "description", Local: local.Description, Upstream: up.Description})
		}
		if strings.TrimSpace(local.Icon) != strings.TrimSpace(up.Icon) {
			fields = append(fields, conflictField{Field: "icon", Local: local.Icon, Upstream: up.Icon})
		}
		if strings.TrimSpace(local.Tags) != strings.TrimSpace(up.Tags) {
			fields = append(fields, conflictField{Field: "tags", Local: local.Tags, Upstream: up.Tags})
		}
		// vendor 对比使用名称
		localVendor := idToVendorName[local.VendorID]
		if strings.TrimSpace(localVendor) != strings.TrimSpace(up.VendorName) {
			fields = append(fields, conflictField{Field: "vendor", Local: localVendor, Upstream: up.VendorName})
		}
		if local.NameRule != up.NameRule {
			fields = append(fields, conflictField{Field: "name_rule", Local: local.NameRule, Upstream: up.NameRule})
		}
		if local.Status != chooseStatus(up.Status, local.Status) {
			fields = append(fields, conflictField{Field: "status", Local: local.Status, Upstream: up.Status})
		}
		// 能力信息冲突：仅在上游存在对应数据时比较
		if caps, ok := capsByName[local.ModelName]; ok {
			if caps.LimitAvailable {
				if local.ContextLength != caps.ContextLength {
					fields = append(fields, conflictField{Field: "context_length", Local: local.ContextLength, Upstream: caps.ContextLength})
				}
				if local.MaxOutputTokens != caps.MaxOutputTokens {
					fields = append(fields, conflictField{Field: "max_output_tokens", Local: local.MaxOutputTokens, Upstream: caps.MaxOutputTokens})
				}
			}
			if caps.ModalitiesAvailable {
				if local.SupportImageInput != caps.SupportImageInput {
					fields = append(fields, conflictField{Field: "support_image_input", Local: local.SupportImageInput, Upstream: caps.SupportImageInput})
				}
				if local.SupportVideoInput != caps.SupportVideoInput {
					fields = append(fields, conflictField{Field: "support_video_input", Local: local.SupportVideoInput, Upstream: caps.SupportVideoInput})
				}
			}
			if caps.ReasoningOptions != "" && !sameJSONStringArray(local.ReasoningOptions, caps.ReasoningOptions) {
				fields = append(fields, conflictField{Field: "reasoning_options", Local: local.ReasoningOptions, Upstream: caps.ReasoningOptions})
			}
		}
		if len(fields) > 0 {
			conflicts = append(conflicts, conflictItem{ModelName: local.ModelName, Fields: fields})
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"missing":                missing,
			"missing_vendors":        missingVendors,
			"conflicts":              conflicts,
			"capabilities_available": capabilitiesAvailable,
			"source": gin.H{
				"locale":      locale,
				"models_url":  modelsURL,
				"vendors_url": vendorsURL,
			},
		},
	})
}
