# 前端开发规范

本文档定义前端项目的开发规范与最佳实践，供开发与 AI 助手共同遵循。具体依赖与脚本以 `package.json` 为准。

---

## 一、项目概览

### 技术栈

| 类别     | 技术 |
|----------|------|
| 包管理   | Bun |
| 框架     | React 19、TypeScript |
| 数据与请求 | @tanstack/react-query、axios、Zustand |
| 路由     | @tanstack/react-router |
| 表格与列表 | @tanstack/react-table、@tanstack/react-virtual |
| 国际化   | i18next、react-i18next、i18next-browser-languagedetector |
| 日期     | Day.js |
| UI 与样式 | Base UI、Hugeicons、Tailwind CSS、clsx / class-variance-authority |
| 表单     | React Hook Form、Zod |
| 图表     | @visactor/vchart、@visactor/react-vchart |
| 工具     | qrcode.react、prettier、eslint、vitest（可选）|

优先选用成熟、维护良好的开源库；仅在现有库无法满足或需特殊适配时自行实现，并评估可维护性与通用性。

---

## 二、目录

- [一、项目概览](#一项目概览)
- [二、目录](#二目录)
- [三、开发规范](#三开发规范)
  - [3.1 国际化](#31-国际化)
  - [3.2 代码风格与类型](#32-代码风格与类型)
  - [3.3 组件](#33-组件)
  - [3.4 性能](#34-性能)
  - [3.5 状态管理](#35-状态管理)
  - [3.6 API 请求](#36-api-请求)
  - [3.7 表单](#37-表单)
  - [3.8 路由](#38-路由)
  - [3.9 错误处理](#39-错误处理)
  - [3.10 样式](#310-样式)
  - [3.11 文件组织](#311-文件组织)
  - [3.12 可访问性](#312-可访问性)
  - [3.13 安全](#313-安全)
  - [3.14 测试](#314-测试)
  - [3.15 依赖管理](#315-依赖管理)
  - [3.16 构建与部署](#316-构建与部署)
- [四、协作与提交](#四协作与提交)
- [更新日志](#更新日志)

---

## 三、开发规范

### 3.1 国际化

- **页面文本**：所有面向用户的文案均需支持 i18n，使用 `useTranslation()` 的 `t()` 进行翻译。
- **使用场景**  
  - **React 组件**：必须使用 `const { t } = useTranslation()`，以保证语言切换时组件会重新渲染。  
  - **非 React 环境**（工具函数、常量、类方法）：可使用 `import { t } from 'i18next'`；此类用法不会随语言切换自动更新，仅在不依赖响应式更新的场景使用。  
  - 即使父组件已使用 `useTranslation()`，子组件仍应自行使用，以保证独立性。
- **专有名词**：品牌、产品、技术术语等可保留英文（如 API、React、TypeScript）；若有约定俗成的译法则使用翻译。
- **翻译键**：使用有层级、语义清晰的键名，如 `dashboard.overview.title`，并保持命名一致。

- **枚举与文案（常量中的 i18n）**  
  各 feature 的 `constants.ts` 中常出现「枚举/状态 + 展示文案」或「成功/错误消息」，须统一约定以免遗漏 i18n、用法混乱：  
  - **成功/错误/提示类消息**（如 `SUCCESS_MESSAGES`、`ERROR_MESSAGES`）：常量值仅表示 **i18n 键**（与英文 fallback 同字面量）。展示时**必须**通过 `t()` 使用，例如 `toast.success(t(SUCCESS_MESSAGES.API_KEY_CREATED))`、`toast.error(t(ERROR_MESSAGES.UNEXPECTED))`，**禁止**直接 `toast.success(SUCCESS_MESSAGES.xxx)` 当作最终文案。  
  - **状态/选项的 label**：在常量中统一用 **labelKey**（字符串，即 i18n 键），组件中通过 `t(config.labelKey)` 渲染；或约定用 `label` 存与 en 一致的 key 字符串，组件用 `t(config.label)`。同一 feature 内只采用一种方式，避免混用。  
  - **新增此类常量时**：同步在 `src/i18n/static-keys.ts` 中登记对应 key（若项目用其做提取），或确保文案以 `t('...')` 字面量形式出现以便扫描，避免遗漏翻译。

### 3.2 代码风格与类型

- **表达式**：禁止 2 层及以上嵌套三元表达式；改用 `if-else`、提前返回或抽取函数。单层三元可保留，但需简洁。
- **可读性**：控制函数圈复杂度，复杂逻辑拆成小函数；变量与函数命名需有意义，遵循驼峰等常规约定。
- **TypeScript**：避免 `any`，优先具体类型或 `unknown`；为参数与返回值显式标注类型；仅类型用途的导入使用 `import type { X } from '...'`。
- **类型检查**：每次改动 TypeScript 或 TSX 代码后都要执行类型检查（如 `bun run typecheck`）；若出现类型错误，须修复至无错误为止，不得遗留。
- **解构**：对象非必要不要进行解构，特别是组件的 props；直接使用 `props.xxx` 更清晰，避免不必要的解构增加代码复杂度。

### 3.3 组件

- 使用函数式组件与 Hooks，单一职责；组件 props 须有明确类型（接口或类型别名）。
- **Props 使用**：组件 props 非必要不要解构，直接使用 `props.xxx` 访问属性，保持代码清晰（详见 [3.2 代码风格与类型](#32-代码风格与类型)）。
- 单文件超过约 200 行时考虑拆分子组件或将逻辑抽到自定义 Hooks；类型定义可与组件同文件或放在同模块的 `types` 中。

### 3.4 性能

- **React**：合理使用 `useMemo`、`useCallback` 减少无效重渲染；避免在渲染路径中创建新对象/数组；必要时使用 `React.memo`。
- **代码分割**：使用 `React.lazy` 与动态 `import` 做按需加载，控制首屏与路由体积。
- **资源**：图片选用合适格式与尺寸，大列表考虑虚拟滚动（如 @tanstack/react-virtual），大量图片考虑懒加载。

### 3.5 状态管理

- 使用 Zustand 的 `create` 定义 store，并为 state 与 actions 定义清晰类型。
- 组件内优先用选择器订阅，避免整 store 订阅导致多余渲染，例如：`const user = useAuthStore((s) => s.auth.user)`。
- 需持久化的状态在 store 内读写 localStorage，并在初始化时恢复。
- Store 按功能放在 `src/stores/`，单文件职责清晰，命名表意明确。

### 3.6 API 请求

- **React Query**：数据获取用 `useQuery`，变更用 `useMutation`；为每个查询配置唯一 `queryKey`（建议数组形式、层级一致）；在 `onSuccess` 中对相关 query 做 `invalidateQueries`，可配合乐观更新。服务端错误统一通过 `handleServerError` 处理（详见 [3.9 错误处理](#39-错误处理)）。
- **Axios**：使用项目统一的 `api` 实例（含 `baseURL`、`headers`、`withCredentials: true`）；GET 默认请求去重，特殊请求可通过配置关闭；认证与通用错误在拦截器中处理。

### 3.7 表单

- 使用 React Hook Form + Zod：在功能模块的 `lib/` 下定义 schema，并用 `z.infer` 导出表单类型；`useForm` 配合 `@hookform/resolvers/zod` 做校验。
- 提交逻辑放在 `onSubmit`，展示加载与错误状态；成功后视场景重置表单或关闭弹窗。服务端校验错误映射到对应字段并展示（字段级错误展示方式见 [3.9 错误处理](#39-错误处理)）。

### 3.8 路由

- 使用 TanStack Router，路由文件位于 `src/routes/`，通过 `createFileRoute` 定义；搜索参数用 Zod schema + `validateSearch` 校验。
- 在 `beforeLoad` 中做认证与重定向，避免不必要的请求；嵌套结构用布局路由与 `_authenticated` 等前缀，子路由通过 `<Outlet />` 渲染。
- 导航使用 `useNavigate` 或 `Link`，保持类型安全，避免直接操作 `window.location`。

### 3.9 错误处理

- **服务端错误**：统一使用 `handleServerError`，在 React Query 全局配置与拦截器中接入；按 HTTP 状态码给出合适提示，文案使用 i18n。
- **展示**：使用 `toast.error` 等统一方式；路由级错误由 `errorComponent` 承接，提供友好错误页并记录便于排查的信息。
- **表单**：校验与服务端错误映射到字段后，在字段下方展示；使用 `form.setError` 等与表单库一致的方式。

### 3.10 样式

- 以 Tailwind 工具类为主，动态类名用 `cn()` 合并；非动态场景避免内联样式。
- 响应式采用移动优先与 Tailwind 断点（`sm:`、`md:`、`lg:` 等）；主题与暗色用 CSS 变量与 `dark:`，自定义样式集中在 `src/styles/`，组件内尽量少写自定义 CSS。
- **禁止把 px 任意值改写成 spacing 刻度类**：`styles/theme-presets.css` 的 `[data-theme-scale='sm'|'lg']` 会把 `--spacing` 覆盖为 `0.225rem` / `0.28rem`，而 Tailwind v4 的 `max-w-50`、`p-4` 等刻度类是 `calc(var(--spacing) * N)`。因此 `max-w-[200px]`（绝对 200px）与 `max-w-50`（默认 200px、紧凑 180px、宽松 224px）**并不等价**。Tailwind 语言服务提出的「can be written as …」建议在本项目属于误报，需保留原 px 写法；确有需要随密度缩放时，才显式使用刻度类。

### 3.11 文件组织

- **功能模块**：置于 `src/features/<feature>/`，内含 `components/`、`lib/`、`hooks/`，以及按需的 `api.ts`、`types.ts`、`constants.ts`、入口组件等。
- **通用**：通用组件放 `src/components/`，通用工具与类型放 `src/lib/`；组件文件 PascalCase，工具/类型文件 kebab-case 或 `types.ts`，类型使用 PascalCase 命名并 `export type`。

### 3.12 可访问性

- 使用语义化 HTML（如 `header`、`nav`、`main`、`footer`），表单用 `label` 关联输入。
- 保证键盘可操作与焦点顺序合理；必要时使用 ARIA（如 `aria-label`、`aria-expanded`、`aria-hidden`）；装饰性图标加 `aria-hidden="true"`，重要信息提供文本等价。
- 对比度满足 WCAG 2.1 AA（正文至少 4.5:1）。

### 3.13 安全

- 认证与权限在路由与接口层校验；敏感操作增加二次确认等。
- 前后端均做数据校验（如 Zod），不信任仅前端校验；敏感信息不落前端存储，配置用环境变量，禁止硬编码密钥。
- 依赖 React 默认转义，慎用 `dangerouslySetInnerHTML`；跨域与 Cookie 使用 `withCredentials` 并按后端要求处理 CSRF。

### 3.14 测试

- 工具函数与纯逻辑优先单元测试（Vitest），测试文件 `*.test.ts`；组件用 React Testing Library 测交互与行为，避免测实现细节。
- 关键流程补充集成与 E2E（如 MSW 模拟 API、Playwright/Cypress）；核心功能目标覆盖率 80% 以上，关注业务路径与关键分支。

### 3.15 依赖管理

- 使用 **Bun**：`bun install`、`bun add <pkg>`、`bun add -d <pkg>`、`bun remove <pkg>`、`bun pm ls`、`bun update` 等。
- 新增依赖前评估维护情况、体积与许可；生产与开发依赖区分清楚，版本用 `^`/`~` 控制，定期更新以获取安全修复。

### 3.16 构建与部署

- 使用 Rsbuild，配置见 `rsbuild.config.ts`；脚本以 `package.json` 为准（如 `bun run dev`、`bun run build`、`bun run typecheck`、`bun run lint`、`bun run format`），包管理见 [3.15 依赖管理](#315-依赖管理)。
- 代码分割与懒加载策略见 [3.4 性能](#34-性能)；资源使用合适格式与压缩，环境变量用 `.env` 且以 `VITE_` 前缀，不在代码中硬编码。
- **发布前**：执行 typecheck、lint、format 检查，完成生产构建并检查产物体积与环境变量配置。

---

## 四、协作与提交

- 提交信息清晰、符合项目约定，描述变更内容与原因，中英文统一即可。
- 变更需经过代码审查，符合本文档规范，并关注质量、性能与安全。
- 重大功能或规范变更时更新相关文档与 `AGENTS.md`。

---

## 更新日志

- **2026-01-28**：初始版本（国际化、代码、组件、类型等基础规范）。
- **2026-01-28**：补充状态管理、API、表单、路由、错误处理、样式、文件组织、可访问性、安全、测试、依赖与构建部署规范。
- **2026-01-29**：重组文档结构，合并重复内容，明确主次与交叉引用。
- **2026-01-31**：在 3.2 中补充「类型检查」要求：改动 TS/TSX 后须执行 typecheck 并修复至无错。
- **2026-08-25**：游乐场实现「上传文件/上传照片/截图/拍照」四功能：复用 `ai-elements/prompt-input` 附件能力；图片压缩为 JPEG dataURL 并以 `image_url` 发送；文本类文件内容内联进消息文本；截图用 `getDisplayMedia`、拍照用 `getUserMedia` 弹窗捕获；附件仅内存保存（localStorage 中剥离 url）。新增 `MessageAttachment` 类型、`attachment-utils.ts`、`camera-capture-dialog.tsx`、`message-attachments.tsx` 及对应单测。
- **2026-08-26**：模型元数据编辑侧栏（/models/metadata）移除价格配置区块，改为跳转「系统设置 → 计费 → 模型定价」的链接（`MODEL_PRICING_SETTINGS_URL`）。原因：该区块通过 `/api/option/`（需 RootAuth）写入全局倍率配置，与计费设置页写入同一批 key，但对非 root 管理员读写均静默失效，且不支持 `CreateCacheRatio` 与表达式计费，易造成"配置不生效"的误解。表单 schema 剔除 7 个价格字段并导出 `modelFormSchema` 供测试；新增对应单测与 6 语言 i18n 文案。
- **2026-08-26**：/image-debug 页面的模型/分组下拉只显示有效选项：后端 `GET /api/user/models`、`GET /api/user/self/groups` 新增可选 `endpoint` 查询参数（逗号分隔端点类型，缺省行为不变），仅返回支持对应端点（如 `image-generation`/`image-edit`，依据 `model.GetModelSupportEndpointTypes`）的模型及包含它们的分组；前端新增 `getModeEndpoints`/`resolveSelection` 纯函数（`features/image-debug/lib/selection.ts` + 单测），按文生图/图生图模式动态传参并自动修正失效选中值。后端配套 `controller/endpoint_filter.go` 及集成测试。
- **2026-08-26**：模型编辑端点模板（`features/models/constants.ts` 的 `ENDPOINT_TEMPLATES`）新增 `openai-video`（`POST /v1/videos`），便于为异步视频生成模型（如阿里万相3.0）配置 OpenAI 兼容视频任务端点。
- **2026-08-26**：/image-debug 页面新增「视频」调试 Tab（`openai-video` 端点）：支持文生视频/首帧生视频/参考生视频（可传 1-3 张图转 Base64 dataURL）、宽高比/分辨率/时长（2-30 秒或 -1 智能时长）参数，提交 `POST /pg/videos` 后轮询 `GET /pg/videos/:task_id` 展示进度与结果视频；新增 `video-debug-tab`/`video-debug-form`/`video-result` 组件、`lib/video-payload.ts`/`lib/file-utils.ts` 及单测；后端配套 `/pg/videos` 路由（Playground → RelayTask 流程）与 `resolveVideoRelayMode` 路径识别（distributor）及单测；i18n 六语言新增 18 个文案。
- **2026-08-26**：修复视频调试无限转圈：`GET /pg/videos/:task_id` 现在与 `/v1/videos/:task_id` 一样返回 OpenAI 兼容视频格式（`relay/relay_task.go` 的 `isOpenAIVideoAPIPath` 同时识别 `/pg/videos/` 前缀）；阿里 `ConvertToOpenAIVideo` 改为从数据库实时字段（`task.Status`/`task.GetResultURL()`）读取状态与视频地址，消除 stuck-queued 问题。
- **2026-08-26**：模型定价「添加模型定价」（/system-settings/billing/model-pricing）的模型名称字段支持「输入 + 下拉选择」：候选来自 `GET /api/channel/models_enabled`（启用渠道配置的模型 + 启用虚拟模型），并排除当前定价草稿中已设置定价的模型；仍支持手动输入任意模型名。新增 `buildModelNameOptions` 纯函数（`features/system-settings/models/model-name-options.ts` + 单测），`ModelPricingEditorPanel`/`ModelPricingSheet` 新增 `modelNameOptions` 属性并复用现有 `Combobox`（`allowCustomValue`）；i18n 六语言新增 1 个文案。
- **2026-08-26**：/image-debug 页面提示词一键 AI 优化：图片/视频表单提示词区新增「优化模型」下拉 + 「AI 优化」按钮，复用 `POST /pg/chat/completions`（非流式、携带当前分组、走 playground 计费）以用户选择的文本模型润色提示词并直接替换输入框内容；新增 `PromptOptimizer` 共享组件、`lib/prompt-optimizer.ts` 纯函数（构建请求体/解析响应/错误提取）+ 单测、文档 `docs/prompt-optimizer.md`；i18n 六语言新增 6 个文案。
- **2026-08-26**：优化模型候选列表支持筛选与排序：候选经 `GET /api/user/models?endpoint=openai` 仅保留支持 OpenAI 聊天端点的文本模型（`TEXT_MODEL_ENDPOINTS` 常量），排除图片/视频/精选/向量化等非文本模型，并按名称不区分大小写自然序排序（`sortModelOptions` 纯函数 + 单测）。
- **2026-08-26**：优化模型选择支持记忆：上次使用的优化模型保存到浏览器 localStorage（键 `image-debug-prompt-optimize-model`，`PROMPT_OPTIMIZE_MODEL_STORAGE_KEY` 常量），再次进入 /image-debug 时作为默认选择；候选加载后校验存储值仍在列表中，失效则回退第一个（`getStoredOptimizeModel`/`saveStoredOptimizeModel`/`resolveStoredModel` 纯函数 + 单测）。
- **2026-08-28**：AI 优化提示词候选模型改为管理员指定：后端 `models` 表新增 `prompt_optimize` 字段（int 0/1 默认 0，`Update()` Select 白名单同步），`GET /api/user/models` 新增 `?prompt_optimize=true` 过滤（`filterPromptOptimizeModels` + 单测）；/models/metadata 编辑抽屉新增「可用于 AI 优化提示词」开关（`modelFormSchema` + Switch + 单测）；/image-debug 候选 = 标记 ∩ 用户可用 ∩ openai 端点。
- **2026-08-28**：视频提示词 AI 优化升级为分镜头脚本：按表单时长生成以 5 秒为单位的分镜（前端计算 `ceil(时长/5)` 写入用户消息；-1 智能时长由模型自定；≤0 按 5 秒）；视频表单输入图片以「文本 + image_url」多模态消息一并传给优化模型（`OptimizeContentPart` 类型，后端 ParseContent 原生支持）；`VIDEO_PROMPT_OPTIMIZE_SYSTEM_PROMPT` 重写；新增 6 个单测用例；i18n 六语言新增 3 键并移除废弃键 `No text models available`。
- **2026-08-28**：修复「可用于 AI 优化提示词」标记对非精确名称规则不生效：`?prompt_optimize=true` 过滤原先仅按模型名精确匹配元数据记录，前缀/后缀/包含规则（如以「前缀」标记 `qwen3.8`）下的实际模型（`qwen3.8-*`）无法命中，导致候选为空。改为 `GetPromptOptimizeModels()` 返回标记记录、`matchesPromptOptimizeModel` 按 `name_rule` 匹配（与 updatePricing 的元数据匹配方式一致）；新增 `TestGetUserModelsPromptOptimizeFilterNameRule` 覆盖前缀/后缀/包含三种规则。
- **2026-08-27**：/usage-logs/task 任务日志新增详情弹窗与结果下载：Details 列新增眼睛图标入口，所有人可打开任务详情弹窗（基础信息 + 输入 + 失败原因；渠道/用户行仅管理员）；管理员额外可见「最后一次上游轮询」区块（后端新增 `poll_record` 字段记录每轮轮询的方法/URL/状态码/请求体/响应体，仅 `GET /api/task/` 管理员接口下发）；弹窗内「下载生成结果」按钮仅对本人提交的 SUCCESS 任务显示（Suno 下载 `audio_url` 音频，其余走 `/v1/videos/:task_id/content` 代理，fetch→blob 失败回退新标签页）。新增 `task-details-dialog.tsx`、`lib/download.ts`（`resolveTaskDownloads`/`canDownloadTaskResult`/`extFromContentType` 纯函数 + 单测）；`TaskLog` 类型补充 `result_url`/`properties`/`poll_record`/`quota`/`start_time` 字段；i18n 六语言新增 11 个文案。
- **2026-08-27**：修复非管理员访问 /usage-logs/task（及 /usage-logs/drawing）报 404：`api.ts` 中 `getUserTaskLogs`/`getUserMidjourneyLogs` 传入的 endpoint 缺少尾斜杠，与 `self` 拼接后变成 `/api/taskself`、`/api/mjself`，命中不到后端 `GET /api/task/self`、`GET /api/mj/self` 路由。抽出 `lib/api-path.ts`（`withTrailingSlash`/`buildApiPath`/`buildStatsPath` 纯函数 + 单测）统一做尾斜杠规范化，`fetchLogStats` 的 `stat` 拼接也改为复用该 helper，避免同类问题复发。
- **2026-08-27**：清理后端 linter 告警（staticcheck S1023/S1009/S1028、gopls infertypeargs/simplifyrange/simplifycompositelit/QF1003、unusedfunc/unusedparams），删除 6 个无引用函数与 2 个废弃常量，`mcp_server.go` 的 `logger.LogError(nil, …)` 改为传 `ctx` 以恢复日志的 request_id 关联。角色与 MJ 动作两处 if/else→switch 改写补了 `controller/user_permissions_test.go`、`service/midjourney_cover_action_test.go` 锁定行为。前端 3 处 Tailwind「可改用 spacing 刻度」建议经核实为误报（见 3.10），予以保留原 px 写法。
- **2026-09-01**：渠道级独立重试次数：`channels` 表新增 `retry_times` 列（*int 默认 0；0=跟随全局 / -1=禁止该渠道重试 / N>0=该渠道重试 N 次，覆盖全局）。后端 `controller/relay.go` 新增 `resolveChannelAttempts`/`computeExtraRetryBudget`，轮次循环/fallback/亲和性锁定/检测命中四分支按渠道覆盖解析，首轮预算补偿保证无覆盖时行为不变；`SetupContextForSelectedChannel` 注入 `ContextKeyChannelRetryTimes`；`validateChannel` 校验 ≥-1。前端渠道编辑抽屉 Routing & Overrides 新增「渠道重试次数」输入（-1~50），`channel-form.ts` schema/转换同步；文档 `docs/channel-retry-times.md`；i18n 六语言新增 2 键；顺带修复 `channel-actions.ts` 存量 TS 错误（`response.time` possibly undefined）。
- **2026-10-09**：/dashboard/models 与 /dashboard/users 图表图例改为「首次点击隔离、后续点击叠加」多选交互。根因：VChart/vrender 的离散图例 `selectMode` 只认 `'multiple'` 与 `'single'`，此前写成非法值 `'multi'` 会静默退化为单选隔离，导致改动无效果。原生两种模式都不满足需求，故接管图例点击：新增纯函数 `lib/legend-selection.ts`（用「上次选中集」与本次 `currentSelected` 的对称差反推被点击项 + 隔离/叠加状态机，`createInitialLegendState`/`computeLegendSelection`/`resolveLegendClick`）与 hook `hooks/use-legend-isolate.ts`（`onReady`/`onLegendItemClick` 调 `setLegendSelectedDataById`）；新增通用组件 `components/ui/vchart-legend-isolate.tsx`（每实例独立状态，可同页多图共存），`model-charts`/`consumption-distribution-chart`/`user-charts` 统一改用它；`charts.ts` 用 `makeSeriesLegend()` 统一给可见图例设 `id=SERIES_LEGEND_ID`、`filter:false`、`selectMode:'multiple'`（饼图保持默认多选不变）。新增 `legend-selection.test.ts` 及 `charts.test.ts` 图例配置断言防回归。
- **2026-10-10**：渠道新增三类价格系数（总价格系数 / 七项单项系数：输入·补全·缓存读·缓存写·图像输入·音频输入·音频输出 / 时间段系数，支持跨天、重叠取第一条、服务器本地时间），三者独立配置并在常规计费外累乘生效；`0`=免费、留空=1（后端以 `*float64` 区分「未配置」与「显式 0」）。存储于渠道 `setting.price`（无数据库迁移）。后端新增 `dto/channel_price_settings.go`（`Validate`/`Resolve`）与 `relay/common/channel_price.go` 请求期解析；预扣费五分支（量计费/usePrice/follow/PerCall/tiered）与结算全路径（文本/音频/实时/表达式/任务异步差额）应用系数，消费日志记录非 1 系数（`other.channel_price_factors`）。前端新增 `price-time-windows-editor.tsx` 时段系数编辑器与抽屉「Channel Price Factors」卡片，`channel-form.ts` 增加 schema/解析/序列化（显式 0 保留、未配置不写入）；`/usage-logs/common` 日志详情「Billing Details」在分组倍率后展示渠道系数行（`lib/format.ts` 新增 `getChannelPriceFactorEntries`/`CHANNEL_PRICE_FACTOR_LABELS`，`details-dialog.tsx` 渲染，历史日志无该字段时自动隐藏）；文档 `docs/channel-price-ratio.md`；i18n 六语言新增 17 键；新增 `dto/channel_price_settings_test.go`、`relay/helper/channel_price_test.go`、`service/channel_price_test.go` 及 `channel-form.test.ts`/`format.test.ts`/`details-dialog.test.tsx` 价格系数用例。
- **2026-11-15**：新增 `/audio-debug` 音频调试页（TTS 文本转语音 / ASR 语音转文字，支持上传与麦克风录音）。后端新增 `POST /pg/audio/speech|transcriptions|translations`（`controller.Playground` 按 `RelayMode` 切到 `RelayFormatOpenAIAudio`），`Path2RelayMode` 识别 `/pg/audio/*`；`middleware/distributor.go` 抽出 `normalizeAudioRelayPath` 复用 `/v1/audio/*` 判定，并从已解析的 `ModelRequest.Group` 复用 playground 分组覆盖（避免 multipart 音频体被重复整包解析）；`relay/channel/openai` 重建 ASR multipart 时剔除内部字段 `group`，防止透传上游。前端 `features/audio-debug/`（模型/分组按 tts、asr 端点过滤，`lib/payload.ts` 负责请求体构建、`lib/errors.ts` 负责错误文案 i18n 与取消识别）；语速输入改为保留文本中间态、提交时解析并钳制到 `[0.25, 4]`；TTS/ASR 提交状态与错误独立，切换 Tab 取消在飞请求并释放音频 object URL；侧边栏新增 `audiodebug` 开关与 `/audio-debug` 路由；文档 `docs/audio-debug.md`；i18n 六语言新增 50 键；新增 `relay_mode_test.go`/`distributor_audio_test.go`/`openai/audio_test.go` 与 `payload.test.ts`/`errors.test.ts` 用例。
- **2026-11-24**：模型广场卡片新增「能力条」：展示上下文大小（含 8K→1M 对数刻度分段度量）、多模态输入（图片/视频胶囊）与思考级别（按强度从低到高排序的等级胶囊）。后端 `GET /api/pricing` 的 `model.Pricing` 新增 `context_length` / `max_output_tokens` / `support_image_input` / `support_video_input` / `reasoning_options`（与 `/v1/models` 同源于 models 表元数据，未配置时省略）。前端新增 `features/pricing/components/model-capability-strip.tsx` 与纯函数 `features/pricing/lib/model-capabilities.ts`（`getConfiguredInputModalities` / `getThinkingLevels` / `getContextMeterRatio`），`ModelCard` 在描述下方接入并同步卡片骨架屏；卡片只展示管理员配置的真实能力，未配置项显示「—」（悬停提示复用 `Not Set`），不做模型名推断。同时 `lib/model-metadata.ts` 的上下文/最大输出改为只取后端元数据（移除按模型名与随机种子的兜底，避免详情面板与卡片矛盾），`formatTokenCount` 对 1024 进制数值显示整数（131072 → 128K）；i18n 六语言新增 1 键（`Thinking level`）；新增 `model-capabilities.test.ts`、`model-metadata.test.ts` 与 `model/pricing_capabilities_test.go`。
- **2026-11-25**：跟随模型继承能力信息：定价配置为「跟随」且自身未配置任何能力信息的模型，`GET /api/pricing` 沿用跟随链终点模型的能力信息（与价格解析一致），并返回 `capability_source: "follow"`（`model/pricing.go` 的 `hasModelCapabilities` / `CapabilitySourceFollow`）；自身配置过任一项则以自身为准，目标也未配置则保持省略。前端 `PricingModel` 新增 `capability_source`，新增纯函数 `getInheritedCapabilityTarget` 与组件 `CapabilityFollowNote`：卡片能力条底部增加淡蓝色「能力信息跟随 `<目标模型>`」提示行（放不下时模型名整体换行、不截断），详情面板规格区下方同步提示。仅影响展示用的 `/api/pricing`，`/v1/models` 的 `GetModelCapabilities` 未做继承。i18n 六语言新增 1 键（`Capabilities follow`）；新增 `model-capability-strip.test.tsx` 并扩充 `model-capabilities.test.ts`、`model/pricing_capabilities_test.go`。
- **2026-11-25**：模型元信息（/models/metadata）行操作三点菜单新增「复制新增」：以当前行为源模型打开侧栏，回显源模型的全部元数据配置（描述、图标、标签、供应商、用途、端点、名称规则、能力信息、状态等），但不携带 `id`，保存时走创建接口。模型名称全局唯一，故预填为 `原名_copy`（`MODEL_COPY_NAME_SUFFIX`），并在焦点位于名称输入框时自动全选以便直接改名（只选中、不移动焦点，触屏设备不弹键盘）。`DialogType` 新增 `copy-model`；`ModelMutateDrawer` 新增 `duplicate` 属性；`models-dialogs.tsx` 为复制单独挂载一份侧栏实例——关闭动画期间 `open` 已置空，若与编辑共用实例会闪回编辑态的标题与按钮。新增 `data-table-row-actions.test.tsx` 与 `model-mutate-drawer.submit.test.tsx` 的复制模式用例；i18n 六语言新增 3 键。
- **2026-11-25**：模型用途固定预设从 3 项扩展到 10 项：新增 `asr`、`tts`、`image_generation`、`image_edit`、`video_generation`、`realtime`、`translation`。后端 `constant/model_purpose.go` 的 `ModelPurposeList` 同步扩展（`IsValidModelPurpose` 随之放行新值，存量值不受影响）；前端 `features/models/constants.ts` 的 `MODEL_PURPOSES` 与 `getModelPurposeOptions` 补齐选项，列表用途徽章沿用 `autoColor`（按用途字符串自动着色）且未知历史用途回退原值展示，无需新增映射。`model-mutate-drawer.test.tsx` 锁定完整选项列表；i18n 六语言新增 4 键（`Speech Recognition`、`Image Editing`、`Realtime Call`、`Video Generation`；`Text to Speech`、`Image Generation`、`Translation` 复用已有键）。
- **2026-11-25**：模型广场卡片展示模型用途：`GET /api/pricing` 的 `model.Pricing` 新增 `purposes`（与 `/v1/models` 同源，未配置时省略）；跟随模型自身用途为空时沿用跟随目标的用途并返回 `purpose_source: "follow"`（`PurposeSourceFollow`），与能力信息的继承（`capability_source`）相互独立——能力以自身为准的模型，用途为空仍沿用目标；只配置了用途的模型，能力仍沿用目标。前端卡片能力条在「思考级别」下新增「用途」行（`PurposeChip`，按 `MODEL_PURPOSES` 预设顺序排列并去重；标签复用 `features/models/constants` 的 `getModelPurposeOptions`，未配置显示「—」）；各行独立排布、标签只设最小宽度（`CHIP_LABEL_MIN_WIDTH_CLASS`，取「思考级别」标签宽度 58px，使「用途」的胶囊与之对齐；不共用标签列，否则 `Thinking level` 等长译名会在窄卡片上挤占胶囊空间）。提示组件由 `CapabilityFollowNote` 改名为 `ModelFollowNote`，按实际继承内容显示「能力与用途跟随 / 能力信息跟随 / 模型用途跟随 `<目标模型>`」。新增纯函数 `getInheritedPurposeTarget` / `getOrderedPurposes` / `getPurposeLabels`；i18n 六语言新增 3 键（`Purposes`、`Purposes follow`、`Capabilities and purposes follow`，按键位纯文本插入）；扩充 `model-capability-strip.test.tsx`、`model-capabilities.test.ts` 与 `model/pricing_capabilities_test.go`。
- **2026-12-19**：渠道「详细测试」升级为可勾选子项（流式性能 / 工具调用 / 图片理解 / PDF / 音频 / 视频）：后端 `POST /api/channel/test/:id/detailed` 新增 `tests` 参数（省略时执行默认三项：性能、工具调用、图片；显式空数组按参数错误拒绝），各子项独立执行、客户端取消后不再发起后续上游请求。多模态子项在运行时生成随机素材并校验模型回答：图片为带随机校验码的 PNG、PDF 内嵌同一校验码、音频为带静音间隔的短音（需数出个数）、视频为纯 Go 生成的 H.264/MP4 彩色形状序列（需列出「颜色 + 形状」），素材不落仓库、不依赖二进制文件。各子项新增 `failure_reason`（not_selected / unsupported_endpoint / canceled / upstream_error / answer_mismatch / empty_response / truncated），总体状态改为按通过/失败计数汇总（skipped 不参与，全部跳过时为 skipped）。新增 `controller/channel-test-media.go` 及 `channel-test-detailed-media_test.go`、`channel-test-detailed-integration_test.go`（覆盖 OpenAI / Claude / Gemini 三种上游格式的媒体转换），前端面板新增子项勾选（localStorage 记忆）、多模态结果卡片与按失败原因给出的提示。同一批改动另在渠道测试结果中返回 embedding 向量维度（`dimension`，base64 响应按 float32 换算）并在测试状态列展示。
- **2026-12-27**：渠道「详细测试」新增「对比模型」模式：面板顶部新增「测试模式」切换（单模型 / 对比模型，运行中锁定切换与子项勾选，两种模式共享子项勾选）。对比模式多选渠道模型（复用 `MultiSelect`，提供全选 / 清空，默认选中渠道默认测试模型，至少选择两个），点击「对比 N 个模型」后按渠道配置顺序**依次**对每个模型调用现有 `POST /api/channel/test/:id/detailed`（复用单模型接口，无后端改动；前一个模型结束后才开始下一个），结果逐列填充到对比表格：指标为行、模型为列，首列与表头固定，只为勾选的子项生成行，总体耗时 / TTFT / Prefill / Decode 自动高亮最优值（并列全部高亮，可比较模型不足两个不高亮），每个模型列可「详情」下钻到侧栏查看完整结果卡片。单个模型请求失败只标记该模型并继续其余模型；取消立即中止并跳过剩余模型（未完成的标记为已取消，迟到响应不展示）。实现上把原面板拆为编排层 `channel-detailed-test-panel.tsx`（模式切换 + 共享子项勾选）、`channel-detailed-test-single.tsx`（单模型）、`channel-detailed-test-result.tsx`（结果卡片）、`channel-detailed-test-compare.tsx` 与 `channel-detailed-test-compare-table.tsx`（对比模式）；运行控制（中止 / runId 丢弃过期响应 / 运行状态上报）抽为 `hooks/use-detailed-test-run.ts`，子项常量与格式化抽为 `lib/channel-detailed-test.ts`，顺序执行 / 行定义 / 最优值等纯函数在 `lib/channel-detailed-test-compare.ts`。i18n 六语言新增 15 键，`ITEM_LABELS` 登记到 `static-keys.ts`；新增 `channel-detailed-test-compare.test.ts`（16 用例）、`channel-detailed-test-compare.test.tsx`（8 用例）与面板模式切换用例，原面板测试对 `formatResponseTime` 的 mock 改指向定义处 `lib/channel-utils`。
- **2026-12-27**：渠道测试新增第三个标签「能力探测」：多选渠道模型后**依次**探测模型元数据的「能力」字段与端点，结果以表格展示（行 = 模型；列 = 状态 / 上下文长度 / 最大输出长度 / 图片输入 / 视频输入 / 推理等级 / 端点），数值附来源标签（上游元数据 / 报错信息 / 二分法 / 实际请求），可「详情」下钻到侧栏查看每步请求的轨迹、报错与已有元数据，并可一键「写入元数据」（单个模型或批量；有精确记录的模型只更新探测出的字段，没有精确记录时按与定价一致的优先级找实际生效的非精确规则：规则只覆盖本模型则直接更新该规则，覆盖多个模型则先弹窗让用户选择「更新规则」还是「新建精确记录」，都没有则新建；`metadata` 步骤通过 `model.GetEffectiveModelRule` 返回命中的规则及其覆盖的模型，`apply` 的每个模型支持 `target` = `auto` / `rule` / `exact`）。后端新增 `POST /api/channel/test/:id/capability`（单模型单步：`metadata` 读取上游 `/models` 的能力提示与本地已有元数据、`endpoint` 对全部可探测端点类型各发一次测试请求、`modality` 复用详细测试的图片 / 视频素材、`reasoning` 发基线与 7 个 `reasoning_effort` 等级、`max_output` 服务端完成整段搜索、`context` 只执行一次指定字符长度的请求）与 `POST /api/channel/test/:id/capability/apply`（按模型名精确匹配：已有记录只更新传入字段，端点与已有配置取并集、首次写入时并入渠道原生端点；不存在且允许时新建精确匹配记录；结束后刷新定价缓存）。探测请求放行未配置价格的模型（`channelTestOptions` 新增 `allowUnpriced` / `skipLog` / `quietErrors`，默认值不改变现有行为；未配置价格时不计费、不记消费日志）。上下文上限的「倍增 + 二分」搜索循环由前端驱动（`lib/channel-capability-probe.ts` 的 `searchContextLimit`：16K 起倍增到 1,048,576，单次响应耗时达到 30 秒后不再倍增（下一档可能超过后端 90 秒超时），改为固定步长增长（每步 +32,768 token，触发时已验证值更小则按已验证值走，阶段标签「固定步长 / Fixed step」）→ 被拒报错含上限则直接采用 → 在最后接受值与首个拒绝值之间二分到 1% → 对齐到最近的 1024 / 1000 整数倍 → 对齐值高于已验证值时再发一次确认请求；请求体过大 / 限流 / 网络错误等无法判定的情况立即停止并保留已验证值），表格状态列实时显示阶段与目标（每个请求发出前即上报）。上游元数据已给出的上限直接采用并跳过对应搜索；推理等级仅在「部分等级被拒」或「推理 token 随等级变化」时写入，全部被拒写空数组，全部接受但无证据不写入。运行前弹出确认框列明费用（上下文探测每模型约 25–90 万输入 token；image-generation / tts / web-search / web-fetch 端点按次计费）。`runModelComparison` 改为泛型以复用顺序执行。i18n 六语言新增 89 键（另更新上下文探测的两条费用说明文案），常量类标签登记到 `static-keys.ts`；新增 `channel-capability-probe.test.ts`（45 用例）、`channel-capability-probe-table.test.tsx`（8 用例）、`channel-capability-probe-panel.test.tsx`（20 用例）。
- **2026-12-27**：使用日志新增「上游模型」：适配上游 `X-Served-By` 响应头（请求模型与实际服务模型不一致时返回），后端在 `relay/channel/api_request.go` 的 `doRequest` 中采集并由 `RelayInfo.SetServedByModel` 过滤（与请求模型或模型映射后的上游模型一致时不记录），写入日志 `other.served_by_model`（消费/错误/任务提交/任务退款日志共用，非管理员经 `formatUserLogs` 隐藏），任务日志同步持久化到 `task.Properties.ServedByModel`。前端复用「实际模型」展示方式：`formatModelName` 返回 `servedByModel`，`ModelBadge` 浮层在已有「请求模型」「实际模型」基础上按需展示「上游模型」，`DetailsDialog` 的模型映射区块与 `TaskDetailsDialog` 同步展示；i18n 六语言新增 `Upstream Model`、`Upstream Model:` 两键；新增 `relay/channel/api_request_served_by_test.go`、`model/task_served_by_test.go`、`model-badge.test.tsx`、`task-details-dialog.test.tsx` 及 `format.test.ts`/`details-dialog.test.tsx` 用例，文档见 `docs/x-served-by-model.md`。
- **2026-12-27**：使用日志的 `X-Served-By` 机制新增向客户端返回响应头：当请求模型与实际模型不一致时，网关返回 `X-Served-By: <真实模型>`。开启条件为 API 密钥属于管理员用户且该密钥在密钥设置中开启「返回 X-Served-By 响应头」（`tokens.return_x_served_by`，默认关闭，API 密钥粒度）。响应头仅返回渠道模型映射后的实际模型，上游 `X-Served-By` 仅用于使用日志记录、对客户端不可见；模型一致时不返回；`ShouldCopyUpstreamHeader` 与视频代理跳过上游同名响应头避免绕过开关透传。前端 API 密钥高级设置新增对应开关，i18n 六语言新增 2 键；新增 `service/x_served_by.go`、`middleware/token_x_served_by_test.go`、`service/x_served_by_test.go`、`service/http_headers_test.go`、`relay/helper/model_mapped_served_by_test.go`、`features/keys/lib/api-key-form.test.ts` 及 `controller/token_test.go`、`api_request_served_by_test.go` 用例。
- **2026-12-28**：修复 SSRF 允许端口（`fetch_setting.allowed_ports`）保存后不生效：前端 `parsePorts` 原先把端口解析为 `number[]` 并提交 `[80,443,8080,8443,8000]`，后端 `FetchSetting.AllowedPorts` 为 `[]string`，`updateConfigFromMap` 反序列化失败后静默丢弃（`common.OptionMap` 已写入新值，页面显示保存成功但内存配置仍是默认值），导致视频内容代理仍报 `port 8000 is not allowed`。修复：`parsePorts` 抽至 `request-limits/ssrf-ports.ts` 并改为返回 `string[]`、保留 `8000-9000` 端口范围格式，`types.ts` 中 `allowed_ports` 类型改为 `string[]`；后端 `setting/config/config.go` 为字符串切片增加数字/布尔标量数组的宽松解析，并为所有字段解析失败补 `SysError` 日志；`controller/option.go` 新增 `normalizeOptionValue`，数组/对象值序列化为 JSON 而非 `fmt.Sprintf("%v")`。同类排查结论与细节见 `docs/ssrf-allowed-ports.md`；新增 `ssrf-section.test.ts`、`controller/option_test.go` 与 `config_test.go` 用例。
