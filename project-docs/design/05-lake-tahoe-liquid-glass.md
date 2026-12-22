# 太浩湖主题 · Liquid Glass 效果稿（参考 Apple Tahoe）

日期：2026-12-21｜状态：**已实施（仅 `data-scene='lake'`）**｜设计工作树实测证据：`project-docs/reviews/20261221-lake-skin-review/`（截图 + `playwright-report.json`）｜关联：`04-theme-color-review.md`（已实现的平面方案）、`01-token-contract.md`（令牌契约）、`00-philosophy.md`

## 1. 结论与范围

- **只对太浩湖（`lake`）场景生效**：mockup 里所有玻璃规则都挂在 `html[data-scene='lake']` 下；应用里同样只写进 `:root[data-scene='lake']` / `:root.dark[data-scene='lake']` 与 `[data-scene='lake']` 选择器。其余四个场景（蓝色光带 / 山湖日落 / 信号花园 / 昼夜流光）保持 04 号文档已实现的平面纸面方案，不受任何影响。
- 太浩湖仍保留「随时间换帧」：`lake0–4.webp` 五帧按 `useScene.ts` 的 `stops` 取帧；时间只换壁纸，不换令牌。
- 底色仍偏白：浅色下壁纸压一层从上到下由浅到深的 `--veil`（0.20 → 0.50 奶白），内容板 0.84 不透明白玻璃 + 背景提亮，内容区保持近白；深色是湖蓝烟玻璃。
- 界面不出现说明性文案；主题页/选择器沿用现有结构（外观分段、时间控件、5 张主题卡 + 5 帧缩略条）。

## 2. 设计概念（Liquid Glass 落到本项目）

| 要素 | 做法 |
|------|------|
| 壁纸 | `.wall` 固定全幅，`object-position: center 62%`，`saturate(1.08)`；深色 `brightness(.84) saturate(1.02)`；`::after` 铺竖向渐变 `--veil`（顶部薄、底部厚，让顶栏背后的壁纸颜色透出来） |
| 悬浮玻璃三件套 | 顶栏胶囊（距边 12px、高 54、圆角 20）、左侧栏（宽 212、圆角 26）、移动端底部坞（圆角 28）。三者 `glass-soft`，浮在壁纸之上，四周露出壁纸 |
| 内容玻璃大板 | `.sheet.glass-strong`（圆角 28，内边距 26/30/30），左边距 236 = 12 + 212 + 12 |
| 玻璃材质（核心） | ① `backdrop-filter: blur(32px) saturate(1.9) brightness(1.04)`（深色 `blur 32 / saturate 1.85 / brightness 0.8`，把白日壁纸压暗再透出来）；② `::before` 斜向镜面描边：左上最亮沿边衰减、右下保留一圈反光（1.25px，`mask-composite: exclude`）；③ `::after` 顶部薄雾高光 + 右下角来自壁纸的漫反射（`--bounce`）；④ 内圈亮线 + 外圈发丝线 + 三层环境影 |
| 连续曲率圆角 | 玻璃层、内容板、统计卡、面板、主题卡、封面、弹层、移动端坞都加 `corner-shape: squircle`（Chromium 139+ 生效，其余浏览器平滑退化为普通圆角） |
| 嵌套层 | 卡片/输入/按钮/表头/分段轨道/状态胶囊用 `glass-inset`（无 blur，只叠 6–46% 薄膜 + 顶部高光 + 发丝线） |
| 强调色玻璃 | 选中导航、主按钮、分段选中项、当前页码、主题卡对勾、坞选中项共用一套填充：`linear-gradient(180deg, 白 0.12 → 透明 38%) + rgb(var(--signal)/0.94)`，顶部 1px 亮线，外圈投影带 signal 色 |
| 字体 | 太浩湖场景标题用系统 UI 字体栈（Archivo → PingFang SC / Helvetica Neue）加粗：页标题 30px/700/-0.02em，弹层标题 17px/700；数值统一 `tnum` |
| 控件 | 输入框、按钮、主按钮、分段控件、时间胶囊一律 999px 胶囊；分段控件轨道为凹陷墨色（浅 5.5%、深 26% 黑）；滑块为白色圆形拇指 + 细阴影；复选框 16px 圆角 5px 带白色薄膜 |
| 主题卡 | 16:10 封面（圆角 12）+ 5 帧缩略条（高 22、圆角 6）+ 选中态：1.5px signal 内描边 + 4px 柔光环 + signal 色投影 + 圆形对勾徽标 |
| 弹层 | 32px 圆角玻璃，`::backdrop` 遮罩 + `blur(14px) saturate(1.3)`；内部分组块 20px |

## 3. 令牌（全部只在 `data-scene='lake'` 下）

### 3.1 玻璃令牌

| 令牌 | 浅色 | 深色 | 说明 |
|------|------|------|------|
| `--glass-blur` / `--glass-sat` / `--glass-bright` | 32px / 1.9 / 1.04 | 32px / 1.85 / 0.8 | 背景模糊、饱和、亮度偏移 |
| `--veil` / `--veil-a` / `--veil-b` | 250 253 255 / 0.20 / 0.50 | 4 10 18 / 0.26 / 0.52 | 壁纸上/下的压底色 |
| `--glass-soft` / `-a` | 250 252 255 / 0.76 | 16 30 42 / 0.62 | 顶栏、侧栏、底坞 |
| `--glass-strong` / `-a` | 250 253 255 / 0.84 | 10 20 30 / 0.64 | 内容大板、选择器弹层 |
| `--glass-inset` / `-a` | 255 255 255 / 0.46 | 255 255 255 / 0.06 | 嵌套层薄膜 |
| `--glass-head` / `-a` | 255 255 255 / 0.42 | 255 255 255 / 0.045 | 表头、行悬停 |
| `--rim-hi` / `--rim-hi-a` / `--rim-mid-a` / `--rim-low-a` | 255 255 255 / 0.95 / 0.05 / 0.5 | 255 255 255 / 0.4 / 0.035 / 0.2 | 镜面描边的亮/暗/回光段 |
| `--sheen-a` / `--bounce` / `--bounce-a` | 0.42 / 176 226 255 / 0.26 | 0.08 / 110 196 238 / 0.14 | 顶部薄雾高光、底角漫反射 |
| `--glass-hairline` / `-a` | 12 38 54 / 0.08 | 0 0 0 / 0.38 | 外发丝线、分隔线 |
| `--inset-hair-a` | 0.07 | 0.3 | 嵌套层外圈线 |
| `--glass-elev` | `0 30px 70px -34px rgb(8 54 92/.4), 0 10px 24px -14px rgb(8 54 92/.2), 0 2px 6px -2px rgb(8 54 92/.1)` | `0 32px 80px -30px rgb(0 0 0/.78), 0 10px 22px -12px rgb(0 0 0/.5)` | 三层环境影 |
| `--chip-a` / `--scrim` / `--scrim-a` | 0.12 / 6 28 48 / 0.24 | 0.16 / 0 0 0 / 0.5 | 状态胶囊、弹层遮罩 |

### 3.2 文字令牌

浅色沿用已实现的 `lake` 场景值；深色在已实现值上**提亮一档**（玻璃叠在白天壁纸上，背景亮度高于平面底）：

| 令牌 | 浅色（同现网） | 深色（现网 → 效果稿） |
|------|----------------|------------------------|
| `--ink` | 12 38 54 | 228 240 247（不变） |
| `--ink-soft` | 44 80 100 | 170 190 204 → **184 202 214** |
| `--ink-faint` | 72 106 124 | 130 154 170 → **154 177 193** |
| `--signal` / `--signal-ink` | 4 104 150 / 255 255 255 | 104 204 242 / 10 19 27（不变） |
| `--moss` / `--ochre` / `--oxide` | 34 100 66 / 140 88 8 / 172 40 28 | 158 195 151 / 226 186 120 / 234 155 138（不变） |

## 4. 与 `01-token-contract.md` 的冲突（需明确豁免，仅限太浩湖场景）

| 契约条款 | 现契约 | 太浩湖玻璃稿 | 范围 |
|----------|--------|----------------|------|
| 圆角 2–6px（另有 `rounded-full`） | 卡片/面板 ≤ 6px 或全圆 | 顶栏 20、侧栏 26、大板 28、统计卡 18、面板 20、分组块 18、主题卡 18、封面 12、弹层 32、导航项 12、页码 9、图标按钮全圆；并加 `corner-shape: squircle` | 仅 `[data-scene='lake']` |
| 禁止装饰性 blur，backdrop-blur 只用于浮层 | 卡片不能用 blur | 顶栏、侧栏、底坞、内容大板、选择器用 `backdrop-filter`（含 saturate/brightness）；弹层 `::backdrop` 也带 blur；嵌套层不 blur | 仅 `[data-scene='lake']`，4 个固定层 + 1 个弹层 |
| 阴影只用 `shadow-float` | 单一环境影 | 玻璃用 `--glass-elev`（三层大扩散环境影，无描边式重影）；强调色玻璃加 signal 色投影 | 仅 `[data-scene='lake']` |
| 禁止渐变 | 只允许同色阶两段 | 镜面描边、顶部高光、底角漫反射、强调色玻璃的高光层、壁纸压底均为渐变 | 仅 `[data-scene='lake']` |
| 标题用 Newsreader 衬线 | 衬线标题 | 太浩湖场景标题改为系统无衬线（PingFang / Archivo 加粗，30px/700） | 仅 `[data-scene='lake']` |
| 说明性文案不展示 | — | 遵守 | — |

## 5. 对比度实测

方法：Playwright（Chromium 158）以 1440×900 打开 `09-lake-tahoe.html`，浅/深 × 5 个时段（02:00 / 06:00 / 13:00 / 17:00 / 21:00，覆盖 5 帧），记录每个文字元素的 `color / font-size / font-weight` 与包围盒；再把文字与图标设为透明后截图，用 PIL 在包围盒中央带（宽 60% × 高 50%，避开圆角、1px 高光边与装饰点）逐像素计算与文字色的 WCAG 2.1 对比度，取最小值。

- 第一轮（平面玻璃）发现深色白天帧 `--ink-faint` 4.12–4.49、顶栏搜索占位 3.35–3.94，调整深色 veil / glass-soft / glass-strong 与深色 ink-soft、ink-faint 后通过。
- 第二轮（更透亮的 Tahoe 材质）复测发现：浅色强调色玻璃顶部高光过强把白字压到 4.26–4.74；浅色顶栏透出夜景帧后占位文字 4.21；深色顶栏占位 4.19；状态胶囊因装饰圆点光晕读数 3.42–3.66。处理：强调色玻璃高光 0.24 → 0.12 并收窄到顶部 38%；浅色 glass-soft 0.64 → 0.76、glass-strong 0.80 → 0.84；深色 glass-soft 0.52 → 62%；去掉状态圆点光晕。
- **最终全量 10 组 × 32 个取样点（普通文字阈值 4.5）无失败**；最低值：

| 元素 | 最低对比度 | 出现组合 |
|------|-----------|----------|
| 顶栏搜索占位（深色） | 4.63 | 深色 13:00 |
| 状态胶囊 `ochre`（待验证，浅色） | 4.64 | 浅色 02:00 |
| 状态胶囊 `oxide`（已禁用，深色） | 4.90 | 深色 13:00 |
| 输入框占位 / `stat-note` / `muted` / 邮箱 | 4.91–5.05 | 深色 13:00 |
| 状态胶囊 `moss`（正常，深色） | 4.93 | 深色 13:00 |
| 当前页码 / 选中导航（白字 on signal 玻璃） | 5.07 / 5.37 | 浅色 21:00 / 13:00 |
| 顶栏头像（深色） | 5.39 | 深色 13:00 |
| 主标题（30px，阈值 3） | 13.16 | 深色 13:00 |

## 6. 降级、移动端与实现注意

- `@media (prefers-reduced-transparency: reduce)`：所有玻璃去掉 `backdrop-filter` 与 `::after` 高光，改为实色 `rgb(var(--paper))`，壁纸压底变实色，弹层遮罩不再模糊——玻璃退化为平面纸面。
- 不支持 `corner-shape` 的浏览器自动用普通圆角；`mask-composite` 不支持的浏览器描边层表现为一圈浅色（无 mask 时需在实现时加 `@supports (mask-composite: exclude)` 包裹 `::before`，避免整块被填充）。
- 移动端（≤760px）：侧栏隐藏，顶栏收成 50px 胶囊（品牌标 + 搜索图标 + 头像），内容板圆角 24、左右 8px，底部悬浮玻璃坞（4 个入口，46px 触控高度），内容板底部留 88px。
- 性能：`backdrop-filter` 只出现在 4 个固定层（顶栏、侧栏、内容大板、底坞）与选择器弹层；嵌套元素一律不带 blur。滚动发生在大板内部，固定层不随内容重绘。
- 时间帧切换沿用 `HomeScene`/`useScene` 的 `a/b/mix` 交叉淡入，壁纸层为单张 `<img>`。

## 7. 应用代码落地清单（已实施）

1. `frontend/src/styles/design-system.css`：在 `:root[data-scene='lake']` / `:root.dark[data-scene='lake']` 追加 §3 令牌；新增 `.glass-soft / .glass-strong / .glass-inset`（含 `::before` 描边 `@supports` 包裹、`::after` 高光）与 reduced-transparency 媒体查询；文件末尾的皮肤段每条顶层规则都带 `data-scene='lake'`。**所有选择器都以 `[data-scene='lake']` 限定。**
2. `AppLayout.vue`：lake 时挂载全幅 `.lake-wall`（`lake{frame}.webp` 交叉淡入 + `::after` `--veil` 渐变，`z-index: 3` 保证压底在帧之上）；`AppHeader.vue` 增加 `topbar-search / topbar-balance / topbar-avatar` 钩子类；侧栏与顶栏玻璃定位由 CSS 在 lake 下完成，其他场景完全走现有分支。
3. 页头：`PageSceneBanner.vue` 在 lake 下渲染 `.scene-sheet-head`（无衬线页标题 + 右侧时间胶囊），不再渲染 `.scene-head` 横幅；表格页在 lake 下内嵌于玻璃大板。
4. `ScenePicker.vue`：结构不变，lake 下加玻璃皮肤（32px 圆角、分组块 20px、胶囊分段、自定义滑块轨道）；进度变量 `--fill` 由分钟数计算。
5. 测试：`design-system.tokens.spec.ts` 增加 lake 玻璃令牌、非 lake 场景无令牌、皮肤段全部带 `data-scene='lake'` 断言；`designSystem.structure.spec.ts` 增加 lake 皮肤结构断言。
6. 原设计工作树的页面采样（`/admin/users`，1440×900，浅/深 × 02/06/13/17/21 五个时段，22 个选择器共采集 750 个框，原脚本跳过 20 个窄表头，实际测量 730 个，最低 4.63，0 失败）。实测中修正：`--fill` 滑块、深色 `dark:text-dark-*` 文本类统一回 lake 冷调、`badge-purple` 深色改用 `--c-lilac-200`、顶栏余额标签用 `--ink-soft`、吸顶表头/吸顶列改用与内容板一致的玻璃（`glass-strong` + `blur(24px) saturate(1.6)`）以免不透明色块接缝、固定列分隔线改 `glass-hairline / 0.14`。

7. 集成验证：经典模式即使保留了上次的 lake 选择也不会挂载壁纸；壁纸和横幅复用相同的时间帧。输入框保留图标、单位和按钮所需的内边距。浅色顶栏通知和语言图标使用湖色墨阶。用集成构建的用户管理页和模拟数据重测，按可见文字定位表头（含 ID 和固定操作列），不将无文字的全选框当作文字，另测顶栏图标；同样 10 组共 780 个实测位置，最低 4.63，0 失败。

## 8. 原设计工作树中的效果稿与重新渲染（不随应用发布）

- `project-docs/design/mockups/lake-tahoe.css`（lake 专用样式）
- `project-docs/design/mockups/lake-tahoe.js`（共用外壳：图标、顶栏/侧栏/底坞、时间帧、`?theme=dark&time=HH:MM&dialog=1` 参数）
- `project-docs/design/mockups/09-lake-tahoe.html`（内容页：用户管理）
- `project-docs/design/mockups/10-lake-tahoe-theme.html`（主题页 + 选择器弹层）
- 效果图（`project-docs/design/mockups/`）：`09-lake-tahoe.png`（浅 13:00）、`09-lake-tahoe-dark.png`（深 13:00）、`09-lake-tahoe-night.png`（浅 02:00）、`09-lake-tahoe-dusk-dark.png`（深 19:00）、`09-lake-tahoe-mobile.png`（390×844）、`10-lake-tahoe-theme.png`、`10-lake-tahoe-theme-dark.png`、`10-lake-tahoe-picker.png`、`10-lake-tahoe-picker-dark.png`
- 重新渲染：`node project-docs/design/mockups/render.mjs 09-lake 10-lake`（不带参数渲染全部稿子）

## 9. 已确认事项

1. 按本稿把 Liquid Glass 皮肤**只落到太浩湖场景**（其余四场景不动）——已实施并验证。
2. 接受 §4 对 `01-token-contract.md` 的豁免（圆角放大 + squircle、玻璃 `backdrop-filter` 用于顶栏/侧栏/大板、玻璃环境影、镜面渐变描边、太浩湖标题改无衬线）——仅限 `[data-scene='lake']`。
3. 深色文字的提亮（`--ink-soft` 184 202 214、`--ink-faint` 154 177 193）仅作用于太浩湖玻璃场景——已实施。
4. 实施时新增的 lake 专属修正（真实页面实测得出）：深色下 `dark:text-dark-200/300 → --ink-soft`、`dark:text-dark-400/500 → --ink-faint`；`badge-purple` 深色用 `--c-lilac-200`；顶栏余额标签用 `--ink-soft`；吸顶表头与吸顶列使用 `glass-strong` + `blur(24px) saturate(1.6)`；固定列分隔线用 `glass-hairline / 0.14`。
