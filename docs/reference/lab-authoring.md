# Lab 编写与 Evaluator 协议说明

这份文档说明当前仓库里一个 lab 要怎么接进 LabKit，包括：

- manifest 要写什么
- evaluator 镜像怎么配置
- worker 运行 evaluator 时的约定是什么
- stdout 最后一行 JSON 应该长什么样

## 1. 最小可运行示例

仓库里提供了一套最小示例：

- manifest: [local-smoke.lab.toml](../../examples/labs/local-smoke.lab.toml)
- evaluator Dockerfile: [Dockerfile](../../examples/evaluator/local-smoke/Dockerfile)
- evaluator 脚本: [evaluator.py](../../examples/evaluator/local-smoke/evaluator.py)

这套示例约定学生提交一个 `submission.json`，内容里带一个 `score` 数字。evaluator 读取它，然后输出一条合法的 `scored` JSON 结果。

## 2. Manifest：一个文件描述一个实验

一个实验（Lab）可以包含多道题目（Problem）。一个 TOML 文件描述整个实验：实验本身的信息和默认时间，加上每道题的提交、评测、次数和排行规则。后台导入和编辑都以整个文件为单位。

```toml
[lab]
id = "perflab"
name = "Perf Lab"
description = """
## 实验简介
……（Markdown，显示在实验概览页）
"""

[schedule]                 # 所有题目的默认时间
visible = 2026-12-01T00:00:00+08:00
open    = 2026-12-02T00:00:00+08:00
close   = 2026-12-21T23:59:00+08:00
late_close = 2026-12-28T23:59:00+08:00   # 可选：补交截止

[[problem]]
id = "p1"
name = "Edge Detection"
description = "本题要求……"   # 可选，Markdown，显示在「题目说明」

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

[problem.schedule]         # 可选：本题单独的开放/截止/补交截止时间
open = 2026-12-09T00:00:00+08:00
```

### 2.1 `[lab]` 与 `[schedule]`

- `id`：实验的稳定 ID，URL 安全（字母、数字、`-`、`_`）。
- `name`：展示名称。
- `description`：可选，Markdown（不允许内嵌 HTML）。
- `[schedule]`：`open`、`close` 必填；`visible` 可选，缺省等于 `open`。实验在 `visible` 之前对学生不可见。`late_close` 可选，见 2.8.1。

### 2.2 `[[problem]]`

- `id`：在实验内唯一、URL 安全；不能是 `grade` 或 `board`（网页路径保留字）。
- `name`、`description`：同上。
- 网页上用题目的 `id` 作为短标签（和 URL、CLI 里写的一致），所以 `name` 里不必再带编号。
- 题目在文件里的顺序就是网页上的顺序。
- `description` 里可以用 `::: details 标题` … `:::` 写默认折叠的段落，适合放提示。

### 2.3 `[problem.submit]`

- `files`：学生允许上传的文件名列表。平台严格按它校验，worker 也只把这些文件复制进评测容器。
- `max_size`：单个文件大小上限，缺省 `1MB`。

### 2.4 `[problem.eval]`

- `image`：evaluator 镜像名，必须是 worker 所在宿主机 Docker 能直接找到的镜像。
- `timeout`：评测超时秒数，缺省 300。

### 2.5 `[problem.quota]`

- `daily`：每人每天在这道题上的提交次数，必须大于 0。次数按题目分别计算。
- `free`：哪些结果不扣次数，可选 `build_failed`、`rejected`。

### 2.6 `[[problem.metric]]`

每个指标都要声明 `id`、`sort`（`asc` 越小越好 / `desc` 越大越好），可选 `name`、`unit`。`id` 必须和 evaluator 输出 JSON 里的 `scores` key 严格一致。

`kind = "pass"` 把指标声明为“是否通过”：evaluator 只能输出 0 或 1，`sort` 可以不写（只能是 `desc`）。网页上显示为“已通过 / 未通过”。用它排名时，只有通过的人有名次，按首次通过的时间先后排列。

```toml
[[problem.metric]]
id = "passed"
name = "通过"
kind = "pass"
```

### 2.7 `[problem.board]`

- `rank_by`：排行榜默认排序指标，缺省为第一个指标。
- `pick`：是否允许学生选赛道（按某个指标参与排名）。
- `rank_all`：开启赛道时，是否给所有人排名次。

排行榜上每人保留**最好**的一次提交：新结果在 `rank_by` 指标上严格更好时才替换，成绩相同时保留先达到的那次，排名时也是先达到的在前。所以试一个更慢的版本不会掉名次；对 `kind = "pass"` 的指标，名次就是首次通过的先后。

### 2.8 `[problem.schedule]`

可选。只能覆盖 `open`、`close`、`late_close`，没写的继承实验的 `[schedule]`；`visible` 只能写在实验上。覆盖后仍要满足 `visible ≤ open ≤ close ≤ late_close`。

#### 2.8.1 补交（`late_close`）

设置了 `late_close` 后，`close` 到 `late_close` 之间仍可提交，记为补交。不写就不接受补交。

- 评测和每日次数与正常提交相同。
- 是否补交在收到提交时确定并写进记录。截止前交、截止后才评完的仍算按时；之后再改时间，已有提交的标记不变。重新评测会保留原来的标记和提交时间。
- 补交不进排行榜。每人每题的按时成绩和补交成绩各留最好的一份，互不覆盖。
- 导出的排名 CSV 有 `late` 和 `submitted_at` 两列。按时成绩在前；补交成绩在后，`rank` 为空。同一个人可能有两行，按学号合并前要先看 `late`。平台不算折扣，需要扣分时在导入总评前自己算。
- 某道题不接受补交时，在它的 `[problem.schedule]` 里把 `late_close` 写成和它的 `close` 相同。

### 2.9 更新已有实验

- 可以新增题目。
- 已有提交的题目不能删除；没有提交的可以删。
- 已有提交的题目结构不能改：`submit.files`、`submit.max_size`、指标的 `id`、`sort` 和 `kind`、`board.rank_by`。还没有提交的题目可以改。名称、说明、镜像、超时、次数、时间、材料任何时候都可以改。
- 写错的键会被直接拒绝（例如把 `visible` 写进 `[problem.schedule]`），不会被悄悄忽略。

### 2.10 `materials`：给学生下载的文件

`[lab]` 和每个 `[[problem]]` 都可以写 `materials`，列出学生能下载的文件（通常是材料包）：

```toml
[lab]
materials = ["perflab.zip"]      # 实验概览页提供下载

[[problem]]
id = "w1"
materials = ["perflab-w1.zip"]   # 题目页提供下载，排在实验的文件前面
```

- 文件名只能是普通文件名：字母、数字开头，只含字母、数字、`.`、`_`、`-`。
- 文件要先上传，再注册或更新 manifest。manifest 里列出的文件没有上传时，注册会直接失败并列出缺少的文件，网页上不会出现点了报 404 的下载链接。
- 上传（同名文件会被整体替换，替换是原子的）：

  ```bash
  curl -fsS -X PUT -H "Authorization: Bearer $LABKIT_ADMIN_TOKEN" \
    --upload-file perflab-w1.zip \
    https://lab.example/api/admin/labs/perflab/materials/perflab-w1.zip
  ```

  单个文件不超过 64 MiB。实验还没注册时也可以上传。
- 学生通过 `GET /api/labs/{lab}/materials/{file}` 下载：实验可见之后才能下载，且只能下载 manifest 里列出的文件。
- 服务器需要设置 `LABKIT_MATERIALS_ROOT`（`deploy/docker-compose.yml` 已配置为一个持久卷）；没有配置时，声明了 `materials` 的 manifest 会被拒绝。

## 3. Evaluator 镜像应该怎么写

当前 worker 会直接调用宿主机 Docker Engine 运行 evaluator。最小镜像只需要做到一件事：

- 容器启动后自己完成评测，并把最终 JSON 打到 stdout 最后一行

示例镜像：

```dockerfile
FROM python:3.12-alpine
WORKDIR /evaluator
COPY evaluator.py /evaluator/evaluator.py
CMD ["python3", "/evaluator/evaluator.py"]
```

本地构建示例镜像：

```bash
docker build -t labkit-local-smoke:latest examples/evaluator/local-smoke
```

只要 manifest 的 `[eval].image` 和这里构建出来的 tag 一致，worker 就能拿它来跑。

## 4. Worker 实际怎样运行 evaluator

当前 worker 的真实行为是：

1. `docker create`
2. 带上资源限制：
   - `--network=none`
   - `--memory <limit>`
   - `--cpus <limit>`
3. 打开 stdin，并设置环境变量 `LABKIT_CONTROL`（见第 6.1 节）
4. 把 staging 后的提交目录 `docker cp` 到容器根目录
5. `docker start -a -i`
6. 一边运行一边按行读取 stderr 中的控制消息；读取 stdout
7. 只解析 stdout 的最后一行 JSON
8. 删除容器

这里有两个重要约定：

- evaluator 容器默认没有网络
- 提交文件会被复制成容器内的 `/submission/...`

所以 evaluator 应该从 `/submission/` 读取学生提交，而不是依赖别的路径。

## 5. `/submission` 目录约定

如果 manifest 写的是：

```toml
[problem.submit]
files = ["submission.json"]
```

那么 evaluator 在容器里应该读取：

```text
/submission/submission.json
```

文件名必须和 manifest 完全一致。

## 6. stdout 最后一行 JSON 协议

当前 worker 只看 stdout 最后一行非空内容，并把它当 JSON 解析。

这意味着：

- 你前面可以打印编译日志、调试日志
- 但最后一行必须是合法 JSON
- 如果最后一行不是合法 JSON，worker 会把这次评测视为 `error`

最小 `scored` 结果示例：

```json
{"verdict":"scored","scores":{"score":95.0},"detail":{"format":"markdown","content":"# OK\n\nSmoke evaluator passed."}}
```

### 6.1 控制通道：进度和独占区

evaluator 可以在运行过程中向平台报告进度，并在需要安静环境的阶段（例如计时）申请独占区。这是可选的：不使用控制通道的 evaluator 照常工作，学生只看到"评测中"和已用时间。

**启用条件。** 平台运行 evaluator 时会把环境变量 `LABKIT_CONTROL` 设为一个随机令牌。没有这个变量时（手动运行、本地脚本），evaluator 不得发送控制消息，也不得等待独占区的批准，直接继续即可。

**消息格式。** 每条消息占 stderr 的一行，格式为 `@labkit <令牌> <JSON>`。其余 stderr 行照常视为日志。令牌保证 evaluator 转发到 stderr 的学生输出不会被当成控制消息；令牌只能留在 evaluator 进程里，不要传给运行学生代码的子进程。

| 消息 | 含义 |
|---|---|
| `{"type":"plan","steps":[{"id":"build","title":"编译"},{"id":"check","title":"正确性检查","total":12}]}` | 声明评测分哪几步。最多发一次，必须在任何 `step` 之前。`id` 为 1–32 个 `[a-z0-9_-]` 字符；`title` 为 1–32 个字符，直接显示给学生；`total` 可省略，表示这一步不计数 |
| `{"type":"step","id":"check","done":3,"note":"倾斜"}` | 进入某一步或更新它的进度。前面未完成的步骤自动视为完成；不能回到更早的步骤。`done` 只能增加，不超过 `total`；`note` 至多 48 个字符，显示在步骤名后面 |
| `{"type":"acquire"}` | 申请独占区，然后从 stdin 读一行，等待平台写入 `{"type":"granted"}`。stdin 读到结尾说明平台已经不在，必须按错误处理，不能当作批准 |
| `{"type":"release"}` | 归还独占区。进程退出时平台也会自动收回 |

**独占区。** worker 可以同时运行多个评测（`LABKIT_WORKER_SLOTS`），它们都在共享的核上运行。部署可以另外配置一组独占的核（`LABKIT_WORKER_EXCLUSIVE_CPUSET`、`LABKIT_WORKER_EXCLUSIVE_MEMS`）：evaluator 申请后，平台把它的容器整体迁到这些核上，归还后再迁回共享核。独占区同一时刻只有一个评测持有，按提交顺序批准，后提交的评测不会插队；等待批准的时间不计入 `[problem.eval].timeout`。没有配置独占核时，申请立即批准。

需要准确计时的 evaluator 应只在独占区内计时，其余工作（编译、正确性检查）放在独占区外，这样能和其他评测并行。迁移后已分配的内存不会搬到新的内存节点，所以计时用的进程应在拿到独占区之后再启动。

**违反协议。** 消息不是合法 JSON、含有未知字段、顺序或数值不符合上表时，平台立即终止这次评测，记为 `error`，并且不重评：报错的进度说明 evaluator 本身有问题，它的结果也不可信。

**显示给学生的文字。** 步骤名和 `note` 会原样显示。请使用简明、正式的说法，例如"编译""正确性检查""性能测试"，不要在其中透露隐藏的测试数据。

## 7. `verdict` / `scores` / `detail` 约定

### 7.1 verdict 词表

当前只接受这四个值：

- `build_failed`
- `rejected`
- `scored`
- `error`

### 7.2 scores 规则

只有 `verdict = "scored"` 时才允许出现 `scores`。

而且 `scores` 必须：

- 不为空
- key 和本题 `[[problem.metric]].id` 完全一致
- 不能缺 key
- 不能多 key

例如 manifest 只有一个 metric：

```toml
[[problem.metric]]
id = "score"
name = "Score"
sort = "desc"
```

那么 evaluator 只能输出：

```json
{"verdict":"scored","scores":{"score":95.0}}
```

### 7.3 detail 规则

`detail` 是可选字段，当前支持两种 `format`：

- `text`
- `markdown`

例如：

```json
{
  "verdict": "scored",
  "scores": { "score": 95.0 },
  "detail": {
    "format": "markdown",
    "content": "## Breakdown\n\n- parser: ok\n- runtime: ok"
  }
}
```

### 7.4 message 的作用

`message` 是可选字段，通常用于非 `scored` 结果的简短诊断：

```json
{"verdict":"build_failed","message":"gcc failed"}
```

## 8. 一个最小 evaluator 脚本长什么样

示例脚本见 [evaluator.py](../../examples/evaluator/local-smoke/evaluator.py)。

它做的事情很简单：

1. 读取 `/submission/submission.json`
2. 从里面拿 `score`
3. 打一行普通日志
4. 最后一行打印合法 JSON

这正好符合当前 worker 的协议。

## 9. 本地 smoke lab 怎么用

### 9.1 构建 evaluator 镜像

```bash
docker build -t labkit-local-smoke:latest examples/evaluator/local-smoke
```

### 9.2 启动本地栈

```bash
bash scripts/dev-up.sh
```

### 9.3 在 admin 里注册 manifest

打开：

```text
http://localhost:8083/admin?token=dev-admin-token
```

然后把 [local-smoke.lab.toml](../../examples/labs/local-smoke.lab.toml) 的内容贴进去注册。

### 9.4 准备一个本地提交文件

例如：

```json
{
  "score": 95,
  "note": "local smoke test"
}
```

保存为 `submission.json`。

### 9.5 完成一次本地 auth

按 [local-auth.md](local-auth.md) 里的 dev bind 步骤先把 CLI 绑定好。

### 9.6 提交

```bash
go run ./apps/cli/cmd/labkit --server-url http://localhost:8083 --lab local-smoke/smoke submit submission.json
```

然后你可以：

- 用 `history` 看提交记录
- 回 admin queue 看 job
- 回 leaderboard 页面看分数

## 10. 这个示例刻意没有覆盖的东西

这套示例是最小 smoke path，不覆盖这些复杂问题：

- 多指标排序
- 编译步骤
- 复杂 benchmark
- 大型依赖环境
- 评测缓存
- 外部数据集

它的目的只是让你把“manifest -> register -> submit -> worker -> leaderboard”这条链路本地跑通。多题目的写法见第 2 节。
