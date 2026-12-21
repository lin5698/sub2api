# 入站探活策略验证

基线：AnBooting/sub2api develop 8246947c3。改动限于探活判定、策略、运维统计、管理界面及相关测试。仅推送评审分支；部署和合并是独立操作。

## 复现和验证

- 用生产 Chat handler 接模拟上游与账本，关闭全局、只开分组拦截。New API 标准 hi 的 stream 缺省、false、true + include_usage、max_completion_tokens 四种请求修复前都是 200，各调用、扣款指令和用量各一次；修复后为 403，三项均为零。用 Go overlay 去掉分组优先级，四例再次失败。
- 覆盖 Chat、Messages、Responses、Compact、Gemini、两种 WebSocket 模式的首帧和后续轮次。仅标记走正常计费，跨分组重试仍只有一笔账。翻译、普通短问句、普通算术、多轮、附件、工具、结构化输出不按短词命中。重复 Gemini 图片输出字段的两个回归样本均先失败后通过。
- 本地独立实例通过管理 API 创建测试分组和密钥：12 个首批请求被拦截，包含非流式、流式、别名、图片和向量标记。继续测策略切换、根路由别名、Gemini、未受信请求头与正常对照。数据库共 22 个不同请求编号，20 次拦截、2 次仅标记，用量为 0。此实例无上游账号，对照经过探活检查后报无可用账号；正常计费另由带模拟上游和账本的测试验证。
- 同一密钥切换三种分组策略立即生效。Chrome 刷新后回显仅标记，再恢复强制拦截。运维页面汇总 22/20/2；切换近 7 天的 Gemini 显示 2/2/0，流式与非流式各一条。
- 迁移 266 新增默认 false 的 probe_mark_only，267 新增 ops_probe_events 和索引。保留旧 block_probes 与已有分组，不更新历史用量。为独立 PR #36 预留 265，合并时迁移清单要同时保留三项。

## 评审复核

- #37 的两条评审意见均能复现。全局关闭渠道算术检查、词表改为仅 ready 时，显式拦截分组里的完整算术模板和内置 Responses 测试原先都返回 200，各出现一次上游调用、账本指令和用量写入。修复后两者均为 403，三项均为零。相同配置下，继承组仍允许转发并按探活标记和计费。
- 用真实构造函数验证四种渠道算术模板，以及自定义、空词表下的 OpenAI 和 Claude 账号测试。普通无包装 hi 继续按自定义词表处理。回归入口：TestGroupProbeOverridesDisabledGlobalTemplates、TestGatewayProbeGuardGeneratedChecks、TestUsageProbeTemplates。
- 初版 Linux amd64 离线镜像在隔离的 PostgreSQL 18、Redis 8 上完成 30 个请求复测，事件及账目与本机结果一致。按评审修复后需使用新提交重新构建；不能直接发布旧镜像。

## 检查结果

- Go 1.27.5：`go generate ./ent` 重生成前后无差别；`go test -p 1 -tags=unit -timeout 20m ./...`（64 个包）、`go test -p 1 -tags=integration -timeout 20m ./...`（55 个包）及 `go build -p 1 -tags embed -o bin/server ./cmd/server` 均退出 0。
- PostgreSQL：仓库的 check-stats-postgres.py 验证 14 项顶层回归，无跳过。单独跑了探活趋势、分组读写及鉴权投影、事件写入与时间区间测试。两个空库均核对到 266 和 267，生产迁移程序重复执行通过。
- pnpm 9.15.9：typecheck、Vitest（475 文件、4,115 项）、check:i18n、vue-tsc -b、vite build 均通过。构建脚本嵌套调用全局 pnpm 11 曾失败，改为按原脚本分步调用 Corepack 9。
- 曾因运行中重命名 SQL、磁盘空间不足和在旧编号测试库重跑迁移而失败。固定编号、清理本轮旧编译缓存，按 CI 要求将本机临时数据库设为 reviewfull 后重跑全量通过。未修改已上线的历史迁移，也未放宽测试断言。
- macOS 无 pwsh；直接执行上述命令、gofmt、git diff --check 及敏感文件检查，未执行 Windows 专用脚本。

## 受信渠道

常规 New API 探活按完整模板识别，无需设置请求头。图片、向量以及自定义内容只在专用密钥的数字 ID 属于 gateway.probe_guard.trusted_api_key_ids 且请求恰好带一个 X-Sub2API-Probe: 1 时识别。标记在入口移除；WebSocket 仅作用于第一轮。不要向不受信客户端开放该专用密钥或透传其同名头。

以 QuantumNous/new-api 的 bd900c868 为例，可在受控渠道的参数覆盖中设置：

```json
{"operations":[{"mode":"delete","path":"is_channel_test"},{"mode":"set_header","path":"X-Sub2API-Probe","value":"1","conditions":[{"path":"is_channel_test","mode":"full","value":true}]}]}
```

本机用该版本的参数覆盖和请求头处理代码接 HTTP 收件端，内部测试为真/假、正文伪造真/假四项均符合预期；未启动完整 New API 站点。其单渠道测试管理接口可返回 HTTP 200 但 success=false，批测按实际失败处理。核对自定义的下游封禁、重试与延时规则，不能将本地拒绝视作上游健康成功。

## 上线核对

观察期仅影响继承组的新规则；显式强制、仅标记优先。按运维事件的来源、分组、协议及流式状态核对；被拦截不产生用量，已转发继续扣费。运维关闭或队列过载会影响事件数，不能按看板条数推算账单。发现误拦可按组改为仅标记，或恢复上个兼容镜像。
