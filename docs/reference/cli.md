# LabKit CLI 使用说明

这份文档只描述当前仓库里已经实现的 CLI 行为，不描述未来计划。

LabKit 的命令行工具统一叫 `labkit`。它主要解决两类问题：

- 在本地把当前设备绑定到你的课程账号
- 围绕某个实验（lab）里的某道题目（problem）完成提交、看榜、查历史、切换赛道等日常操作

如果你只是想先跑起来，可以先看下面这段最短流程：

```bash
# 查看所有命令
go run ./apps/cli/cmd/labkit --help

# 首次认证
go run ./apps/cli/cmd/labkit --server-url http://localhost:8083 auth --no-encrypt

# 看实验概览（每道题我的排名、今日剩余次数）
go run ./apps/cli/cmd/labkit --server-url http://localhost:8083 --lab local-smoke board

# 看某道题的排行榜、提交文件
go run ./apps/cli/cmd/labkit --server-url http://localhost:8083 --lab local-smoke/smoke board
go run ./apps/cli/cmd/labkit --server-url http://localhost:8083 --lab local-smoke/smoke submit submission.json
```

如果材料包根目录已经有 `.labkit/config.toml`，就可以省掉 `--server-url` 和 `--lab`；在题目目录里连题号都不用写。

## 0. 安装

学生在自己的电脑上运行一行命令即可（把地址换成你们的 LabKit 服务器）：

```bash
curl -fsSL https://lab.example/api/cli/install.sh | sh      # macOS、Linux、WSL
```

```powershell
irm https://lab.example/api/cli/install.ps1 | iex           # Windows PowerShell
```

安装脚本会：

- 识别系统和处理器架构，从这台服务器下载对应的 `labkit`，按 `checksums.txt` 校验 SHA-256；
- 装到 `~/.labkit/bin`（Windows 为 `%USERPROFILE%\.labkit\bin`）；
- 把这个目录加入 `PATH`：bash 写 `~/.bashrc` 和登录 shell 的启动文件，zsh 写 `${ZDOTDIR:-~}/.zshrc`，fish 写 `conf.d/labkit.fish`，其他 shell 写 `~/.profile`；Windows 写当前用户的 PATH。

安装脚本不改 `labkit` 自己的配置。之后在带 `.labkit/config.toml` 的材料包里运行一次 `labkit auth` 即可，服务器地址取自材料包；在其他目录则写 `labkit --server-url https://lab.example auth`。认证成功后这台服务器会成为默认服务器。

脚本可以重复运行（用来更新），不会重复添加 PATH。`LABKIT_INSTALL_DIR`、`LABKIT_VERSION`、`LABKIT_NO_MODIFY_PATH=1` 可以改变默认行为。网页上的「命令行工具」页（`/cli`）给出了带本站地址的安装命令。

服务器端需要先发布一个版本：在能访问 GitHub 的机器上运行

```bash
LABKIT_SERVER_URL=https://lab.example LABKIT_ADMIN_TOKEN=... scripts/publish-cli.sh v1.0.0
```

它把这个 release 的全部安装包和 `checksums.txt` 上传到服务器（需要 `LABKIT_CLI_ROOT`，`deploy/docker-compose.yml` 已配置），再把 `/api/cli/latest` 指向这个版本。

## 1. CLI 能做什么

当前 `labkit` 提供这些命令：

- `auth`：把当前机器绑定到你的账号
- `keys`：查看当前 server 上已绑定的设备密钥
- `revoke <key-id>`：撤销某个已绑定密钥
- `web [path]`：用 CLI 身份打开网页端会话
- `labs`：列出所有实验和它们的题目（查 ID 用）
- `board [problem]`：查看某道题的排行榜；没确定题目时显示实验概览
- `submit [problem] [files...]`：提交；不给文件时按题目配置自动收集
- `history [problem] [submission-id]`：查看提交历史，或查看某次提交详情
- `nick <name>`：修改排行榜昵称（全局，所有实验通用）
- `track [problem] <metric_id>`：选择某道题的赛道
- `completion`：生成 shell 自动补全脚本

## 2. 运行方式

开发期最直接的方式是：

```bash
go run ./apps/cli/cmd/labkit --help
```

如果你要分发可执行文件，可以先构建：

```bash
bash scripts/build-cli.sh
```

也可以只构建指定平台：

```bash
bash scripts/build-cli.sh linux/amd64 darwin/arm64
```

## 3. 配置文件和优先级

LabKit CLI 当前使用 TOML 配置。建议把“身份信息”和“项目默认值”分开管理。

### 3.1 全局配置

全局配置默认在：

```text
~/.config/labkit/config.toml
```

它主要保存：

- 默认 server
- 按 server 维护的本地密钥路径
- 密钥指纹
- 私钥是否加密

典型示例：

```toml
# ~/.config/labkit/config.toml
default_server_url = "http://localhost:8083"

[servers."http://localhost:8083"]
key_path = "/home/user/.config/labkit/keys/localhost_8083_ed25519"
key_fingerprint = "SHA256:..."
encrypted = false
```

### 3.2 项目配置

项目配置文件是：

```text
.labkit/config.toml
```

CLI 会从当前目录开始，向上查找最近的 `.labkit/config.toml`。它由助教放在材料包根目录，内容是：

- `server_url`
- `lab`：实验 ID
- `[problems.<id>] dir`：每道题对应的目录（相对于 `.labkit/` 所在目录）

示例：

```toml
# perflab/.labkit/config.toml
server_url = "https://lab.ics.example"
lab = "perflab"

[problems.p1]
dir = "levels/L1_locality"

[problems.p2]
dir = "levels/L2_redundancy"
```

规则：

- `dir` 必须是项目内的相对路径，不能是绝对路径、不能含 `..`；两道题不能映射到同一个目录。
- 有 `[problems]` 就必须有 `lab`；写错的键直接报错。
- 只写 `lab`、不写映射也可以，这时每条命令都要显式给出题目。

有了它之后：

```bash
cd perflab/levels/L1_locality
labkit submit            # 提交 p1，文件按 manifest 自动收集
labkit board             # p1 的排行榜

cd perflab
labkit board             # 实验概览
labkit submit p2         # 在根目录提交 p2
```

### 3.3 环境变量和命令行参数

当前最常用的覆盖方式有两个：

- `LABKIT_SERVER_URL`：设置默认 server
- `LABKIT_CONFIG_DIR`：改掉全局配置目录

另外，根命令也支持三个全局参数：

- `--config-dir`：指定配置目录
- `--server-url`：指定 server
- `--lab`：指定实验，或实验加题目：`--lab perflab`、`--lab perflab/p1`

### 3.4 覆盖优先级

可以这样理解当前行为：

- `server_url` 的优先级是：`--server-url` > `LABKIT_SERVER_URL` > `.labkit/config.toml` > 全局 `default_server_url` > 内建默认值 `http://localhost:8080`
- `lab` 的优先级是：`--lab` > `.labkit/config.toml`
- 题目按这个顺序确定，都没有就不猜：
  1. `--lab perflab/p1`
  2. 命令里写的题目：`labkit submit p1`、`labkit board p1`、`labkit history p1`、`labkit track p1 <metric>`
  3. 当前目录在某个 `[problems.<id>] dir` 里面（任意深度，取最深的映射）
  4. 都没有：`board` 显示实验概览，其它命令报错并列出可选题目
- `--lab` 指定的题和命令里写的题不一致时直接报错；`--lab` 换成了别的实验时，配置里的目录映射不生效
- 身份信息始终来自全局配置，不从项目配置里读取

这意味着：

- 你可以在材料包里固定默认 `server_url`、`lab` 和题目目录
- 你也可以临时用 `--server-url` 或 `--lab` 覆盖它
- `keys`、`revoke`、`web`、需要签名的 `submit` / `history` / `nick` / `track` 依赖的仍然是全局身份状态

## 4. 推荐使用流程

第一次接入某个 lab 时，建议按下面的顺序来：

1. 下载材料包（根目录已带 `.labkit/config.toml`）
2. 运行 `labkit auth` 完成设备绑定
3. 在根目录 `labkit board` 看实验概览
4. 进入题目目录写代码
5. 在题目目录里 `labkit submit` 提交
6. 用 `labkit history` 回看结果，必要时再用 `labkit history <submission-id>` 看详情

日常在题目目录里通常就是三条命令轮换：

```bash
labkit board
labkit submit
labkit history
```

## 5. 命令详解

### 5.1 `labkit auth`

用途：把当前机器绑定到你的账号，并为当前 server 准备本地 Ed25519 私钥。

基本用法：

```bash
labkit auth
labkit auth --rotate-key
labkit auth --encrypt
labkit auth --no-encrypt
```

它的实际行为是：

1. 解析当前 server URL
2. 检查这个 server 是否已经有可复用的本地私钥
3. 如无可用密钥，则生成新的 Ed25519 密钥对
4. 调 `POST /api/device/authorize` 发起设备授权
5. 在终端显示浏览器访问地址和用户验证码
6. 持续轮询，直到服务端确认授权完成
7. 把这个 server 的 keyring 信息写回全局配置

需要特别注意的点：

- 对同一个 `server_url` 再次运行 `auth` 时，默认会复用已有密钥
- 只有传 `--rotate-key` 才会主动生成新密钥
- 交互式终端里，如果你没显式传 `--encrypt` 或 `--no-encrypt`，CLI 会询问是否给私钥加口令
- 非交互环境里，必须显式传 `--encrypt` 或 `--no-encrypt`
- 如果私钥已经加密，后续需要签名的命令会要求你输入口令

本地开发没有真实 OAuth 时，可以参考 [本地认证与 Admin 鉴权说明](/home/starrydream/ICS2/LabKit/docs/reference/local-auth.md) 里 dev bind 的做法。

### 5.2 `labkit keys`

用途：列出当前 server 上你已经绑定的设备密钥。

基本用法：

```bash
labkit keys
```

这个命令需要先完成 `auth`。输出里会显示：

- key id
- device name
- 创建时间

如果你看到 `key id is required; run auth first`，说明当前 server 还没有可用身份。

### 5.3 `labkit revoke <key-id>`

用途：撤销某个已绑定设备。

基本用法：

```bash
labkit revoke 3
```

这个命令会向服务端发送签名请求，撤销指定的 key id。它不会自动删除你本地磁盘上的私钥文件；它做的是“让这个密钥不再被服务端接受”。

### 5.4 `labkit web [path]`

用途：用 CLI 当前身份直接打开网页端会话。

基本用法：

```bash
labkit web
labkit web /profile
labkit web /labs/local-smoke
```

默认跳转路径是 `/profile`。

这个命令有两个约束：

- 必须先 `auth`
- `path` 必须是站内相对路径，必须以 `/` 开头，不能写成完整 URL

CLI 会先向服务端申请一次性网页登录 ticket，再尝试自动打开浏览器。如果自动打开失败，它会把 URL 打印出来，供你手动访问。

### 5.5 `labkit labs`

用途：列出你能看到的所有实验和题目（ID、名称、状态、截止时间，以及补交截止时间），方便查 `--lab` 该写什么。

```bash
labkit labs
```

### 5.6 `labkit board [problem]`

用途：查看某道题的排行榜；没确定题目时显示实验概览。

```bash
labkit board               # 在题目目录里：本题排行榜；在根目录：实验概览
labkit board p1
labkit board p1 --by runtime_ms
```

- 排行榜默认按本题的 `rank_by` 排序；`--by` 换成别的指标。`--by` 必须配合确定的题目。
- 实验概览列出每道题的名称、状态、我的名次 / 上榜人数、我的成绩和今日剩余次数。
- 未认证也能看公开排行榜；已认证时走签名请求，会标出你所在的行和你的次数。签名被拒（例如密钥被撤销）时退回公开视图并给出提示。

### 5.7 `labkit submit [problem] [files...]`

用途：提交某道题。

```bash
labkit submit                    # 在题目目录里，文件自动收集
labkit submit p1                 # 在任意目录，按映射去 p1 的目录收集文件
labkit submit p1 kernel.c        # 显式给文件
labkit submit kernel.c           # 在题目目录里显式给文件
labkit submit p1 --detach
```

第一个参数只有在它恰好是本实验的题目 ID 时才被当成题目，否则当成文件（`./p1` 这样的路径永远是文件）。

不给文件时：

- 按服务器上本题 `submit.files` 的列表，从本题映射的目录里收集（即使你在它更深的子目录里，也从映射的目录收集）。
- 缺哪个文件就报哪个文件和目录。
- 题目没有目录映射时直接报错，提示你补映射或显式给文件，不会去当前目录乱找。

之后的流程：

1. 按本题 `submit.files` 严格校验文件名（缺文件、多文件、重名都会报错；校验依据是文件名，不是路径）
2. 本地打包并计算内容哈希
3. 签名 precheck，拿到本题的次数信息和最近一次提交的哈希
4. 正式上传（签名里带实验和题目，换题重放会被拒绝）
5. 默认等待评测结束，输出结果、分数和次数摘要

等待行为：

- `--detach` 和 `--no-wait` 都表示提交后立刻退出
- 等待中按 `Ctrl+C` 不会取消提交；之后用 `labkit history` 或 `labkit board` 再看

重复提交提示：

- 本次内容和你在这道题上的最近一次提交完全一致时，交互式终端会软确认：回车继续，`n` / `no` 取消
- 非交互环境只打印 warning 并继续

每日次数按题目分别计算。

### 5.8 `labkit history [problem] [submission-id]`

用途：查看某道题的提交历史，或单次提交详情。

```bash
labkit history
labkit history p1
labkit history p1 sub_123456
labkit history sub_123456        # 在题目目录里
```

只有一个参数时：是本实验题目 ID 就当题目，否则当提交 ID。这个命令必须先 `auth`。

### 5.9 `labkit nick <name>` 与 `labkit track [problem] <metric_id>`

`nick` 修改你的全局昵称，所有实验的排行榜都显示它：

```bash
labkit nick alice
```

`track` 选择某道题的赛道：

```bash
labkit track throughput          # 在题目目录里
labkit track p1 throughput
```

前提是本题的 `[problem.board].pick = true`，且指标在本题里声明过；否则报 `track selection is disabled` 或无效赛道。

### 5.10 `labkit completion`

用途：生成 shell 自动补全脚本。

例如：

```bash
labkit completion bash
labkit completion zsh
```

这是 Cobra 自带的标准命令，适合你把 `labkit` 装进本机 PATH 之后再使用。

## 6. 常见报错和处理方式

### 6.1 `server URL is required`

说明当前命令无法确定要连哪个 server。常见解决方式：

- 补 `--server-url`
- 设置 `LABKIT_SERVER_URL`
- 在 `.labkit/config.toml` 里写 `server_url`
- 先跑一次 `labkit auth`，让全局配置记住默认 server

### 6.2 `lab id is required; pass --lab or set lab in .labkit/config.toml`

说明当前命令需要知道你在操作哪个实验。传 `--lab <lab-id>`，或在材料包根目录运行（它带 `.labkit/config.toml`）。

### 6.2.1 `no problem selected for lab ...`

实验确定了，但不知道是哪道题。错误信息会列出可选题目；按提示写 `labkit submit <problem>`、`--lab <lab>/<problem>`，或进入题目目录再运行。

### 6.2.2 `CLI 版本过旧，请运行 labkit update`

服务端已经升级到实验 / 题目两级结构，旧版 CLI 用的接口已移除。运行 `labkit update`。

### 6.3 `key id is required; run auth first`

说明这是一个必须签名的命令，但当前 server 还没有可用身份。先运行：

```bash
labkit auth
```

### 6.4 `private key is encrypted; rerun in an interactive terminal`

说明你的私钥已经加密，但当前命令运行在非交互环境，CLI 没法弹出口令提示。改成在交互式终端里运行即可。

### 6.5 `redirect path must be a site-relative path`

说明你给 `labkit web` 传的路径不合法。正确写法类似：

```bash
labkit web /profile
labkit web /labs/local-smoke
labkit web /labs/local-smoke/smoke/board
```

不要写成：

```bash
labkit web https://example.com/profile
```

## 7. 一套更顺手的日常配置

材料包根目录放一份 `.labkit/config.toml`（见 3.2），只做一次认证：

```bash
labkit auth
```

之后在题目目录里：

```bash
labkit board
labkit submit
labkit history
labkit web
```

在根目录：`labkit board` 看实验概览，`labkit submit p2` 交某道题。
