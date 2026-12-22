# Sub2API 二开项目 — 总览

> 状态：2026-12-21（上海时间）核对，#35、#36、#37 已合入 develop，#38 待审。下文 2026-12-09 的部署记录仅为当日快照。
> 最后更新：2026-12-21（刷新请求状态，历史部署记录未改写）

## 1. 项目定位

在开源项目 [Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api) 的基础上做二次开发（魔改），最终用 Docker 部署到一台真实服务器上对外提供服务。

- **上游**：`https://github.com/Wei-Shaw/sub2api`（LGPL-3.0）
- **本仓库**：`F:\sub2`，本地 git 仓库，`origin` 为私有远端（待建），`upstream` 指向上游
- **基线**：`v0.2.15`，commit `3a6fd1c9db07203ca308aaba69e502bc1f35b307`
- **技术栈**：Go 1.27.2 + Gin + Ent + PostgreSQL 18 + Redis 8；前端 Vue 3.5 + Vite 5 + TailwindCSS + pnpm

## 2. 目标（分阶段）

| 阶段 | 目标 | 状态 |
|---|---|---|
| P0 | 本地可编译、可测试、可运行的基线工程 | 进行中 |
| P1 | 补齐国模（国内大模型厂商）分类与绑定校验 | 待评审 |
| P2 | 按 PRD 实现功能 | 见 `project-docs/prd/` |
| P3 | 本地 Docker 全栈跑通 + 端到端验收 | 未开始 |
| P4 | 部署到生产服务器 | 已上线（2026-12-09 实测：线上后端 `0.2.17-fork.5cf123a93` = #23 的合并提交，`/health` 200；服务端配置项未核对，见 §7 末尾） |

## 3. 明确边界

**做**：
- 在上游代码上增量开发，保持与上游可合并
- 国模（国内大模型厂商）分组、账号、定价能力
- Docker 化部署与运维脚本

**不做**（除非需求明确要求）：
- 不整体覆盖上游共享文件
- 不把参考材料里无关功能（支付、画布、渠道监控）带进来
- 不提交任何真实凭据、生产数据、SSH 信息
- 不改动上游 `main` 分支

## 4. 许可证与合规

上游为 **LGPL-3.0**。二次开发与分发需遵守该许可证：
- 保留 `LICENSE` 与版权声明
- 若通过网络提供服务，LGPL 的源码提供义务需评估
- 参考材料若含第三方资源，需保留其许可证与来源声明

## 5. 目录说明

| 路径 | 说明 |
|---|---|
| `backend/` | Go 后端（Ent + Gin），本次二开主体 |
| `frontend/` | Vue 3 前端 |
| `deploy/` | Docker Compose、部署脚本、`.env.example` |
| `docs/` | **上游文档**（`.gitignore` 只放行白名单，勿在此放我们的文档） |
| `project-docs/` | **本项目文档**（本目录） |
| `skills/sub2api-admin/` | 上游自带的管理 API CLI 技能 |

## 6. 相关文档

| 文档 | 内容 |
|---|---|
| [01-baseline.md](01-baseline.md) | 基线取证：版本、依赖、构建要求 |
| [03-dev-environment.md](03-dev-environment.md) | 开发环境与常用命令 |
| [04-git-workflow.md](04-git-workflow.md) | Git 分支模型、提交/PR/合并、撤销恢复、行尾属性、本地门禁（配套 `tools/pre-push-check.ps1` 与 `.github/PULL_REQUEST_TEMPLATE.md`） |
| [05-deploy-docker.md](05-deploy-docker.md) | Docker 部署手册 |
| [08-runbook.md](08-runbook.md) | 运维手册 |
| [11-collaboration-norms.md](11-collaboration-norms.md) | 协作规范与质量门 |
| [12-worktree-strategy.md](12-worktree-strategy.md) | 并行开发与 worktree 策略 |
| [14-prd-techspec-template.md](14-prd-techspec-template.md) | PRD 与技术规格模板 |
| [用户使用手册.md](用户使用手册.md) | 站点用户手册（计费口径、充值兑换、峰谷、视频任务页） |
| [管理员使用手册.md](管理员使用手册.md) | 管理员手册（价格体系、缺价红线、调度、对账排障） |
| [上游同步说明.md](上游同步说明.md) | 上游 0.2.17（133 提交）同步的审计、验证清单与决策项 D1–D7 |
| [architecture/README.md](architecture/README.md) | 架构侦察索引（含架构图） |
| [22-repository-status-2026-10-19.md](22-repository-status-2026-10-19.md) | 仓库状态与全量审计执行记录（2026-10-19） |
| [23-handoff-security-remediation-2026-10-30.md](23-handoff-security-remediation-2026-10-30.md) | **安全整改交接（单份自包含）**：本轮结论、验收状态、9 项待办与人工事项；接手同事的开工入口 |
| [24-state-verification-2026-11-08.md](24-state-verification-2026-11-08.md) | 对 `22-*` 状态快照的逐条实证核实：6 条断言中 5 条一致、1 条快照过时；每条附命令与原始输出 |
| [reviews/2026-11-01-pr18-review/](reviews/2026-11-01-pr18-review/) | PR #18 复审原始证据、三项修复与变异/集成验收记录 |
| [reviews/2026-11-08-pr19-review/](reviews/2026-11-08-pr19-review/) | PR #19 评审：F-05/F-04 公共契约、I-01b SMTP 拒绝发码的发现与 Lead 汇总裁决 |

> 交接与核实文档按轮次累加：`23-*` 来自安全整改，`24-*` 是状态快照的核实报告；两份使用手册（用户 / 管理员）也在本目录下。

---

## 7. 当前 PR 状态（2026-12-21 用 `gh pr list --repo AnBooting/sub2api --state open` 实测）

> **当前 1 个 OPEN PR**，见 #38。下表按本次核对结果记录。
> 标 **MERGED** 的都已进入 `develop`，但**不等于已上线**——上线状态单看 §7 末尾那条部署结论；
> 标 **CLOSED（未合入）** 的是关掉的历史行，任何文档都不得把它们写成"已上线"。

| PR | 标题 | 状态 | 说明 |
|---|---|---|---|
| #38 | 网关计量、额度消费、协议转换和统计明细回归 | **OPEN** | 目标 `develop`；[审查范围与回归证据](reviews/2026-12-21-repository-review/README.md) |
| #37 | 统一探活拦截 | **MERGED（2026-12-21）** | `b2c146cd6`，New API 非流式及流式、WebSocket 逐轮策略和运维统计。[验证记录](reviews/20261221-pr37-review/README.md) |
| #36 | 用量核对、结算和统计刷新 | **MERGED（2026-12-21）** | `23718d857`，包含可选经典界面，迁移编号 265 |
| #35 | 仪表盘滚动时间窗和缺口累计 | **MERGED（2026-12-21）** | `272243f5d`，同时调整审核队列对请求体的持有 |
| #11 | chore(sync): merge upstream v0.2.17 (133 commits) into develop | **MERGED（2026-10-28）** | 上游 0.2.17 同步 + 本轮修掉的四个缺陷 + 新增能力 + 三轮评审材料与审计台账入库。审计、验证清单与 D1–D7 决策状态见 [上游同步说明.md](上游同步说明.md) §3.8。**2026-10-21 复审第 1 项（P1：改名迁移在旧库上重放导致启动失败）已修**：登记改名迁移 + 旧文件校验和 + 允许的重复错误码，受限容错，迁移文件本身零改动 |
| #12 | audit: 全量审查修复（安全/健壮性/前端 API 类型）与审计文档 | **MERGED（2026-10-29）** | 已包含上游 0.2.17 同步（迁移文件与 #11 逐字一致）。**2026-10-21 复审第 2/3/4 项已修**：observer 自身收尾要交出 pending 重试、closed 标记不再阻断结算、失败审计与最终费用行分开，并补了冻结时长的封顶口径 |
| #13 | feat(product): 补齐 PRD 功能的用户/管理端可见性、单位口径与站内帮助页 | **MERGED（2026-10-29）** | 品牌额度标签、站内帮助页、以及本目录下的**两份手册**都在这个 PR 里；已包含上游 0.2.17 同步。**2026-10-21 复审第 5 项已修**：用户侧视频任务只给稳定错误码 + 可公开文案，内部诊断留在管理端 |
| #14 | build: move the Go toolchain to 1.27.3 | **MERGED（2026-10-21）** | go 指令 + 三个 workflow 的版本断言 + **三个 Dockerfile**（含根 Dockerfile）一起升到 1.27.3，解除 `backend-security` 的标准库公告 GO-2026-6809；新增契约测试把 go.mod 与所有构建入口的版本绑在一起。合并顺序上最先合 |
| #18 | fix(security): 转发头信任反转、限流账号维度与部署可验证性整改 | **MERGED（2026-11-08）** | 合并提交 `4a0064318`，进入 `develop`。含 PR #18 复审的三项修复（Compose 固定网络与网关信任、认证身份严格解析、SMTP GET/PUT 一致），见 [reviews/2026-11-01-pr18-review/](reviews/2026-11-01-pr18-review/)。**代码在 `5cf123a93` 里，线上正运行该提交（2026-12-09 实测）** |
| #19 | fix(security): 收敛用户响应字段并阻止 SMTP 未配置时发码 | **MERGED（2026-11-08）** | 作者 Akanyi，合并提交 `4965ca5e9`。对应交接文档 §3.1（F-05 用户面分组字段收敛、F-04 监控快照 config 白名单）与 I-01 后半（SMTP 未配置时拒绝发码）。评审结论 Approve / 0 Critical / 0 Required，证据见 [reviews/2026-11-08-pr19-review/](reviews/2026-11-08-pr19-review/) |
| #20 | docs(reviews): correct PR status after #18 merge and record PR19 review | **MERGED（2026-11-08）** | 状态文档订正 + PR #19 评审证据入库。做法是**直接快进推入 develop**（`4a0064318..7c2848bed`，项目规则允许直接推集成分支），GitHub 随即自动把 #20 标为 MERGED —— 不是通过 PR 页面合并 |
| #21 | fix(auth): localize SMTP-not-configured message and close PR19 review nits | **MERGED（2026-11-09）** | 评审方（非 #19 作者）收口 #19 的 5 条 Nit：`EMAIL_NOT_CONFIGURED` 的 zh/en 映射与可行动提示、两处过时注释/测试名、`IsConfigured` reason 口径、异步用例空转断言。作者 `yylovehhy`，**由 `Akanyi` 合并**，合并提交 `32ed7e6ee`（`--merge` 保留合并提交，base `develop` @ `29a0f0125`）；共 9 文件 +63/−6，**不含迁移**。合并后分支 `fix/pr19-review-nits-20261108` 已本地与远端双删 |
| #22 | fix: test-station audit — gateway empty-payload guard, setup status truth, redeem Retry-After | **MERGED（2026-11-13）** | 合并提交 `9a0088582`（head `02a474aff`）。空 messages 与无上下文请求在上游前拒绝、`/setup/status` 改用 `setup.NeedsSetup()`、兑换 429 下发 Retry-After；Responses 的 context-only 合法用法保留。证据 `reviews/2026-11-11-test-station-audit/` |
| #24 | fix(ui): 弹窗焦点陷阱 + 浏览器 e2e 组件测试设施 | **MERGED（2026-11-14，当日回退后重新应用）** | 合并提交 `f887dd35b`（head `1f5fca9e3`），当日由 `38ce3715a` 以 `git revert -m 1` 回退（原因：本会话在收到「合并不在本会话」约束前执行了合并），再由 `41a0d7e44`（`Reapply`）重新带回 develop——**现已在 develop，并包含在线上运行的 `5cf123a93` 里**；PR 页面在回退期间仍显示 MERGED（GitHub 不支持 reopen 已合并 PR），所以用 `Reapply` 而不是另开 PR。证据在 `reviews/2026-11-13-pr24-review-fixes/`；分支 `feat/dialog-focus-trap-e2e` 已于 2026-12-09 清理删除（顶端 `1f5fca9e3` 在 `origin/develop` 里） |
| #23 | refactor(frontend): 把整套视觉重构成一个有明确哲学的设计系统（暖纸编辑体） | **MERGED（2026-11-19）** | 由 Akanyi 以合并提交 `5cf123a93` 合入（head `53b1c1e9f`，base `develop` @ `875429f9c`）。F1/F3/F4 已修；2026-11-13 外部 review 的 **F2（深色主按钮 hover/active 3.18 / 2.09:1）已修**，primary 纳入生产矩阵后 32/32。合并 `develop` 时按语义解决 `BaseDialog.vue` / `UserApiKeysModal.vue` 冲突、同步 e2e 的 `Close dialog` 断言，并修掉合并后暴露的 `DateRangePicker.vue` scoped `@apply btn` 编译错误。证据 `reviews/2026-11-13-pr23-review-fixes/`。分支 `dsh-47f1877f-3135` 与其 worktree 已于 2026-12-09 清理删除（顶端 `53b1c1e9f` 在 `origin/develop` 里） |
| #7 | feat(frontend): 暖色电影感设计体系（替换 Fluent 视觉层，保留组件结构与边界加固） | **CLOSED（未合入）** | ⚠️ **#7 本身未合入**；前端视觉重做最终随 #23（暖纸编辑体）进入 develop（2026-11-19 合并，包含在线上运行的 `5cf123a93` 里）。它写在上游 0.2.17 同步之前，而本轮 PR 改动了同样的界面文件。分支 `feat/frontend-fluent-redesign-clean` 已于 2026-11-10 归档为标签 `archive/feat-fluent-redesign`（指向 `d52241fdb`，含 5 个提交）后从远端删除，**提交一个没丢**：`git switch -c feat/frontend-fluent-redesign-clean archive/feat-fluent-redesign` 即可恢复工作分支。重做前置条件写在 PR #7 的评论里。**任何文档都不得把它描述为已上线** |
| #6 | refactor(frontend): 迁移到 Fluent/Azure 设计体系并加固边界场景 | **CLOSED（未合入）** | 已被 PR #7 取代 |
| #1–#4 | 基线、CNY 计费与节假日、视频异步锁价、PRD 交付 | **MERGED** | 已进入 develop |

**合并顺序（截至 2026-12-09 的记录）**：**#14（10-21）→ #11（10-28）→ #12（10-29）→ #13（10-29）→ #18（11-08）→ #19（11-08）→ #21（11-09）→ #22（11-13）→ #24（11-14）→ #23（11-19）**；#20（文档/证据）以直接快进入 develop 的方式完成。当时 `origin/develop` 为 `5cf123a93`（#23 的合并提交），此后只追加文档提交。其中 #24 在 11-14 合并（`f887dd35b`）、同日回退（`38ce3715a`）、同日重新应用（`41a0d7e44`）。#21 是纯代码/文案收口，未新增迁移，迁移文件在 #11/#12/#13 之间仍逐字一致，243–250 未复活；#22、#24 与 #23 同样不含迁移。

**PR 编号沿革（避免后来人疑惑）**：PR 编号由 GitHub 按仓库自增分配，**不可选、不可复用**（关闭未合并的 PR 也永久占号）。因此 #20 是文档/证据 PR（已合入），#21 才是 Nit 收口 PR；两者顺序不代表重要性，只代表创建时间。

**部署状态（2026-12-09 用 `tools/verify-deployed-build.ps1` 实测）**：
线上 `https://sub2.lansn.icu/` 的 `/api/v1/settings/public` 返回值里的 version 是 `0.2.17-fork.5cf123a93`，即 #23 的合并提交；
与本地 `develop`（`5cf123a93`）一致，强判据 `[OK]`、脚本**退出码 0**；首页 HTML 内联的 `__APP_CONFIG__.version` 同为 `0.2.17-fork.5cf123a93`，`/health` 返回 200。也就是说 #18–#24 的代码都已在线上；而 2026-11-10 探测时线上还是 `0.2.17-fork.f9d8bc855`（#18 之前的基线）。
这次探测**没有**核对的：服务端配置（`SERVER_TRUSTED_PROXIES`、`deploy/Caddyfile.edgeone` 里的 EdgeOne 回源网段——仓库里第 74 行仍是占位符 `REPLACE_WITH_EDGEONE_ORIGIN_CIDRS`、`trust_forwarded_ip_for_api_key_acl` 的两步切换）与 [08-runbook.md](08-runbook.md) §8 的 5 条限流绕过自检。「二进制已上线」**不等于** F-01 等修复已在线上生效，要有人在服务器上核对或跑完自检才能下结论。
上线人工事项的清单见 [23-handoff](23-handoff-security-remediation-2026-10-30.md) §4 与 [ACTION-ITEMS.md](reviews/2026-10-30-security-remediation/ACTION-ITEMS.md)。发布人和发布时刻本会话不掌握：仓库里没有部署记录，也没有 04-git-workflow.md §7 建议的 `deploy-<日期>` 标签。**2026-12-09 把这个结论查实了一遍**：`gh release list` 为空、`deployments` API 返回 `[]`、远端标签只有取证锚与归档标签、仓库已禁用 issues、PR #23 的评论止于 2026-11-11（合并前）。所以部署日期**无从查证**，不会凭推断补一个 `deploy-*` 标签；要打标签必须先由发布人给出实际日期。
**发布归属**：服务器 SSH 接入、`docker-compose.local.yml`/`.env` 所在目录、镜像 tag 规则、DB 备份路径都不在本会话手里（2026-11-10 明确，本会话同样没有这些信息），
因此本会话**不做部署**，生产发布由同事执行。代价要写在明面上：每次合并到上线之间，`https://sub2.lansn.icu/` 跑的都是上一次发布的二进制，
**F-01（伪造 `X-Real-IP` 绕过 IP 限流，P0）等缺陷在那段窗口里继续在生产上暴露**——「已合入 develop」不等于「线上已修复」，任何文档都不许把两者混写。

发布依据（下次发布同样适用）：流程/自检/回滚见 [05-deploy-docker.md §4](05-deploy-docker.md#L85)；上线动作必须按 [23-handoff §4](23-handoff-security-remediation-2026-10-30.md#L275) 的
**4.1 填 EdgeOne 回源网段 → 4.2 两步上线**（第 2 步才改 `trust_forwarded_ip_for_api_key_acl` 判定，配错会全站 429）**→ 4.3 发布后两项自检**，不要一次全上。
迁移 `259_live_settlements.sql` / `260_usage_stats_repair.sql` 由启动时的 ent migrator 自动执行，**执行前先 `pg_dump`**；
发布后跑 `tools/verify-deployed-build.ps1`，强判据**退出码 0** 且内联 version 非空才算成功。
**注意**：强判据比的是线上 version 与**本地 HEAD**。develop 在发布后继续前进时，哪怕只有文档提交，脚本也会报 `[DRIFT]` 并退出 1，这不代表线上有问题——2026-12-09 就是这种状态（线上 `5cf123a93`，develop 顶端在其上只有文档提交）。事后复核给脚本加 `-ExpectedCommit <线上提交>`，它就只比这个提交；或者先跑 `git diff --stat <线上提交> HEAD`，只有文档或其他非运行时文件就属正常。

## 8. 工作区与本地门禁（2026-12-09 更新）

| 项 | 现状 |
|---|---|
| 工作区 | `F:\sub2` 在 `develop`，与 `origin/develop` 同步；`git status` 干净（`AGENTS.md` 已在版本库里，不再有未提交的本地改动）；两份本地杂物（见下方「本地杂物」）仍在 `.git/info/exclude` |
| worktree | 无。`dsh-47f1877f-3135` 的 worktree 随 #23 合并于 2026-12-09 清理；Windows 上要先删 `frontend/node_modules`，清理方法与超长路径的坑见 04-git-workflow.md §10 |
| 本地分支 | `develop`、`main`（本地 `main` 2026-12-09 随 `origin/main` 快进到 `5cf123a93`，两者一致）。2026-12-09 删除 4 个已合并分支：`dsh-47f1877f-3135`（#23）、`feat/dialog-focus-trap-e2e`（#24）、`fix/test-station-audit-20261111`（#22）、`docs/sub2api-skill-refresh` |
| 远端分支 | `develop`、`main`。2026-12-09 删除 4 个已合并分支的远端副本：`dsh-47f1877f-3135`（#23）、`feat/dialog-focus-trap-e2e`（#24，重新应用后代码已在 develop）、`fix/test-station-audit-20261111`（#22）、`docs/sub2api-skill-refresh`——删除前逐个确认顶端与本地相同且包含于 `origin/develop`、开放 PR 为 0。更早的 2026-11-10 清理时原有三个「有内容但不在 develop 上」的分支——`feat/frontend-fluent-redesign-clean`（PR #7 关闭未合入，5 个提交）、`chore/go-toolchain-1.27.3`（1 个未合入的 docs 提交）、`backup/develop-merged-20261021`（合并前快照，2 个提交）——**先打注释标签再删**，提交无丢失（见下行「标签」与「恢复已删分支」） |
| 恢复已删分支 | 2026-12-09 删的 4 个分支不需要标签：顶端提交都在 `origin/develop` 里（`docs/sub2api-skill-refresh`→`332155093`、`dsh-47f1877f-3135`→`53b1c1e9f`、`feat/dialog-focus-trap-e2e`→`1f5fca9e3`、`fix/test-station-audit-20261111`→`02a474aff`），`git switch -c <分支名> <提交>` 即可恢复。更早归档的分支需要哪个就从标签拉回来：`git switch -c feat/frontend-fluent-redesign-clean archive/feat-fluent-redesign`（chore/backup 同理换成对应 `archive/*`），再 `git push -u origin <分支名>`。标签是注释标签，`git show <tag>` 能看到当初的归档说明 |
| 标签 | 本地 **72** 个（2026-11-10 清理前 69 + 当时 3 个归档；2026-12-09 复核无变化）、`origin` **7** 个（都经 2026-11-10 显式授权推送，2026-12-09 复核无变化）：3 个取证锚 `baseline-fork-2026-10-09` / `baseline-upstream-v0.2.15` / `baseline-v0.2.15`、`prepush/pr12-pr13-merged`（#12/#13 的 squash 提交在本地**唯一**的引用）、3 个归档 `archive/feat-fluent-redesign` / `archive/chore-go-toolchain-1.27.3` / `archive/backup-develop-merged-20261021`。其余 **65** 个 `v0.x` 刻意不推：那是上游/基线的版本号命名空间，推到 fork 会让人误以为 fork 发布过这些版本 |
| main 同步 | 2026-11-10 把 `origin/main` 从 `ca8c14efc` 快进到 `develop` 顶（当时落后 **287** 个提交，`develop..main` = 0，纯快进、无合并提交）。规矩不变：`main` 永不直接提交，只接收快进，并且**等于线上正在运行的提交**（每次发布后快进一次，默认 `clone` 拿到的就是线上代码）。**2026-12-09 维护者确认后把 `origin/main` 从 `4d59a868b` 快进到 `5cf123a93`（#23 的合并提交，即线上正在运行的提交；共 38 个提交，纯指针移动）；此后 `main` 落后 `develop` 的只有文档与工具提交** |
| 本地杂物 | ① `9F91A156…jpg`（4.1 MB，用户放在仓库根的截图，非交付物）；② `.agents/skills/sub2api-dev-deploy/manifest.json`（技能生成器写的元数据，含 `generatedAt`/`fileCount`，仓库其他技能都没有这种文件）。两者都在 `.git/info/exclude` 里：不进历史，也不污染 `git status`；真要入库用 `git add -f <路径>` |
| 合并门禁 | CI 实测停摆（最近 run 仍是 2026-10-22，2026-12-09 复核）；以 `pwsh -File tools/pre-push-check.ps1 -Mode full` + PR 模板贴出的结果为准。develop 顶端最近一次本机 full 门禁：2026-12-09，HEAD `9b2ae8cf6`（代码同线上 `5cf123a93`）→ 13 PASS / 1 WARN / 0 FAIL、退出码 0；WARN 是 3 条 `TestPgDumper*`（本机无 `sh`，单独重跑确认），见 [reviews/2026-12-09-develop-tip-gate/](reviews/2026-12-09-develop-tip-gate/) |
| 新任务入口 | 先读 [04-git-workflow.md](04-git-workflow.md)；提 PR 用 [`.github/PULL_REQUEST_TEMPLATE.md`](../.github/PULL_REQUEST_TEMPLATE.md)；合并前跑门禁脚本 |

> 复用约定：门禁清单以 `04-git-workflow.md` §9 为单一事实源，`tools/pre-push-check.ps1` 是它的可执行入口；两者修改要同步。
