package relay

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/bytedance/gopkg/util/gopool"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// virtualBranchOutcome 单个分支的执行结果
type virtualBranchOutcome struct {
	idx     int
	info    *relaycommon.RelayInfo
	err     *types.NewAPIError
	body    []byte // 质量模式：缓冲的完整非流式响应体
	channel *model.Channel
}

// ---------------- raceWriter：竞速分支的下游 Writer ----------------

// raceWriter 实现 gin.ResponseWriter。缓冲分支写出的全部内容，
// 首个有效数据到达时通知协调器并阻塞等待裁决：
// - 胜者：回放缓冲到真实 writer 并切换直通
// - 败者：丢弃全部内容
type raceWriter struct {
	mu      sync.Mutex
	header  http.Header
	status  int
	buf     bytes.Buffer
	written bool

	firstCh   chan<- int // 首字节信号（发送一次分支索引）
	idx       int
	firstOnce sync.Once
	decision  <-chan bool // 协调器裁决：true=胜者

	decided bool
	winner  bool
	target  gin.ResponseWriter
}

func newRaceWriter(idx int, firstCh chan<- int, decision <-chan bool) *raceWriter {
	return &raceWriter{
		header:   make(http.Header),
		status:   http.StatusOK,
		firstCh:  firstCh,
		idx:      idx,
		decision: decision,
	}
}

func (w *raceWriter) Header() http.Header { return w.header }

func (w *raceWriter) WriteHeader(status int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.status = status
}

func (w *raceWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if !w.written {
		w.written = true
		w.buf.Write(p)
		w.mu.Unlock()
		// 通知协调器首个有效数据（非阻塞，channel 已缓冲）
		w.firstOnce.Do(func() {
			select {
			case w.firstCh <- w.idx:
			default:
			}
		})
		// 阻塞等待裁决
		w.winner = <-w.decision
		w.mu.Lock()
		w.decided = true
		if w.winner && w.target != nil {
			for k, vs := range w.header {
				for _, v := range vs {
					w.target.Header().Add(k, v)
				}
			}
			w.target.WriteHeader(w.status)
			_, _ = w.target.Write(w.buf.Bytes())
		}
		w.mu.Unlock()
		return len(p), nil
	}
	if w.decided && w.winner && w.target != nil {
		w.mu.Unlock()
		return w.target.Write(p)
	}
	// 败者丢弃
	w.mu.Unlock()
	return len(p), nil
}

func (w *raceWriter) Flush() {
	w.mu.Lock()
	decided, winner, target := w.decided, w.winner, w.target
	w.mu.Unlock()
	if decided && winner && target != nil {
		target.Flush()
	}
}

func (w *raceWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *raceWriter) Status() int { return w.status }
func (w *raceWriter) Size() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Len()
}
func (w *raceWriter) Written() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.written
}
func (w *raceWriter) WriteHeaderNow() {
	if w.target != nil {
		w.target.WriteHeaderNow()
	}
}

func (w *raceWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("hijack not supported in virtual model branch")
}

func (w *raceWriter) CloseNotify() <-chan bool { return make(chan bool) }

func (w *raceWriter) Pusher() http.Pusher { return nil }

// commit 由协调器在裁决前调用，设置胜者下游目标
func (w *raceWriter) commit(target gin.ResponseWriter) {
	w.mu.Lock()
	w.target = target
	w.mu.Unlock()
}

// ---------------- captureWriter：质量模式分支的缓冲 Writer ----------------

type captureWriter struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func newCaptureWriter() *captureWriter {
	return &captureWriter{header: make(http.Header), status: http.StatusOK}
}

func (w *captureWriter) Header() http.Header         { return w.header }
func (w *captureWriter) WriteHeader(status int)      { w.status = status }
func (w *captureWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }
func (w *captureWriter) Flush()                      {}
func (w *captureWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}
func (w *captureWriter) Status() int              { return w.status }
func (w *captureWriter) Size() int                { return w.buf.Len() }
func (w *captureWriter) Written() bool            { return w.buf.Len() > 0 }
func (w *captureWriter) WriteHeaderNow()          {}
func (w *captureWriter) CloseNotify() <-chan bool { return make(chan bool) }
func (w *captureWriter) Pusher() http.Pusher      { return nil }
func (w *captureWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("hijack not supported in virtual model branch")
}

// ---------------- 分支执行器 ----------------

// selectVirtualBranchChannel 为分支选择渠道：
// forcedChannelId > 0（速度模式抢跑锁定渠道）> target.ChannelId > 0（指定渠道）> 按分组自动选择
func selectVirtualBranchChannel(c *gin.Context, mainInfo *relaycommon.RelayInfo, target model.VirtualModelTarget, forcedChannelId int) (*model.Channel, error) {
	fixedChannelId := target.ChannelId
	if forcedChannelId > 0 {
		fixedChannelId = forcedChannelId
	}
	if fixedChannelId > 0 {
		channel, err := model.CacheGetChannel(fixedChannelId)
		if err != nil {
			return nil, err
		}
		if channel.Status != common.ChannelStatusEnabled {
			return nil, fmt.Errorf("渠道 #%d 未启用", channel.Id)
		}
		return channel, nil
	}
	group := target.Group
	if group == "" {
		group = mainInfo.TokenGroup
	}
	preferredTypes := types.GetPreferredChannelTypesByRelayFormat(types.RelayFormatOpenAI)
	channel, _, err := service.CacheGetRandomSatisfiedChannel(&service.RetryParam{
		Ctx:                   c,
		ModelName:             target.Model,
		TokenGroup:            group,
		Retry:                 common.GetPointer(0),
		PreferredChannelTypes: preferredTypes,
	})
	if err != nil {
		return nil, err
	}
	if channel == nil {
		return nil, fmt.Errorf("模型 %s 在分组 %s 下无可用渠道", target.Model, group)
	}
	return channel, nil
}

// buildBranchContext 构造分支独立上下文：
// - gin Copy 拥有独立 Keys map（gin v1.9.1 Copy 新建 map，分支间 Set 互不影响）
// - 独立 request（可取消）与独立 BodyStorage（避免共享 Seek 指针）
func buildBranchContext(c *gin.Context, branchReq *dto.GeneralOpenAIRequest, cancelCtx context.Context) (*gin.Context, func(), error) {
	branchCtx := c.Copy()

	jsonData, err := common.Marshal(branchReq)
	if err != nil {
		return nil, nil, err
	}
	storage, err := common.CreateBodyStorage(jsonData)
	if err != nil {
		return nil, nil, err
	}
	req := c.Request.Clone(cancelCtx)
	req.Body = io.NopCloser(storage)
	req.ContentLength = int64(len(jsonData))
	branchCtx.Request = req
	// 分支独立 BodyStorage，写回分支自己的 Keys map（不影响主 context）
	branchCtx.Set(common.KeyBodyStorage, storage)
	return branchCtx, func() { storage.Close() }, nil
}

// genBranchRelayInfo 生成分支 RelayInfo（跳过独立计费、禁用 ping 保活）
func genBranchRelayInfo(branchCtx *gin.Context, branchReq *dto.GeneralOpenAIRequest) (*relaycommon.RelayInfo, error) {
	branchInfo, err := relaycommon.GenRelayInfo(branchCtx, types.RelayFormatOpenAI, branchReq, nil)
	if err != nil {
		return nil, err
	}
	branchInfo.Billing = nil
	branchInfo.DisablePing = true
	common.SetContextKey(branchCtx, constant.ContextKeyVirtualBranch, true)
	return branchInfo, nil
}

// prepareBranchRequest 基于主请求构造分支请求（改写模型名，可选强制非流式）
func prepareBranchRequest(mainInfo *relaycommon.RelayInfo, modelName string, forceNonStream bool) (*dto.GeneralOpenAIRequest, *types.NewAPIError) {
	textReq, ok := mainInfo.Request.(*dto.GeneralOpenAIRequest)
	if !ok {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("virtual model only supports chat completions, got %T", mainInfo.Request),
			types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	branchReq, err := common.DeepCopy(textReq)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	branchReq.SetModelName(modelName)
	if forceNonStream {
		branchReq.Stream = common.GetPointer(false)
	}
	return branchReq, nil
}

// runVirtualBranch 执行单个分支：选渠道 → 构造独立上下文 → TextHelper
// branchReq 由调用方预先准备好（已改写模型名/messages）
// forcedChannelId 仅速度模式抢跑分支传入非 0 值（锁定上次胜者渠道），其余调用传 0
func runVirtualBranch(
	c *gin.Context,
	mainInfo *relaycommon.RelayInfo,
	target model.VirtualModelTarget,
	branchReq *dto.GeneralOpenAIRequest,
	writer gin.ResponseWriter,
	cancelCtx context.Context,
	forcedChannelId int,
) *virtualBranchOutcome {
	outcome := &virtualBranchOutcome{}

	channel, err := selectVirtualBranchChannel(c, mainInfo, target, forcedChannelId)
	if err != nil {
		outcome.err = types.NewError(err, types.ErrorCodeGetChannelFailed)
		return outcome
	}
	outcome.channel = channel

	branchCtx, cleanup, err := buildBranchContext(c, branchReq, cancelCtx)
	if err != nil {
		outcome.err = types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
		return outcome
	}
	defer cleanup()

	if setupErr := middleware.SetupContextForSelectedChannel(branchCtx, channel, target.Model); setupErr != nil {
		outcome.err = setupErr
		return outcome
	}
	branchCtx.Writer = writer

	branchInfo, err := genBranchRelayInfo(branchCtx, branchReq)
	if err != nil {
		outcome.err = types.NewError(err, types.ErrorCodeGenRelayInfoFailed, types.ErrOptionWithSkipRetry())
		return outcome
	}
	if mainInfo != nil {
		// 记录客户端原始请求模型（虚拟模型名），供 X-Served-By 判断请求模型与实际模型是否不一致
		branchInfo.ClientModelName = mainInfo.OriginModelName
	}
	outcome.info = branchInfo

	outcome.err = TextHelper(branchCtx, branchInfo)
	return outcome
}

// ---------------- 入口 ----------------

// VirtualModelHandler 虚拟模型统一入口：按模式分发到速度/质量协调器
func VirtualModelHandler(c *gin.Context, info *relaycommon.RelayInfo, vm *model.VirtualModel) *types.NewAPIError {
	if info.RelayMode != relayconstant.RelayModeChatCompletions {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("virtual model %s only supports /v1/chat/completions", vm.Name),
			types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	targets, err := vm.GetTargets()
	if err != nil || len(targets) == 0 {
		return types.NewError(fmt.Errorf("virtual model %s has no valid targets", vm.Name), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	switch vm.Mode {
	case model.VirtualModelModeSpeed:
		return virtualSpeedMode(c, info, vm, targets)
	case model.VirtualModelModeQuality:
		return virtualQualityMode(c, info, vm, targets)
	default:
		return types.NewError(fmt.Errorf("unknown virtual model mode: %s", vm.Mode), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
}

// ---------------- 速度模式：竞速 ----------------

// resolveHeadStartTarget 根据胜者记录解析抢跑分支，返回 target 索引与锁定渠道（0=不锁定）。
// 规则：target.Model 与记录模型匹配；target.ChannelId>0 时必须与记录渠道一致（配置已变更则视为失效）；
// target.ChannelId==0 时命中并锁定记录的渠道。无匹配返回 -1。
func resolveHeadStartTarget(targets []model.VirtualModelTarget, rec *service.VirtualWinnerRecord) (idx int, forcedChannelId int) {
	if rec == nil {
		return -1, 0
	}
	for i, t := range targets {
		if t.Model != rec.Model {
			continue
		}
		if t.ChannelId > 0 {
			if t.ChannelId == rec.ChannelId {
				return i, 0 // target 已固定该渠道，无需额外锁定
			}
			continue
		}
		return i, rec.ChannelId // 自动选择渠道：锁定上次胜者渠道
	}
	return -1, 0
}

// resolveHeadStart 决定本次请求是否启用抢跑：返回抢跑分支索引与锁定渠道，-1 表示全量并发
func resolveHeadStart(c *gin.Context, info *relaycommon.RelayInfo, vm *model.VirtualModel, targets []model.VirtualModelTarget) (int, int) {
	headStartMs := vm.HeadStartNonStreamMs
	if info.IsStream {
		headStartMs = vm.HeadStartStreamMs
	}
	if headStartMs <= 0 {
		return -1, 0
	}
	rec, ok := service.GetVirtualModelWinner(info.TokenId, vm.Name)
	if !ok {
		return -1, 0
	}
	idx, forcedChannelId := resolveHeadStartTarget(targets, rec)
	if idx < 0 {
		return -1, 0
	}
	if forcedChannelId > 0 {
		// 锁定渠道需仍启用，失效则清理记录并回退全量并发
		ch, err := model.CacheGetChannel(forcedChannelId)
		if err != nil || ch == nil || ch.Status != common.ChannelStatusEnabled {
			service.DeleteVirtualModelWinner(info.TokenId, vm.Name)
			return -1, 0
		}
	}
	logger.LogInfo(c, fmt.Sprintf("virtual model %s head start: branch #%d (%s) first, %d ms",
		vm.Name, idx, targets[idx].Model, headStartMs))
	return idx, forcedChannelId
}

func virtualSpeedMode(c *gin.Context, info *relaycommon.RelayInfo, vm *model.VirtualModel, targets []model.VirtualModelTarget) *types.NewAPIError {
	n := len(targets)
	firstCh := make(chan int, n)
	doneCh := make(chan *virtualBranchOutcome, n)
	decisions := make([]chan bool, n)
	cancels := make([]context.CancelFunc, n)
	writers := make([]*raceWriter, n)
	launched := make([]bool, n)

	// 懒启动分支：首次调用时创建 raceWriter/裁决通道并启动 goroutine
	launch := func(idx int, forcedChannelId int) {
		if launched[idx] {
			return
		}
		launched[idx] = true
		decisions[idx] = make(chan bool, 1)
		writers[idx] = newRaceWriter(idx, firstCh, decisions[idx])
		cancelCtx, cancel := context.WithCancel(c.Request.Context())
		cancels[idx] = cancel
		go func() {
			outcome := &virtualBranchOutcome{idx: idx}
			branchReq, reqErr := prepareBranchRequest(info, targets[idx].Model, false)
			if reqErr != nil {
				outcome.err = reqErr
			} else {
				outcome = runVirtualBranch(c, info, targets[idx], branchReq, writers[idx], cancelCtx, forcedChannelId)
				outcome.idx = idx
			}
			doneCh <- outcome
		}()
	}
	launchAllRemaining := func() {
		for i := range targets {
			if !launched[i] {
				launch(i, 0)
			}
		}
	}

	// 抢跑判定：有记录时只启动上次胜者分支 + 定时器，超时/失败后再启动其余分支
	headStartIdx, forcedChannelId := resolveHeadStart(c, info, vm, targets)
	var timer *time.Timer
	var timerCh <-chan time.Time
	if headStartIdx >= 0 {
		headStartMs := vm.HeadStartNonStreamMs
		if info.IsStream {
			headStartMs = vm.HeadStartStreamMs
		}
		launch(headStartIdx, forcedChannelId)
		timer = time.NewTimer(time.Duration(headStartMs) * time.Millisecond)
		timerCh = timer.C
	} else {
		launchAllRemaining()
	}

	remaining := n // 按目标总数计：分支或早或晚都会启动，doneCh 缓冲 n 无泄漏
	var lastErr *types.NewAPIError
	for remaining > 0 {
		select {
		case winnerIdx := <-firstCh:
			// 首个产出有效数据的分支胜出（抢跑分支与后启动分支一视同仁）
			// 先设置胜者下游目标，再发送裁决，避免胜者 Write 竞态读到空 target
			writers[winnerIdx].commit(c.Writer)
			for j := range decisions {
				if launched[j] {
					decisions[j] <- (j == winnerIdx)
				}
			}
			for j, cancel := range cancels {
				if launched[j] && j != winnerIdx {
					cancel()
				}
			}
			logger.LogInfo(c, fmt.Sprintf("virtual model %s race: branch #%d (%s) won",
				vm.Name, winnerIdx, targets[winnerIdx].Model))
			// 等待胜者完成，收集计费信息
			var winnerOutcome *virtualBranchOutcome
			for winnerOutcome == nil {
				out := <-doneCh
				if out.idx == winnerIdx {
					winnerOutcome = out
				}
			}
			// 记录本次胜者（覆盖旧记录并刷新 TTL），供后续请求抢跑
			if winnerOutcome.err == nil && winnerOutcome.channel != nil {
				tokenId, vmName, winModel, winChannelId := info.TokenId, vm.Name, targets[winnerIdx].Model, winnerOutcome.channel.Id
				gopool.Go(func() {
					service.RecordVirtualModelWinner(tokenId, vmName, winModel, winChannelId)
				})
			}
			settleVirtualBilling(c, info, winnerOutcome, winnerOutcome.info.VirtualBranchUsage, nil)
			return winnerOutcome.err
		case <-timerCh:
			// 抢跑超时：启动其余分支进入正常竞速（抢跑分支不取消，继续参与）
			timerCh = nil
			launchAllRemaining()
		case out := <-doneCh:
			remaining--
			if out.err != nil {
				lastErr = out.err
				logger.LogInfo(c, fmt.Sprintf("virtual model %s race: branch #%d (%s) failed: %s",
					vm.Name, out.idx, targets[out.idx].Model, out.err.Error()))
				// 抢跑分支在定时器到期前失败：立即启动其余分支
				if timerCh != nil {
					if timer != nil {
						timer.Stop()
					}
					timerCh = nil
					launchAllRemaining()
				}
			}
		}
	}
	// 全部分支失败
	if lastErr == nil {
		lastErr = types.NewError(errors.New("all virtual model branches failed"), types.ErrorCodeDoRequestFailed)
	}
	return lastErr
}

// ---------------- 质量模式：聚合 ----------------

const defaultAggregatorPromptTemplate = `The user's latest request has been answered independently by multiple AI models. Their answers are listed below. Some entries are not a text answer but one or more proposed tool calls, marked as "not executed". Please carefully compare and synthesize them, then provide a single final best-quality answer to the user's request. If the request requires calling a tool, issue the tool call yourself using the available tools instead of restating the proposals in text. Output only the final answer, do not mention these instructions.

{{answers}}`

// qualityCandidate 单个子模型参与聚合的候选内容：文本回答和/或工具调用提案
type qualityCandidate struct {
	modelName string
	content   string
	toolCalls []dto.ToolCallRequest
}

// extractBranchToolCalls 从分支的完整非流式响应体中提取标准 tool_calls；
// 无 tool_calls、非数组、解析失败或函数名全为空时返回 nil
func extractBranchToolCalls(body []byte) []dto.ToolCallRequest {
	raw := gjson.GetBytes(body, "choices.0.message.tool_calls")
	if !raw.IsArray() {
		return nil
	}
	var calls []dto.ToolCallRequest
	if err := common.UnmarshalJsonStr(raw.Raw, &calls); err != nil {
		return nil
	}
	valid := make([]dto.ToolCallRequest, 0, len(calls))
	for _, call := range calls {
		if strings.TrimSpace(call.Function.Name) != "" {
			valid = append(valid, call)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	return valid
}

// extractQualityCandidate 从分支完整响应体提取候选（文本回答和/或工具调用提案）。
// 内容为空且无工具调用时返回 ok=false。
func extractQualityCandidate(modelName string, body []byte) (qualityCandidate, bool) {
	content := gjson.GetBytes(body, "choices.0.message.content").String()
	toolCalls := extractBranchToolCalls(body)
	if strings.TrimSpace(content) == "" && len(toolCalls) == 0 {
		return qualityCandidate{}, false
	}
	return qualityCandidate{modelName: modelName, content: content, toolCalls: toolCalls}, true
}

// renderQualityCandidate 把单个候选渲染为聚合提示词中的条目。
// 纯文本条目保持 "[Model X]:\n<content>\n\n" 原格式；
// 工具调用以中性文本标注为未执行的提案（不使用模型特定标签，避免聚合模型原样回显），
// 真正的工具调用由聚合模型通过 function calling 发起。
func renderQualityCandidate(cand qualityCandidate) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Model %s]:\n", cand.modelName)
	hasContent := strings.TrimSpace(cand.content) != ""
	if hasContent {
		b.WriteString(cand.content)
	}
	if len(cand.toolCalls) > 0 {
		if hasContent {
			b.WriteString("\n\nThis model also proposed the following tool call(s) (not executed):\n")
		} else {
			b.WriteString("This model gave no text answer. It proposed the following tool call(s) (not executed):\n")
		}
		for i, call := range cand.toolCalls {
			if i > 0 {
				b.WriteString("\n")
			}
			fmt.Fprintf(&b, "%d. Tool: %s\n   Arguments: %s", i+1, call.Function.Name, normalizeArgumentsJSON(call.Function.Arguments))
		}
	}
	b.WriteString("\n\n")
	return b.String()
}

// buildQualityAnswers 拼接全部候选条目，填入聚合模板的 {{answers}}
func buildQualityAnswers(candidates []qualityCandidate) string {
	var b strings.Builder
	for _, cand := range candidates {
		b.WriteString(renderQualityCandidate(cand))
	}
	return b.String()
}

func virtualQualityMode(c *gin.Context, info *relaycommon.RelayInfo, vm *model.VirtualModel, targets []model.VirtualModelTarget) *types.NewAPIError {
	n := len(targets)
	doneCh := make(chan *virtualBranchOutcome, n)
	cancels := make([]context.CancelFunc, n)
	branchDone := make([]bool, n)

	for i, target := range targets {
		cancelCtx, cancel := context.WithCancel(c.Request.Context())
		cancels[i] = cancel
		go func(idx int, t model.VirtualModelTarget, bCtx context.Context) {
			writer := newCaptureWriter()
			outcome := &virtualBranchOutcome{idx: idx}
			branchReq, reqErr := prepareBranchRequest(info, t.Model, true)
			if reqErr != nil {
				outcome.err = reqErr
			} else {
				outcome = runVirtualBranch(c, info, t, branchReq, writer, bCtx, 0)
				outcome.idx = idx
			}
			if outcome.err == nil {
				outcome.body = writer.buf.Bytes()
			}
			doneCh <- outcome
		}(i, target, cancelCtx)
	}

	// 等待分支完成，支持触发数量 + 超时
	triggerCount := vm.QualityTriggerCount
	if triggerCount < 1 {
		triggerCount = 1 // 兜底：0/负数视为 1，避免永不触发
	}
	var timer *time.Timer
	var timerCh <-chan time.Time
	fired := false
	successCount := 0
	outcomes := make([]*virtualBranchOutcome, 0, n)
	var lastErr *types.NewAPIError

	for completed := 0; completed < n; {
		select {
		case out := <-doneCh:
			completed++
			branchDone[out.idx] = true
			outcomes = append(outcomes, out)
			if out.err != nil {
				lastErr = out.err
				logger.LogInfo(c, fmt.Sprintf("virtual model %s quality: branch #%d (%s) failed: %s",
					vm.Name, out.idx, targets[out.idx].Model, out.err.Error()))
				continue
			}
			successCount++
			if vm.QualityWaitMs > 0 && !fired && successCount >= triggerCount {
				fired = true
				timer = time.NewTimer(time.Duration(vm.QualityWaitMs) * time.Millisecond)
				timerCh = timer.C
				logger.LogInfo(c, fmt.Sprintf("virtual model %s quality: trigger count %d reached, waiting up to %d ms for remaining branches",
					vm.Name, triggerCount, vm.QualityWaitMs))
			}
		case <-timerCh:
			timerCh = nil
			for idx, cancel := range cancels {
				if cancel != nil && !branchDone[idx] {
					cancel()
				}
			}
			logger.LogInfo(c, fmt.Sprintf("virtual model %s quality: wait timeout after %d ms, cancelling unfinished branches",
				vm.Name, vm.QualityWaitMs))
		}
	}
	if timer != nil {
		timer.Stop()
	}

	// 收集成功分支的候选（文本回答和/或工具调用提案）与 usage
	candidates := make([]qualityCandidate, 0, n)
	usages := make([]*dto.Usage, 0, n+1)
	for _, out := range outcomes {
		if out.err != nil {
			continue
		}
		cand, ok := extractQualityCandidate(targets[out.idx].Model, out.body)
		if !ok {
			logger.LogInfo(c, fmt.Sprintf("virtual model %s quality: branch #%d (%s) returned empty answer",
				vm.Name, out.idx, targets[out.idx].Model))
			continue
		}
		if len(cand.toolCalls) > 0 {
			logger.LogInfo(c, fmt.Sprintf("virtual model %s quality: branch #%d (%s) proposed %d tool call(s)",
				vm.Name, out.idx, targets[out.idx].Model, len(cand.toolCalls)))
		}
		candidates = append(candidates, cand)
		if out.info != nil && out.info.VirtualBranchUsage != nil {
			usages = append(usages, out.info.VirtualBranchUsage)
		}
	}
	if len(candidates) == 0 {
		if lastErr != nil {
			return lastErr
		}
		return types.NewError(errors.New("all virtual model branches failed or returned empty answers"), types.ErrorCodeDoRequestFailed)
	}

	// 组装聚合请求
	agg, err := vm.GetAggregator()
	if err != nil || agg == nil {
		return types.NewError(fmt.Errorf("virtual model %s has no valid aggregator", vm.Name), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	template := agg.PromptTemplate
	if strings.TrimSpace(template) == "" {
		template = defaultAggregatorPromptTemplate
	}
	aggInstruction := strings.ReplaceAll(template, "{{answers}}", buildQualityAnswers(candidates))

	textReq := info.Request.(*dto.GeneralOpenAIRequest)
	aggReq, err := common.DeepCopy(textReq)
	if err != nil {
		return types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	aggReq.SetModelName(agg.Model)
	aggReq.Messages = append(aggReq.Messages, dto.Message{
		Role:    "user",
		Content: aggInstruction,
	})

	// 聚合分支：直接写真实下游，stream 沿用客户端原始设置
	aggTarget := model.VirtualModelTarget{
		Model:     agg.Model,
		ChannelId: agg.ChannelId,
		Group:     agg.Group,
	}
	aggOutcome := runVirtualBranch(c, info, aggTarget, aggReq, c.Writer, c.Request.Context(), 0)
	if aggOutcome.err != nil {
		return aggOutcome.err
	}
	if aggOutcome.info.VirtualBranchUsage != nil {
		usages = append(usages, aggOutcome.info.VirtualBranchUsage)
	}

	// 日志记录参与聚合的子模型，便于追溯最终答案的参考来源；有工具调用提案时一并记录
	candNames := make([]string, 0, len(candidates))
	proposalNames := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		candNames = append(candNames, cand.modelName)
		if len(cand.toolCalls) == 0 {
			continue
		}
		toolNames := make([]string, 0, len(cand.toolCalls))
		for _, call := range cand.toolCalls {
			toolNames = append(toolNames, call.Function.Name)
		}
		proposalNames = append(proposalNames, fmt.Sprintf("%s(%s)", cand.modelName, strings.Join(toolNames, ", ")))
	}
	extraContent := []string{fmt.Sprintf("虚拟模型聚合：%s → 聚合模型 %s", strings.Join(candNames, ", "), agg.Model)}
	if len(proposalNames) > 0 {
		extraContent = append(extraContent, "子模型工具调用提案："+strings.Join(proposalNames, ", "))
	}
	settleVirtualBilling(c, info, aggOutcome, sumUsages(usages), extraContent)
	return nil
}

// sumUsages 汇总多个分支的 usage（质量模式统一结算）
func sumUsages(usages []*dto.Usage) *dto.Usage {
	var sum *dto.Usage
	for _, u := range usages {
		if u == nil {
			continue
		}
		if sum == nil {
			copied := *u
			sum = &copied
			continue
		}
		sum.PromptTokens += u.PromptTokens
		sum.CompletionTokens += u.CompletionTokens
		sum.TotalTokens += u.TotalTokens
		sum.PromptCacheHitTokens += u.PromptCacheHitTokens
		sum.PromptTokensDetails.CachedTokens += u.PromptTokensDetails.CachedTokens
		sum.PromptTokensDetails.AudioTokens += u.PromptTokensDetails.AudioTokens
		sum.CompletionTokenDetails.AudioTokens += u.CompletionTokenDetails.AudioTokens
	}
	return sum
}

// settleVirtualBilling 以主 RelayInfo 统一结算一次（渠道额度归属记到最后使用的分支渠道）
func settleVirtualBilling(c *gin.Context, mainInfo *relaycommon.RelayInfo, lastOutcome *virtualBranchOutcome, usage *dto.Usage, extraContent []string) {
	if lastOutcome != nil && lastOutcome.info != nil {
		inheritBranchModelInfo(mainInfo, lastOutcome.info)
	}
	service.PostTextConsumeQuota(c, mainInfo, usage, extraContent)
}

// inheritBranchModelInfo 参照模型映射机制，把分支实际采用的模型记录到主 RelayInfo：
// 日志模型名仍为虚拟模型名，other 中的 is_model_mapped/upstream_model_name 展示真实上游模型。
// 若分支渠道自身配置了模型映射，分支 ChannelMeta 已带最终 UpstreamModelName，直接继承。
func inheritBranchModelInfo(mainInfo *relaycommon.RelayInfo, branchInfo *relaycommon.RelayInfo) {
	if branchInfo.ChannelMeta == nil {
		return
	}
	mainInfo.ChannelMeta = branchInfo.ChannelMeta
	if mainInfo.UpstreamModelName == "" {
		// 分支渠道未做模型映射时，用分支的目标模型名
		mainInfo.UpstreamModelName = branchInfo.OriginModelName
	}
	mainInfo.IsModelMapped = true
	// 继承分支的首响应时间：主 RelayInfo 的 FirstResponseTime 是哨兵值（StartTime-1s），
	// 不继承会导致日志 frt 缺失/为负（流式由分支 SSE 首个 chunk 触发 SetFirstResponseTime）
	if !branchInfo.FirstResponseTime.IsZero() {
		mainInfo.FirstResponseTime = branchInfo.FirstResponseTime
	}
	// 继承分支的流状态，保证流式请求的 stream_status 日志完整
	if branchInfo.StreamStatus != nil {
		mainInfo.StreamStatus = branchInfo.StreamStatus
	}
}
