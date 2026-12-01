---
title: "把 Lab 拆成 Lab（实验）与 Problem（题目）两层"
date: 2026-12-01
status: approved
owner: starrydream + agent
scope:
  - manifest 格式
  - db（新表、迁移）
  - api（路由、服务、签名、JSON 格式）
  - worker
  - cli（题目定位、项目配置）
  - web
  - scripts / docs
non_goals:
  - 实验总榜（只预留，不实现）
  - 兼容旧 API / 旧 CLI（旧版本保留在 tag `legacy/api-v1`）
  - 托管材料包文件（说明里放链接）
---

## 1. 背景

现在一个 lab 就是一道题：提交、评测、指标、排行榜、每日次数、成绩全挂在同一个 `lab_id` 上。
Perf Lab 有多道题，却要一个总成绩，现有模型表达不了：

- 只能把每道题配成一个独立 lab，首页、说明、成绩都被拆散；
- `final_grades` 按 lab 存，几道题就有几份成绩；
- 网页上没有任何地方写题目说明。

## 2. 已确认的决定

| 问题 | 决定 |
|---|---|
| 层级 | 新增真正的 **Lab（实验）**，现在的 lab 降为 **Problem（题目）** |
| 每日次数 | 每道题各算各的 |
| 成绩 | 挂在 Lab 上，一个总成绩 |
| 排行榜 | 每道题一个；实验总榜以后再做，现在只预留 |
| 时间 | Lab 设默认时间；题目可以单独覆盖开放/截止 |
| 兼容 | 不兼容旧 API、旧 CLI、旧签名；旧版本见 tag `legacy/api-v1` |
| API 前缀 | 只保留 `/api`，删掉 `/api/v1`、`/api/v2` |
| 题目写法 | `perflab/p1` |

## 3. Manifest：一个文件描述一个实验

一个 TOML 文件写一个 Lab，里面列出它的所有题目。后台编辑、导入都以整个 Lab 为单位。

```toml
[lab]
id = "perflab"
name = "Perf Lab"
description = """
## 实验简介
……
材料包：[perflab.zip](https://...)
"""

[schedule]                 # 所有题目的默认时间
visible = 2026-12-01T00:00:00+08:00
open    = 2026-12-02T00:00:00+08:00
close   = 2026-12-21T23:59:00+08:00

[[problem]]
id = "p1"
name = "Edge Detection"
description = "本题要求……"        # 可选，Markdown

[problem.submit]
files = ["kernel.c"]
max_size = "256KB"

[problem.eval]
image = "labkit-perf-p1:2026"
timeout = 120

[problem.quota]
daily = 10
free = ["build_failed"]

[[problem.metric]]
id = "speedup"
name = "Speedup"
sort = "desc"
unit = "x"

[problem.board]
rank_by = "speedup"

[[problem]]
id = "p2"
name = "Range Query"
# … 同上 …

[problem.schedule]         # 可选：本题单独的开放/截止
open  = 2026-12-09T00:00:00+08:00
close = 2026-12-28T23:59:00+08:00
```

校验：

- `lab.id`、`problem.id` 必须 URL 安全；`problem.id` 在 Lab 内唯一，且不能是网页保留字 `grade`、`board`（`board` 留给以后的实验总榜）。
- Lab 至少一道题。
- `schedule.visible / open / close` 写在 Lab 上，`open`、`close` 必填。题目的 `[problem.schedule]` 可覆盖 `open` 和/或 `close`，没写的继承 Lab；`visible` 只在 Lab 层。覆盖后仍要满足 `visible ≤ open ≤ close`。
- 每道题内部规则沿用现在的校验（files、image、metric、rank_by、quota.daily > 0 等）。
- 更新时的结构保护（`sameStructure`）按题目逐个检查；可以新增题目；**已有提交的题目不能删除**，后台拒绝并说明原因。

**实验状态**（列表和页头上的「进行中 / 未开始 / 已结束」）：任意一题在开放期内 → 进行中；全部未开放 → 未开始；全部已截止 → 已结束。题目页显示本题自己的状态。

## 4. 数据库

迁移 `0015_lab_problem_split`：

```
labs        新表：id, name, manifest(lab 层), created_at, manifest_updated_at
problems    由旧 labs 改名：
              lab_id → labs.id, id(题目 slug), PK (lab_id, id)
              name, manifest(本题), position(题目在文件里的顺序，即 P1/P2…), created_at, manifest_updated_at
```

业务表统一用复合键 `(lab_id, problem_id)` 指向题目：

| 表 | 改动 |
|---|---|
| `submissions` | 加 `problem_id`；FK `(lab_id, problem_id) → problems`；两个索引加列 |
| `leaderboard` | 加 `problem_id`；PK `(user_id, lab_id, problem_id)` |
| `lab_profiles` | 改名 `problem_profiles`，PK `(user_id, lab_id, problem_id)` |
| `user_lab_bonus_quota` | 改名 `user_problem_bonus_quota`，加 `problem_id` |
| `final_grades` | 不动，`lab_id` 从此指 Lab |

**manifest 存储格式**：`labs.manifest`、`problems.manifest` 存规范化后的 JSON，键全部小写下划线（由显式 `json` tag 产生），不再存 Go 默认的 PascalCase。迁移用 SQL 把旧 PascalCase JSONB 拆成 lab 层和题目层两份，并改写键名。

**旧数据**：每个旧 lab `X` → Lab `X` + 唯一题目 `(X, X)`，业务行 `problem_id = lab_id`。

**down 迁移**：存在多题目的 Lab 时直接报错拒绝（无法无损回退）；全部单题时按上面的映射还原。

**测试**：除空库测试外，加一个测试：先迁移到 0014、写入真实 PascalCase manifest 和提交、成绩数据，再跑 0015，检查拆分结果。`apps/migrate` 里断言 `labs` 表存在的测试同步更新。

## 5. API

只保留 `/api`。返回 JSON 一律走显式 DTO（小写下划线键）。

**公开 / 学生**

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/labs` | 实验列表，含每个实验的题目摘要（id、name、状态、时间） |
| GET | `/api/labs/{lab}` | 实验详情：说明、时间、题目（公开 manifest，不含镜像）。**登录时**额外带 `viewer`：每道题我的名次、上榜人数、我的成绩、今日剩余次数 |
| GET | `/api/labs/{lab}/grade` | 我的成绩 |
| GET | `/api/grades` | 我在所有实验的成绩 |
| GET | `/api/labs/{lab}/problems/{problem}/board` | 排行榜 |
| GET | `/api/labs/{lab}/problems/{problem}/submit/precheck` | 提交前检查 |
| POST | `/api/labs/{lab}/problems/{problem}/submit` | 提交 |
| GET | `/api/labs/{lab}/problems/{problem}/history` | 提交记录 |
| GET | `/api/labs/{lab}/problems/{problem}/submissions/{id}` | 提交详情 |
| PUT | `/api/labs/{lab}/problems/{problem}/track` | 选赛道 |

`viewer` 让实验首页一次请求就能显示每题的我的排名和剩余次数，不用每题单独拉排行榜。

删除：`POST /labs/{id}/submissions`（`/submit` 的重复别名）、`/api/v1/*`、`/api/v2/*`。

**管理（admin token）**

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/labs` | 所有实验，**包括未公开的**（现在后台走公开接口，看不到未公开实验） |
| POST / PUT / GET | `/api/admin/labs[/{lab}]` | 创建 / 更新 / 读取整个 Lab manifest |
| `*` | `/api/admin/labs/{lab}/grades…` | 成绩导入、发布、状态、清空（Lab 层） |
| GET | `/api/admin/labs/{lab}/problems/{problem}/ranking.csv` | 导出该题排名（见 §12） |
| GET / POST | `/api/admin/labs/{lab}/problems/{problem}/queue`、`/reeval` | 评测队列、重评 |
| POST | `/api/admin/labs/{lab}/problems/{problem}/quota/…` | 重置今日次数、发放/清零额外次数 |

**签名**：payload 的 `lab_id` 换成 `lab_id` + `problem_id`。旧 CLI 签名会被拒绝，属预期。

**产物路径**：新提交存为 `<lab>/<problem>/…`。旧产物不搬，`submissions.artifact_key` 存的是完整 key，读取不依赖目录结构。

## 6. Worker

按 `(lab_id, problem_id)` 读本题有效 manifest（已合并 Lab 时间），取镜像、超时、指标；排行榜、额外次数退还同样按题目。逻辑不变，只换键。

## 7. CLI

### 7.1 材料包的实际形态

一个实验的材料包是一个目录，每道题一个子目录，提交文件同名（都叫 `kernel.c`）：

```
perflab/
  .labkit/config.toml
  Makefile  README.md
  levels/L1_locality/kernel.c
  levels/L2_redundancy/kernel.c
  ...
```

所以「题目」不能只靠一份根配置里的单个 `lab =` 表达，也不能要求学生每次写完整路径。

### 7.2 项目配置：实验 + 题目目录映射

材料包根目录放一份，由助教写好：

```toml
server_url = "https://lab.ics.example"
lab = "perflab"

[problems.p1]
dir = "levels/L1_locality"

[problems.p2]
dir = "levels/L2_redundancy"
```

CLI 像现在一样从当前目录向上找最近的 `.labkit/config.toml`。

### 7.3 怎么确定题目

按优先级：

1. 全局参数 `--lab perflab/p1`（完整写法，任何地方都能用）；
2. 命令里给出题目：`labkit submit p1`、`labkit board p1`、`labkit history p1`；
3. 当前目录落在某个 `problems.<id>.dir` 之内 → 就是那道题；
4. 都没有 → 不猜：`board` 显示实验概览（每题我的排名），其它命令报错并列出可选题目。

### 7.4 提交哪些文件

- 没给文件时：按服务器上本题的 `submit.files`，从题目目录（§7.3 第 3 条或映射里的 `dir`）收集。所以在题目目录里或根目录 `labkit submit p1` 都能直接交。
- 给了文件：照用户给的交（文件名按 manifest 重命名的规则不变）。

### 7.5 其它

- 只写 `lab = "perflab"`、没有 `[problems]` 映射也能用：此时必须用 2 或 1 指定题目。
- 版本：破坏性变更，commit 用 `feat(cli)!:`。`.release-please-config.json` 只开了 `bump-patch-for-minor-pre-major`，没开 `bump-minor-pre-major`，所以 **0.1.6 会直接升到 1.0.0**。学生需要 `labkit update`。

## 8. 网页

| 路径 | 页面 |
|---|---|
| `/` | 实验列表（一个实验一张卡片，列出题目和时间） |
| `/labs/perflab` | 实验概览：说明、题目列表（每题：状态、截止、我的排名、今日剩余） |
| `/labs/perflab/grade` | 实验成绩 |
| `/labs/perflab/p1` | 题目：说明（默认） |
| `/labs/perflab/p1/board` | 题目：排行榜 |
| `/labs/perflab/p1/history` | 题目：提交记录 |
| `/labs/perflab/p1/submit` | 题目：提交 |

- 实验页头：面包屑 → 实验名 + 状态 → 时间 → 标签「概览 / 成绩」。
- 题目页头：面包屑 `实验 / Perf Lab / P1` → 题目名 + 本题状态 → 本题时间 → 题目切换（面包屑里的 `P1▾`）+ 标签「题目说明 / 排行榜 / 提交记录」 + 右上「提交新版本」。
- 后台：实验列表走 `/api/admin/labs`；编辑以 Lab 为单位（表单里题目是可折叠分组，TOML 模式编辑整个文件）；队列、次数、排名导出在题目行，成绩在实验行。
- 原型已确认。题目页默认进「题目说明」，它也是第一个标签。

## 9. 脚本与文档

同步修改：`scripts/e2e-happy-path.sh`（含 `testdata/*.lab.toml`）、`scripts/admin-bonus-quota.sh`、`examples/labs/local-smoke.lab.toml`、`docs/reference/{cli,lab-authoring,bonus-quota,local-auth}.md`、`README.md`。
`docs/reference/api-versioning.md` 改写为：只有一个 `/api`，破坏性变更直接改、旧版本看 tag。
`docs/reference/labkit-design*.md` 是历史设计，开头加一句「已被本文档取代」。

## 10. 实施与提交

- 全部在分支 `feat/lab-problem-split` 上做，e2e 跑通前不进 `main`（`main` 上动 `apps/cli/**` 会触发 release-please）。
- 提交划分（每个都能编译、测试通过）：
  1. manifest 包：新结构、解析、校验、有效 manifest（继承时间）——只新增，不影响现有调用方；
  2. **db + sqlc + api + worker 一个提交**：表改名会让 sqlc 生成的类型和参数结构整体变化，api、worker 都依赖它，`workspace_test.go` 又会测所有模块，拆开就编译不过；
  3. CLI；
  4. 网页；
  5. 脚本、示例、文档。
- 合并前：Docker 跑完整流程（导入 Lab → 两道题各提交 → 评测 → 上榜 → 导入并发布成绩 → 学生查看），CLI 用新版本实际跑一遍材料包场景（根目录、题目目录各提交一次）。

## 11. 总榜预留

不实现。分数和名次都按 `(lab_id, problem_id)` 存着，以后在 Lab manifest 加 `[board]`（按名次加权、按分数归一化求和等）即可计算，不动表结构；网页路径 `/labs/{lab}/board` 已预留。

## 12. 附带改动（已确认全部采纳）

以下各项已确认要做：

1. **说明用完整 Markdown 渲染**：引入 `markdown-it`（关闭原始 HTML 防 XSS）。否则只能支持标题、段落、代码块这类简单格式。
2. **`labkit labs` 命令**：列出所有实验和题目，方便学生查 ID。
3. **旧客户端给明确提示**：`/api/v1/*`、`/api/v2/*` 统一返回 410「CLI 版本过旧，请运行 labkit update」，而不是 404。只是一句错误提示，不是兼容层。
4. **删掉没人用的按实验昵称**：删除 `PUT /labs/{id}/nickname` 和 `lab_profiles.nickname` 列（排行榜早就只读全局昵称，`labkit nick` 也走 `/profile`）。
5. **`final_grades.lab_id` 加外键**：防止把成绩导入到不存在的实验。迁移时如果有成绩指向不存在的 lab，会报错并列出这些 ID。
6. **排名导出改名**：管理接口 `/grades`（实为排名导出）改名为 `ranking.csv`，避免和「成绩」混淆。
7. **删除 `scripts/analyze-ranking-inversion.sh`**：针对旧 CoLab 数据的一次性分析脚本，写死了旧表结构。
