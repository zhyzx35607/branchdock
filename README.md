# Branchdock

Branchdock 是一款本地 Git 并行工作区管理工具。它基于 `git worktree`，通过网页管理台和命令行查看、创建工作区，审阅改动，保存或应用 Git 暂存，并将本地分支上的提交挑选到其他工作区。Branchdock 不需要账号或云端服务；实际版本控制操作由本机 Git 执行。

## 功能

- **管理多个工作区**：查看工作区目录、分支、未提交文件数，以及相对上游或主工作区分支的领先/落后提交数；从当前提交或指定基准创建新分支工作区，也可检出未被其他工作区占用的本地分支。
- **审阅与清理**：查看文件状态、文本差异和分支比较；网页管理台仅允许移除非主工作区，且有未提交改动或被忽略的本地内容时会拒绝移除。网页和命令行均可清理已合并的本地分支；移除工作区不会删除其分支。
- **导出未提交净补丁**：将一个工作区相对其当前 `HEAD` 的已跟踪文件最终改动导出为可在相同基准提交的另一工作区检查并应用的 Git 补丁。
- **预览分支合并**：查看来源本地分支合入目标本地分支后的状态、文件变化和冲突详情；只生成预览，不会执行合并、切换分支或修改 HEAD、引用、索引和工作区。Git 可能在本地对象库写入计算用对象。
- **Git 暂存架**：将改动保存到 Git stash，或将整条暂存应用到另一个工作区。也可以跨暂存查找文件，比较不同版本与当前工作区的差异，只另存需要的版本。原暂存会保留，需手动删除。
- **挑选提交**：查看仓库本地分支的近期提交，并在目标工作区执行 `cherry-pick`；分支、提交列表和操作状态查询均为只读，只有 `apply`、`continue` 和 `abort` 会写入工作区或改变挑选状态。
- **审阅提交范围**：在网页管理台选择一个本地分支及起止提交（起点和终点均包含），查看范围内的提交和涉及文件，并展开单个文件查看差异；可按代码、配置、文档或其他文件类型筛选文件列表，筛选只影响展示的文件清单和逐文件差异，不缩小提交范围或范围统计；可下载独立 HTML 审阅报告，保存后双击即可离线打开。审阅只读取本地 Git 数据，不联网，也不修改工作树、索引或分支引用。
- **预览并撤销提交**：在提交详情中查看单个提交涉及的文件和反向差异，确认后通过 Git 创建中文说明的撤销提交；原提交和后续历史均保留。
- **查看提交去向**：按本地分支、已缓存远端分支和标签查看哪些引用包含指定提交，并显示本地分支对应的工作区目录；查询只读且不联网。
- **找回已丢失的提交**：查看本地 reflog 中的提交及其引用状态；可预览仍保存在对象库中的提交，再创建新分支保存。
- **跨工作区搜索**：在一个或多个工作区中搜索 Git 已跟踪文件，并查看匹配位置和上下文。
- **分支状态概览**：在网页管理台选择一个本地目标分支，或在 CLI 中指定目标分支，查看各本地分支相对目标的领先/落后提交数、工作区改动和最近提交信息。

## 快速上手

下面以本地仓库中的 `main` 和 `feature/login` 分支为例，演示从启动管理台到比较分支的完整流程。示例只读取或操作当前指定的本地仓库，不会自动联网同步远端内容。

### 1. 启动网页管理台

先确认已安装 Git 和 Go 1.22 或更高版本，然后进入要管理的仓库目录：

```sh
cd /path/to/your-repository
go run github.com/zhyzx35607/branchdock@latest serve --repo . --open
```

首次运行可能需要下载 Go 模块。命令成功后会启动本机网页管理台并尝试打开浏览器；默认地址为 `http://127.0.0.1:8765`。如果不希望自动打开浏览器，去掉 `--open`，再访问终端输出的地址。使用完毕后在终端按 `Ctrl+C` 停止服务。

### 2. 创建独立工作区

如果要直接使用下面的 CLI 命令，请先安装 Branchdock，并确保 Go 的 `bin` 目录已加入 `PATH`：

```sh
go install github.com/zhyzx35607/branchdock@latest
```

可以在网页的“创建工作区”表单中从 `main` 创建 `feature/login`，也可以直接使用 CLI：

```sh
branchdock create --repo . \
  --branch feature/login \
  --base main \
  --path ../worktrees/feature-login
cd ../worktrees/feature-login
```

新工作区位于独立目录，原工作区不会切换分支或被覆盖。若 `feature/login` 已经存在且尚未被其他工作区使用，可添加 `--existing` 直接检出该分支：

```sh
branchdock create --repo . --branch feature/login --existing --path ../worktrees/feature-login
```

### 3. 比较工作区分支

提交改动后，回到任意一个包含这两个本地分支的仓库目录运行：

```sh
branchdock branch-diff --repo . --base main --target feature/login
```

这里 `--base` 是基准分支，`--target` 是待审阅分支。比较结果会列出双方独有的提交、文件和行数变化，并预览可能的合并冲突；“领先”表示目标分支比基准分支多出的提交，“落后”表示目标分支缺少的基准分支提交。该命令只读已提交内容，不会合并、切换分支或修改工作区。

也可以在网页管理台的“分支差异与补丁”区域填写基准分支 `main` 和待审阅目标分支 `feature/login`，点击“比较分支”查看相同结果；要审阅另一条分支时，直接改填目标分支后重新比较即可，无需切换当前工作区分支。需要留档时可下载 Markdown 报告。

### 4. 按提交范围审阅

在网页管理台的“提交范围评审”中选择一个本地分支，再选择起始提交和结束提交；提交范围包含起点和终点。点击“评审提交范围”后，可以查看范围内的提交及其涉及文件，并展开文件查看对应差异。变更文件列表可按代码、配置、文档或其他类型筛选；筛选只影响显示的文件清单和逐文件差异，不会缩小起止提交定义的完整范围，也不改变提交列表或范围统计，因此筛选后的文件列表不能代表完整比较范围。

评审完成后，在结果区域点击“导出审阅报告”，将独立报告保存为 HTML 文件。报告包含范围信息、提交列表、范围统计和当前筛选下显示的文件差异；它不依赖 Branchdock 服务或网络，可直接在文件管理器中双击离线打开。若浏览器未显示完整内容，请确认已完整保存导出的 `.html` 文件，再直接从本地文件打开；无需重启管理台或调整网络权限。若要在报告中查看全部文件及差异，请先点击“清除类型筛选”，再导出报告。审阅只读取本地 Git 数据，不会联网获取远端更新、切换分支或修改工作树、索引和分支引用。

## 查看待合入提交

`unmerged-worktree-commits` 会扫描仓库登记的工作区及其本地分支，按工作区和分支列出相对指定基准分支尚未可达的提交。下面的演练会创建一个独立工作区并提交一条功能改动：

```sh
branchdock create --repo . \
  --branch feature/demo \
  --base main \
  --path ../worktrees/feature-demo
printf 'demo\n' > ../worktrees/feature-demo/demo.txt
git -C ../worktrees/feature-demo add demo.txt
git -C ../worktrees/feature-demo commit -m '添加演示改动'
```

回到主仓库目录后运行 CLI 查询：

命令语法是 `branchdock unmerged-worktree-commits --repo DIR --base BRANCH [--json]`。其中 `DIR` 是仓库目录，`BRANCH` 是本地基准分支。

```sh
branchdock unmerged-worktree-commits --repo . --base main
branchdock unmerged-worktree-commits --repo . --base main --json
```

文本输出按工作区和分支分组，并列出每条未合入提交的提交编号、提交说明等信息。`--json` 输出同一查询结果的机器可读版本，适合脚本或其他工具处理。只要提交对象仍存在且工作区分支的提交尖端无法从 `main` 到达，就会列入结果；已经合并到 `main`、或本身可从 `main` 到达的提交不会列入。

网页入口使用本地管理台：

```sh
branchdock serve --repo . --open
```

浏览器打开管理台后，在工作区概览中进入待合入提交入口，选择 `main` 作为基准即可查看同一批工作区提交。网页和 CLI 都只读取本地 Git 数据，不会自动执行 `fetch` 或其他联网同步。

查询结果受本地 Git 可达性限制。

- 只会读取本地引用、对象库和已经登记的工作区。远端已有但尚未 `fetch` 到本地的更新不会出现。
- 提交对象被垃圾回收清除，或只能通过已过期的 reflog 找到时，工具无法再发现该提交。
- 未提交、未跟踪或被忽略的文件改动不是提交，因此不会出现在待合入提交清单中。
- detached HEAD 或没有本地分支引用的工作区只要 HEAD 指向有效提交，仍会按工作区路径比较，但不会显示分支名。尚未创建首个提交的 unborn 工作区没有可比较的提交，查询会提示无法解析该工作区的 HEAD；先创建首个提交并检出本地分支，再重新查询。

## 安装与启动

需要安装 Git。通过 Go 运行或从源码构建需要 Go 1.22 或更高版本。

### 一键启动网页管理台

在目标 Git 仓库目录执行：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo . --open
```

首次运行时，Go 可能需要下载模块。Branchdock 会启动网页管理台并尝试打开默认浏览器；按 `Ctrl+C` 停止。默认监听 `127.0.0.1:8765`，仅供本机访问。若不想自动打开浏览器，省略 `--open`：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo .
```

也可以安装命令后启动：

```sh
go install github.com/zhyzx35607/branchdock@latest
branchdock serve --repo . --open
```

也可以从源码运行网页管理台：

```sh
git clone https://github.com/zhyzx35607/branchdock.git
cd branchdock
go run . serve --repo /你的/Git/仓库 --open
```

也可以在源码仓库目录构建可执行文件并启动：

```sh
go build -o branchdock .
./branchdock serve --repo /你的/Git/仓库 --open
```

### 分支状态视图

在仓库目录中运行以下命令，可在 CLI 查看所有本地分支相对 `main` 的状态；指定 `--json` 可输出 JSON：

```sh
branchdock branch-status --repo . --target main
branchdock branch-status --repo . --target main --json
```

也可以运行 `branchdock serve --repo . --open` 启动网页管理台，在“本地分支状态”区域选择目标分支并刷新：

- **领先**表示该分支有多少提交尚未包含在目标分支中；**落后**表示目标分支有多少提交尚未包含在该分支中。
- 网页中的“已合并”表示分支当前提交已包含在所选目标分支中；“上游跟踪状态”表示本地分支是否配置了 Git 上游引用，不代表远端内容已同步。
- 已检出到工作区的分支会显示改动文件数、最近提交说明及提交时间；未检出的分支会标记为“未检出工作区”。CLI 中这类分支的改动数为 `0`，但这不代表工作区状态为干净。
- 网页视图可按相对目标分支的已合并/未合并状态，以及是否配置上游分支进行筛选；导出 CSV 时只包含当前筛选后显示的候选分支。
- 状态仅根据本地分支和工作区读取，不会自动获取远端更新，也不会切换分支或修改仓库。
- 分支状态报告是只读的；筛选或导出不会删除分支。

### 分支审阅与同步就绪检查

`branch-review` 审阅指定工作区的当前分支，显示它相对所选目标的同步状态、领先/落后提交数，以及可复制的 Git 检查或更新命令。`--base` 是比较目标，支持本地分支（如 `main`）和远程跟踪引用（如 `origin/main` 或 `refs/remotes/origin/main`）：

```sh
branchdock branch-review --repo . --base main
branchdock branch-review --repo . --base origin/main --json

# 在 Branchdock 源码目录中运行
go run ./cmd/branchdock branch-review --repo /path/to/repository --base main
```

`ahead` 始终表示**当前分支独有的提交数**，`behind` 表示**目标独有的提交数**，不是未提交文件数量。状态含义如下：

| 状态 | 领先 / 落后 | 提示与建议 |
| --- | --- | --- |
| `synced`（已同步） | 0 / 0 | 本地提交图一致，无需更新。 |
| `ahead`（领先） | 大于 0 / 0 | 当前分支无需从该目标更新，可先审阅本分支独有提交。 |
| `behind`（落后） | 0 / 大于 0 | 确认并保存工作区改动后，可复制 `git merge --ff-only` 命令手动快进。 |
| `diverged`（已分叉） | 均大于 0 | 双方均有独有提交，先人工审阅，再决定是否手动合并；可能产生冲突。 |
| `uncomparable`（无法比较） | 不可用 | 缺少目标、远程配置或可读取的提交历史等；根据中文提示处理，不能视为已同步。 |

默认 `--scope committed` 展示目标与当前 `HEAD` 相对共同祖先的已提交差异；`--scope uncommitted` 只展示暂存、未暂存和未跟踪文件，不含已提交改动。切换审阅范围不会改变同步计数；文件清单为空也不代表分支已同步。

`--json` 输出完整审阅对象，而不是分支数组；同步信息位于 `.sync`，包含双方名称、计数、`.sync.status`、`.sync.reason`、`.sync.message` 和 `.sync.commands`。正常比较时 `reason` 为空；无法比较时会给出原因代码，如 `missing_remote` 或 `missing_target`，此时不要把零计数当作已同步。以下节选一个当前分支落后目标的结果；完整输出还包含引用名称以及文件差异：

```json
{
  "sync": {
    "current": "feature/login",
    "target": "main",
    "ahead": 0,
    "behind": 1,
    "status": "behind",
    "reason": "",
    "message": "当前分支落后于目标，可以在确认工作区状态后尝试仅快进合并。 仅基于本地引用快照，未执行 fetch，不代表实时远端状态。",
    "commands": [
      {
        "label": "查看当前工作区与分支",
        "command": "git -C '/path/to/repository' status --short --branch"
      },
      {
        "label": "确认并保存工作区改动后，手动快进合并",
        "command": "git -C '/path/to/repository' merge --ff-only -- 'refs/heads/main'"
      }
    ]
  }
}
```

两套网页入口也可查看同步状态并复制命令：

- **主管理台**：运行 `branchdock serve --repo . --open`，在工作区卡片点击“分支比较”，进入“改动审阅”，选择比较目标并点击“查看改动”。
- **内嵌网页**：运行 `branchdock web --root .`，在“本地分支比较”中选择基准分支与待审阅的目标分支，点击“比较分支”。同步面板会明确显示双方名称；此处以待审阅分支为当前端、基准分支为同步目标，避免混淆方向。

**只读边界**：本检查不联网、不自动执行 `fetch`、`pull`、`push`、`merge`、`rebase` 或 `reset`，也不切换分支、修改索引、工作树或分支引用；复制按钮只把命令放入剪贴板，不会执行。手动运行更新命令可能改变仓库，请先核对所在工作区与分支并妥善保存改动；若所选分支未在该路径检出，检查只提示你前往对应工作区，不提供直接合并命令。

本地分支和远程跟踪引用都只是**本地快照**，不能证明真实远端最新。如需获取更新，请在确认远程配置后自行执行 `git fetch --prune origin`，再以 `--base origin/main` 重新检查；`fetch` 不会自动移动本地 `main`，所以仍比较 `--base main` 时结果可能保持不变。缺少目标或远程时，按中文提示检查分支、远程配置并手动获取引用，不会伪装成已同步。

可运行 [`examples/sync_readiness/README.md`](examples/sync_readiness/README.md) 中的隔离演练，依次观察一致、领先、落后、分叉、无法比较，以及远端变化但本地尚未 `fetch` 的情况。

#### 在主管理台演练分支审阅

在 Branchdock 源码仓库根目录运行下面整段命令，需要 Git 2.41 或更高版本和 Go 1.22 或更高版本。Git 写入均发生在临时演练仓库及其工作区内，源码仓库用于构建 CLI。

```sh
mkdir -p "${TMPDIR:-/tmp}" &&
review_demo_dir=$(mktemp -d "${TMPDIR:-/tmp}/branchdock-review.XXXXXX") &&
(
  set -eu
  demo_repo="$review_demo_dir/repo"
  demo_worktree="$review_demo_dir/feature-review"
  review_file='登录 流程.md'
  git init -q -b main "$demo_repo"
  git -C "$demo_repo" config user.name 'Branchdock Demo'
  git -C "$demo_repo" config user.email demo@example.invalid
  git -C "$demo_repo" config commit.gpgsign false
  printf 'Branchdock 审阅示例\n' > "$demo_repo/$review_file"
  git -C "$demo_repo" add -- "$review_file"
  git -C "$demo_repo" commit -qm '初始化演示仓库'
  git -C "$demo_repo" branch review-base
  git -C "$demo_repo" worktree add -q -b feature/review "$demo_worktree" main
  printf '\n补充登录流程说明\n' >> "$demo_worktree/$review_file"
  git -C "$demo_worktree" add -- "$review_file"
  git -C "$demo_worktree" commit -qm '补充登录流程说明'
  go build -o "$review_demo_dir/branchdock" .
  printf '演练仓库：%s\n' "$demo_repo"
  exec "$review_demo_dir/branchdock" serve --repo "$demo_repo" --addr 127.0.0.1:0
)
```

服务会自动选择一个空闲本地端口。打开终端打印的管理台地址，在 `feature/review` 工作区卡片点击“分支比较”，进入“改动审阅”。选择 `review-base`，保留“已提交”，点击“查看改动”。同步面板会显示“当前领先 1 · 当前落后 0”。在 `登录 流程.md` 对应的行点击“查看差异”，可以看到新加的登录流程说明。

继续在同一页面向下找到“分支差异与补丁”，将“基准端点（分支 / tag / 提交）”填为 `review-base`，“目标端点（分支 / tag / 提交）”填为 `feature/review`，将“精确范围”留空，点击“比较分支”。展开文件清单中的 `登录 流程.md`，查看完整补丁，在“评审备注”中填写“请确认登录失败后的提示文案。”，再点击“下载 Markdown 报告”。打开下载的 `branch-diff.md`，核对文件名、增加的“补充登录流程说明”和“评审备注”中的这条备注。

评审备注仅保留在当前页面的当前比较中。重新比较、刷新页面或重新打开“分支比较”会清空备注，请在当前结果显示期间完成下载。

可以在服务运行时，从另一个终端对演练仓库删除 `review-base`，演练比较失败后的恢复。下方命令中的路径替换为启动时打印的演练仓库路径。

```sh
git -C '/演练仓库路径' branch -d review-base
```

回到“分支差异与补丁”，继续以 `review-base` 为基准点击“比较分支”。页面会显示比较失败原因，并清除上一轮比较的下载入口。将基准改为仍存在的 `main`，目标保留 `feature/review`，再次点击“比较分支”，即可恢复文件差异和下载入口。重新填写评审备注并下载 Markdown，核对恢复后的报告内容。

演练结束后在服务终端按 `Ctrl+C`。

### 分支活跃度

在 Branchdock 源码仓库目录中运行以下命令，可按最近提交时间查看本地分支活跃度：

```sh
go run ./cmd/branchdock branch-activity --repo . --stale-after 30d
```

`--stale-after 30d` 将超过 30 天没有新提交的分支标记为“可能停滞”；命令仍会按最近提交时间倒序显示全部本地分支，不会隐藏旧分支。输出包含每个分支的最近提交时间和提交摘要。该查询只读取本地 Git 数据，不会联网、切换分支或修改仓库；添加 `--json` 可输出 JSON，也可将阈值改为其他正天数（如 `7d`）或 Go 时长（如 `720h`）。

## 查看分支提交范围

在仓库目录中运行以下命令，可查看 `feature` 相对 `main` 独有的提交，以及 `main` 中 `feature` 尚未包含的提交。添加 `--json` 可输出 JSON：

```sh
branchdock branch-commit-range --repo . --base main --target feature
branchdock branch-commit-range --repo . --base main --target feature --json
```

文本输出会按方向列出提交数和每个提交的编号、摘要，并显示目标分支相对共同基点的文件变化统计与文件清单。例如，领先表示目标分支 `feature` 有而基准分支 `main` 没有的提交；落后表示基准分支 `main` 有而目标分支 `feature` 没有的提交：

```text
比较分支：main...feature
目标分支领先基准分支：2 个提交
目标分支落后基准分支：1 个提交
领先提交清单（目标分支独有）：
  a1b2c3d4e5f6789012345678901234567890abcd  添加搜索入口
  d4e5f6a7b8c9d012345678901234567890abcdef  修正筛选条件
落后提交清单（基准分支独有）：
  7a8b9c0d1e2f3456789012345678901234567890  更新配置说明
文件变化：2 个，+3 / -1
文件清单：
  [A] search.go（+3 / -0）
  [M] config.go（+0 / -1）
只读查询：不执行合并、切换分支或改写提交。
```

`--json` 输出是完整比较对象；以下仅展示提交范围相关字段，完整输出还包含合并基点和文件差异摘要。`ahead_commits` 是目标分支独有提交，`behind_commits` 是基准分支独有提交；每项包含提交编号和摘要：

```json
{
  "base": "main",
  "target": "feature",
  "ahead": 2,
  "behind": 1,
  "ahead_commits": [
    {"hash": "a1b2c3d4e5f6789012345678901234567890abcd", "subject": "添加搜索入口"},
    {"hash": "d4e5f6a7b8c9d012345678901234567890abcdef", "subject": "修正筛选条件"}
  ],
  "behind_commits": [
    {"hash": "7a8b9c0d1e2f3456789012345678901234567890", "subject": "更新配置说明"}
  ]
}
```

也可以运行 `branchdock serve --repo . --open` 打开网页管理台，在“分支差异与补丁”区域填写基准分支 `main` 和目标分支 `feature` 并点击“比较分支”；比较结果会显示两侧的提交数和提交摘要。该查询只读取本地提交，不会联网获取远端更新、切换分支或修改工作树、索引和分支引用。

## 分支比较快速开始

请先安装 Git 和 Go 1.22 或更高版本，再安装 CLI。在包含本地 `main` 和 `feature` 分支的仓库目录执行。`--base` 和 `--target` 用于共同基点（三点）分支比较，比较方向是“基准 ← 目标”。标签、提交 SHA 或其他提交表达式请使用成对的 `--base-ref` 和 `--target-ref` 做精确端点比较：

```sh
go install github.com/zhyzx35607/branchdock@latest
branchdock branch-diff --repo . --base main --target feature
```

导出 Markdown 报告或完整 Git 补丁：

```sh
branchdock branch-diff --repo . --base main --target feature --format markdown --output branch-diff.md
branchdock branch-diff --repo . --base main --target feature --patch branch-diff.patch
```

也可以启动网页管理台进行比较：

```sh
branchdock serve --repo . --open
```

在网页的“分支差异与补丁”区域输入基准和目标端点，点击“比较分支”即可查看差异，并下载 Git 补丁或 Markdown 报告。

预览单个已变更文件时，可在 CLI 命令中添加 `--file`；此参数可重复指定。网页比较结果中展开变更文件即可查看对应文本差异：

```sh
branchdock branch-diff --repo . --base main --target feature --file src/login.go
```

默认分支比较从共同基点计算目标分支的已提交文件差异，不包含暂存、未暂存或未跟踪的工作区改动。比较为只读操作，不会切换分支，也不会修改工作树、索引或分支引用。

### 审阅后复制 GitHub Compare 链接

网页管理台可以在分支审阅完成后生成可分享的 GitHub Compare 链接。进入包含目标仓库的目录，启动网页并打开终端打印的本地地址。

```sh
branchdock web --root .
```

在“本地分支比较”中选择基准分支 `main` 和目标分支 `feature/login`，点击“比较分支”，审阅提交列表、文件变化和逐文件差异。审阅完成后点击结果区域的“复制 Compare 链接”，再将剪贴板中的链接发送给团队成员，或粘贴到 Pull Request、Issue 和其他审阅记录中。

链接使用以下格式。

```text
https://github.com/<owner>/<repo>/compare/<base>...<target>
```

其中 `<owner>/<repo>` 来自仓库配置的 GitHub remote，`<base>` 和 `<target>` 是所选分支名。收件人需要能够访问 GitHub 仓库，且这两个分支已经存在于 GitHub 上。链接不代表本地未推送的提交已经存在于远端。Branchdock 只根据 remote 和分支名生成链接并复制到剪贴板，不会执行 `push`、`merge` 或修改仓库。

命令行可执行相同的分支审阅。

```sh
branchdock branch-diff --repo . --base main --target feature/login
```

CLI 的默认文本输出会显示 `GitHub Compare 链接`，复制其后的 URL 即可分享。生成链接使用 `--base` 和 `--target` 对应的本地分支名，分支名会进行 URL 编码。没有可用的 GitHub remote 时，CLI 会显示中文原因。精确端点比较的 `--base-ref` 和 `--target-ref` 模式会显示暂不支持 GitHub Compare 链接的中文提示。

可从源码仓库目录一键验证 Compare 链接。

```sh
go run ./scripts/smoke_branchdock_compare_link/main.go
```

可分享的链接示例与演练说明见 [Compare 链接示例](examples/compare_link/)。分支审阅的提交范围、文件统计、补丁、Markdown 导出及仓库状态检查还可运行 `bash scripts/smoke_branch_compare.sh`。

## 导出双点提交范围补丁

安装 Branchdock 后运行以下命令，可比较 `BASE..TARGET` 两个提交的最终文件快照并导出 Git 补丁。这是直接比较两个端点的文件树，不是三点共同基点比较或提交列表；补丁支持文本和二进制文件。命令只读取本地 Git 数据，不会联网获取更新，也不会修改源仓库的工作树、索引或分支引用。`--output` 必须指向仓库之外尚不存在的文件，禁止在源仓库内输出或覆盖既有文件：

```sh
branchdock commit-range-patch --repo /path/to/project --range main..feature --output /tmp/feature.patch
```

先在要接收改动、且基于 `main` 快照的仓库中检查补丁，再应用；`git apply` 会修改接收仓库的工作树：

```sh
git -C /path/to/target-worktree apply --check --binary /tmp/feature.patch
git -C /path/to/target-worktree apply --binary /tmp/feature.patch
```

若两个快照没有文件差异，命令会明确报错且不创建补丁文件，而不是导出空补丁；范围为空、格式错误或端点无法解析为提交时也会报错。

从源码目录运行真实 Git 冒烟测试：

```sh
bash scripts/smoke_patch_export.sh
```

## 常用操作

### 查看与创建工作区

```sh
branchdock list --repo .
branchdock create --repo . --branch feature/search --base main
```

在 Branchdock 源码仓库根目录，也可通过源码中的额外入口运行以下命令；日常安装后的 CLI 优先使用上面的 `branchdock` 命令。这里的 `--root` 指定目标仓库路径（此处为当前目录）：

```sh
go run ./cmd/branchdock worktree create --root . --branch feature/search --base main
go run ./cmd/branchdock worktree list --root .
go run ./cmd/branchdock worktree remove --root . --path "../worktrees/feature search" --yes
go run ./cmd/branchdock web --root .
```

终端列表会显示各工作区的分支、路径和未提交状态。网页工作区概览会列出仓库关联工作区的分支、路径和改动状态，并标注主工作区和当前工作区。点击“打开工作区”会通过本机 Branchdock 服务在文件管理器中打开所选目录；服务仅接受同源本机请求，且只会打开当前仓库登记并存在的工作区。没有关联工作区时，页面会提示“仓库中没有可用工作区”；“复制路径”可将目录路径复制到剪贴板。网页还提供创建工作区、跨工作区搜索已跟踪文件和只读比较本地分支的功能。

### 工作区变更摘要

网页工作区概览和 CLI `worktree list` 都会显示各工作区相对比较目标领先的提交数，以及变更文件数、新增行数和删除行数。文件统计包含已提交差异、已暂存和未暂存的已跟踪文件改动，以及未跟踪文件。“未提交”列单独表示工作区是否有未提交改动。与目标分支一致、没有提交或文件差异时，摘要会显示说明文字而不是零计数；无法计算时，数值列以“—”代替，摘要说明列显示原因；没有可用原因时会说明摘要不可用。

### 检查工作区文件重叠

在仓库目录运行以下只读命令，可找出多个 Git 工作区中同时改动的同一路径：

```sh
branchdock worktree overlaps --root .
```

结果用于提示跨工作区的文件路径重叠，不会预测合并时是否发生冲突；是否冲突仍取决于实际合并基点和改动内容。查询不会切换工作区、修改文件或写入 Git 索引。

### 比较两个工作区的当前提交

在仓库目录中指定两个工作区路径，可只读比较它们当前 `HEAD` 的已提交历史与文件快照。请先用 `go run ./cmd/branchdock worktree list --root .` 查看路径，再将示例路径替换为实际目录：

```sh
go run ./cmd/branchdock worktree compare --root . --first ../worktrees/feature-a --second ../worktrees/feature-b
go run ./cmd/branchdock worktree compare --root . --first ../worktrees/feature-a --second ../worktrees/feature-b --json
```

比较会报告双方最近的共同提交（若存在），并分别列出第一、第二个工作区独有的提交；每条提交还会列出该提交涉及的文件及状态。若双方没有共同祖先，结果会标明没有共同基点，并按提交可达性分别列出只从第一或第二个 `HEAD` 可达的历史，不会因此中止比较。两个 `HEAD` 指向同一提交时，没有独有提交或提交文件差异；即使工作区处于游离 `HEAD` 状态，只要 `HEAD` 指向有效提交仍可比较。

结果也会分别显示两个工作区是否有未提交改动，并列出相关文件及暂存、未暂存、未跟踪等状态。这些工作区状态与已提交历史分开呈现，不会混入独有提交或提交文件列表；被忽略的文件不计入未提交状态。合并提交的文件清单按相对第一父提交的变化列出。要检查未提交文件的详细差异，请使用网页工作区概览中的“查看未提交文件”。运行 `go run ./cmd/branchdock web --root .` 并访问 `http://127.0.0.1:8080`，可在内嵌网页的“工作区提交与文件对比”区域选择两个工作区并查看结果。

要预览来源分支合入目标分支的结果，可在仓库目录中运行以下命令（请将示例分支名换成本地已有分支）：

```sh
go run . merge-preview --repo . --source feature/demo --target main
```

方向是“来源 → 目标”：`--source` 和 `--target` 分别取两个本地分支当前指向的已提交 `HEAD`，只比较这两个提交，不包含暂存、未暂存或未跟踪改动，也不会实际合并或切换分支。完整的临时仓库演练见下文“预览分支合并”，可从源码仓库根目录复制整段运行。预览需要 Git 2.38 或更高版本及所需的 `merge-tree` 功能；版本不足时会报错而不会退化为实际合并。两端提交若没有共同祖先，也无法生成合并预览；浅克隆可能需要先补齐共同历史。

网页“工作区提交与文件对比”也可选择来源和目标工作区，点击“预览来源合入目标”，查看已提交内容的合并状态、文件清单和冲突路径。运行以下 CI 同名冒烟脚本可验证完整链路（Python 3.12、Go、Git 2.38+、Playwright 及可用的 Chromium/Chrome 必须预先安装；缺少浏览器会失败，不会跳过验证）：

```sh
python -m pip install playwright==1.65.3
export PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH=/path/to/chrome
python3 scripts/smoke_worktree_merge_preview.py
```

脚本在隔离的真实 Git 仓库及六个工作树中，构建根入口 `go build -o ... .`，调用正式 `merge-preview` CLI、启动 `web` 并用真实浏览器操作表单，不模拟 API。干净和同时含暂存、未暂存、未跟踪改动的两轮验证均覆盖自动合并、冲突、无共同祖先无法预测、快进和无需合并；严格检查三方冲突正文、错误状态以及两轮结果完全一致。每个场景后对比全部工作树的分支、HEAD、引用、索引内容与时间戳、文件内容和 Git 状态，确保只读。完整脱敏命令、CLI/API/浏览器结果、前后快照、服务日志和页面截图保存在 `artifacts/worktree-merge-preview/`，总结果见 `smoke-report.json`。CI 已将 `setup-chrome` 输出的浏览器路径传给该脚本，无须修改工作流。

### 查看工作区未提交文件差异

此工作区差异页面由 Branchdock 源码中的额外入口提供。请在 Branchdock 源码仓库根目录运行；安装版 `branchdock serve` 是另一套网页管理台，不提供此页面。下面的示例会创建一个临时 Git 仓库，并让同一个文件同时包含已暂存和未暂存改动：

```sh
repo="$(mktemp -d)"
git -C "$repo" init
git -C "$repo" config user.name "Branchdock Demo"
git -C "$repo" config user.email "branchdock-demo@example.invalid"
printf '基准内容\n' > "$repo/example.txt"
git -C "$repo" add example.txt
git -C "$repo" commit -m "创建基线"
printf '已暂存内容\n' >> "$repo/example.txt"
git -C "$repo" add example.txt
printf '未暂存内容\n' >> "$repo/example.txt"
go run ./cmd/branchdock web --root "$repo"
```

首次运行时，Go 可能需要联网下载模块并编译。打开终端显示的本机地址（默认 `http://127.0.0.1:8080`）；保持终端窗口运行以继续使用，按 `Ctrl+C` 停止服务。临时仓库路径保存在 shell 变量 `repo` 中，停止服务后可用 `rm -rf "$repo"` 删除该演示仓库。

进入“仓库工作区概览”后，点击对应工作区行的“查看未提交文件”，面板会自动读取并按已暂存（staged）、未暂存（unstaged）和未跟踪（untracked）分组；展开具体文件即可查看差异。文件状态变化后，可点击“刷新文件列表”重新读取。已暂存差异比较 `HEAD` 与暂存区，未暂存差异比较暂存区与工作区，未跟踪差异显示新文件相对空文件的内容。

同一跟踪文件若同时有已暂存和未暂存改动，会分别列在两个分组中；展开各自条目可单独查看两部分差异。二进制文件会标记为二进制，不显示文本差异。网页中的“工作树补丁”是另一项功能：它可为选中的已跟踪文件生成暂存或未暂存补丁，未跟踪文件仅列为提醒。

查看文件列表和差异均为只读操作，不会暂存、取消暂存、修改或删除文件，也不会改写提交或分支。

`create` 默认从当前 `HEAD` 创建新分支；用 `--base` 指定基准提交或分支。要检出一个尚未被其他工作区占用的本地分支，添加 `--existing`。`--path` 可指定工作区目录：

```sh
branchdock create --repo . --branch bugfix/login --existing
branchdock create --repo . --branch feature/search --base main --path "../worktrees/search feature"
```

`create` 会在独立目录检出新工作区，不会切换或覆盖当前工作区。下面是一条可直接复制的完整示例；路径可以包含空格：

```sh
branchdock create --repo . --branch feature/search --base main --path "../worktrees/feature search"
cd "../worktrees/feature search"
```

要从已有分支创建工作区，需确保该本地分支尚未被其他工作区检出，并使用 `--existing`：

```sh
branchdock create --repo . --branch bugfix/login --existing --path ../worktrees/bugfix-login
cd ../worktrees/bugfix-login
```

命令成功后会显示关联分支、目标路径和可复制的 `cd` 命令。

#### 从网页管理台创建工作区

在目标仓库目录运行 `branchdock serve --repo . --open` 启动网页管理台。在页面顶部“创建工作区”表单中输入新分支名称或从建议列表选择已有分支，并选择“从基准新建分支”或“使用已有分支”。新建分支时可选择基准分支或填写提交；留空则使用当前 `HEAD`，使用已有分支时无需填写基准。目标目录可留空以自动生成，也可指定一个尚不存在且不在现有工作区目录内的路径。点击“创建工作区”后，页面会显示关联分支、目标路径和进入该目录的 `cd` 命令。已有分支必须未被其他工作区检出；若新分支名称已存在、已有分支已被占用或目标目录已存在，创建会失败，不会覆盖已有分支或目录。

CLI 创建入口就是已有的 `branchdock create`，无需另装或另用额外命令。网页管理台还提供工作区状态查看、差异审阅、分支比较和安全清理。

### 查看状态与移除工作区

列出仓库关联的所有工作区：

```sh
branchdock list --repo .
```

列表中的“类型”区分主工作区和关联工作区；“目录”和“分支”显示工作区位置及检出的分支；“比较目标”是领先/落后提交数的参照分支或提交；“未提交改动”显示有改动的文件数，“领先”和“落后”分别显示当前分支相对比较目标多出的提交数和缺少的提交数。

要通过源码中的额外工作区 CLI 移除关联工作区，可在 Branchdock 源码仓库目录运行 `go run ./cmd/branchdock worktree remove --root . --path ../worktrees/feature-search --yes`；也可在目标仓库目录启动 `branchdock serve --repo . --open`，找到对应工作区卡片，选择“移除工作区”并确认。该 CLI 要求显式提供 `--yes`；网页会再次询问确认。Branchdock 只移除工作区目录，不删除其分支；主工作区不能移除。若目标工作区有未提交改动或被 Git 忽略的本地内容，移除会被拒绝，并说明原因；请先提交、备份或移走这些内容再重试。

以下示例只在新建的临时 Git 仓库中操作。它会创建 `feature/demo` 工作区，列出工作区，移除工作区目录，并验证本地分支仍保留：

```sh
demo_dir="$(mktemp -d)"
trap 'rm -rf "$demo_dir"' EXIT
repo="$demo_dir/repo"
worktree="$demo_dir/worktrees/feature-demo"
mkdir -p "$demo_dir/worktrees"
git init -q -b main "$repo"
git -C "$repo" config user.name "Branchdock 演练"
git -C "$repo" config user.email "branchdock-demo@example.invalid"
printf '临时仓库初始版本\n' > "$repo/README.md"
git -C "$repo" add README.md
git -C "$repo" commit -qm "创建初始版本"

go run ./cmd/branchdock worktree create --root "$repo" --branch feature/demo --base main --path "$worktree"
go run ./cmd/branchdock worktree list --root "$repo"
go run ./cmd/branchdock worktree remove --root "$repo" --path "$worktree" --yes
test ! -e "$worktree"
git -C "$repo" show-ref --verify refs/heads/feature/demo
```

运行 `go run ./scripts/smoke_worktree_management.go` 可使用临时 Git 仓库实测真实 CLI 创建、查看脏状态、拒绝移除脏工作区并移除干净工作区的流程。

运行 `sh scripts/smoke_worktree_create.sh` 可在临时 Git 仓库中实测根 CLI `serve`（端口 `0` 自动分配）的正式网页 API：创建工作区、从工作台读取新记录并拒绝冲突；同时验证 CLI 从指定分支创建含空格路径的新工作区，以及原工作区的分支、`HEAD`、暂存、未暂存和未跟踪改动均保持不变。更完整的目标路径冲突保护检查可运行 `bash scripts/smoke_create_worktree.sh`；最近一次运行记录见[创建工作区冒烟日志](artifacts/create-worktree-smoke.log)。

### 重命名工作区分支

在网页管理台的工作区卡片上选择“重命名分支”，输入新名称后先查看影响说明，再确认操作。此操作只重命名该工作区当前检出的本地分支引用；工作区目录、当前提交和文件内容保持不变，其他工作区及远端分支引用不变。目标名称必须是有效且尚不存在的本地分支名；分离头指针没有可重命名的当前分支，已在其他工作区检出的目标分支也不能覆盖。

也可以通过 CLI 重命名指定工作区的当前分支：

```sh
branchdock branch-rename --path ../worktrees/feature/search --branch feature/new-name
branchdock branch-rename --path ../worktrees/feature/search --branch feature/new-name --yes
```

命令会先显示旧名称、新名称和影响，再请求交互确认；非交互环境需使用 `--yes` 跳过确认。`--yes` 不会绕过分支名称有效性、占用状态或 Git 安全检查。

### 清理已合并的本地分支

先用只读的 `list` 命令查看全部本地分支的合并状态、未推送提交和删除资格；它不会删除分支：

```sh
branchdock branch-cleanup list --repo . --target main
```

删除前可用 `preview` 预览全部分支或具体选择的分支；预览不会改动仓库状态。随后明确选择要删除的分支，交互模式会先列出所选分支状态，再请求确认；非交互环境需显式添加 `--yes`：

```sh
branchdock branch-cleanup delete --repo . --target main --branch feature/done
branchdock branch-cleanup delete --repo . --target main --branch feature/one --branch feature/two
branchdock branch-cleanup preview --repo . --target main --all
branchdock branch-cleanup preview --repo . --target main --branch feature/done --branch feature/one
# 交互确认；不可删除的分支会被跳过
branchdock branch-cleanup delete --repo . --target main --all
# 非交互批量删除；--yes 只跳过确认提示
branchdock branch-cleanup delete --repo . --target main --all --yes
```

删除前命令会列出所选分支的状态；输入 `y` 才会继续删除，其他输入会取消整次操作。`--yes` 明确确认所选分支，并仅跳过确认提示，不绕过任何安全检查。默认保护 `main`、`master`、`develop`；Git 已缓存的远端默认分支（例如 `origin/HEAD` 指向的本地分支）也会自动受保护。可用 `--protect release,stable` 增加受保护分支。

当前分支、任何工作区正在检出的分支、有未提交改动或未推送提交的分支，以及尚未合并到目标分支的分支都会被跳过；目标分支本身也不会删除。若分支配置了上游，未推送检查按该上游计算；若没有上游，则按所选目标分支计算。Branchdock 会在删除每个分支前重新检查状态和合并关系。

网页管理台可通过 `branchdock serve --repo . --open` 启动，在“清理已合并的本地分支”区域选择目标并刷新列表。点击单个分支的“删除此分支”按钮时，只确认该分支；批量删除前先勾选多个分支或全选可删除项，点击“预览所选分支”检查清单，再点击“确认删除所选分支”并确认。界面也提供跳过当前分支和受保护分支的选项；已在工作区检出的分支仍会被安全检查保留。

从源码目录运行下面的真实 Git 冒烟检查，可验证 CLI 与网页清单正确标记已合并、当前、默认和受保护分支，并确认只读预览不会改动仓库状态：

```sh
bash scripts/smoke_merged_branch_review.sh
```

`bash scripts/smoke_merged_branch_cleanup.sh` 会在临时仓库中实跑只读预览、验证 HEAD/引用/索引/工作区状态不变，并检查单项和批量删除结果；交互取消流程由 `bash scripts/smoke_prune_merged_branches.sh` 覆盖。

### 保存和应用改动

保存前先预览当前工作区。命令行的 `stash preview` 和网页管理台“Git 暂存架”中的“当前改动预览”都会列出已暂存、未暂存和未跟踪文件，并可查看文本差异；二进制文件只标明类型，不显示文本差异。预览不会保存或应用改动。网页中先选择“操作工作区”，需要时点击“刷新预览”。

```sh
branchdock stash preview --path ../worktrees/feature/search
branchdock stash save --path ../worktrees/feature/search --message "临时切换到线上问题"
branchdock stash list --repo . --diff
```

默认保存已跟踪文件的已暂存和未暂存改动；加上 `--include-untracked` 也会保存未跟踪文件，但不包含被 Git 忽略的文件。网页中填写暂存备注后点击“保存到暂存架”；要保存未跟踪文件，还需勾选“同时收纳未跟踪文件”。保存后可在“仓库中的暂存”查看条目和文件差异。

要应用**整条暂存**，使用列表中的引用。命令行调用 `git stash apply --index`，尝试同时恢复暂存区和工作区的改动；网页中选择目标工作区，再在对应条目点击“预览并恢复到所选工作区”。检查确认面板中刷新后的目标工作区改动预览，再点击“确认应用暂存”：

```sh
branchdock stash apply --repo . --ref 'stash@{0}' --path ../worktrees/feature/search
```

应用和另存都不会删除原 stash。新增或删除暂存后，编号可能变化。确认不再需要时，先用 `branchdock stash list --repo .` 重新核对编号，再单独执行 `branchdock stash drop --repo . --ref 'stash@{0}'`；网页也可在确认后点击对应条目的“删除暂存”。

### 导出选定工作区改动为补丁

要只导出工作区中选定文件的已暂存或未暂存改动，可先列出文件，再指定来源和一个或多个仓库内路径：

```sh
branchdock working-tree-patch list --root ../worktrees/feature/search
branchdock working-tree-patch export --root ../worktrees/feature/search --source staged --file 'src/login.go' --file '资料/登录 页面.txt' --output /tmp/login-staged.patch
branchdock working-tree-patch export --root ../worktrees/feature/search --source unstaged --file '资料/登录 页面.txt' --output /tmp/login-unstaged.patch
```

`staged` 表示暂存区相对当前提交的改动；`unstaged` 表示工作区相对暂存区的改动。重复使用 `--file` 可选择多个文件；路径按仓库内的完整路径匹配，包含空格或中文时请用引号括起。`--output` 指定补丁写入位置，必须是工作区之外尚不存在的文件路径；命令不会覆盖已有文件，也不会在源仓库内创建补丁文件。

也可以在网页管理台打开现有工作区的变更视图，选择“已暂存”或“未暂存”来源，勾选文件，预览后下载补丁。命令行和网页只导出所选来源中的所选文件；未跟踪文件不会进入补丁，列表或界面会提示这一点。补丁可包含二进制差异。导出只读取工作区状态和差异，不会暂存、应用补丁或改动源工作区。

从源码目录运行真实 Git 冒烟测试，可验证中文路径、暂存与未暂存二进制补丁在第二份同基线仓库中的检查和应用、未选内容排除，以及源仓库状态、索引和差异保持不变：

```sh
bash scripts/smoke_working_tree_patch_export.sh
```

### 导出工作区未提交净补丁

如果要把源工作区当前的全部未提交改动作为一个补丁交给另一份工作区，可运行：

```sh
branchdock working-tree-patch export-net --root /path/to/source-worktree --output /tmp/worktree-net.patch
```

导出的净补丁覆盖已跟踪文件的新增、修改、删除和二进制变化。暂存与未暂存改动会合并为相对源工作区当前 `HEAD` 的最终文件状态；补丁不能保留哪些改动原先已暂存、哪些尚未暂存的分层信息。未跟踪文件不包含在补丁中；如需导出新文件，请先用 Git 跟踪它（例如执行 `git add`）。

接收端必须有与源工作区相同的基准提交，也就是导出时源工作区的 `HEAD`。先分别核对两边的提交编号，确保完全一致；再把补丁文件传到接收端，检查补丁能否应用，然后实际应用并核对变更文件：

```sh
git -C /path/to/source-worktree rev-parse HEAD
git -C /path/to/target-worktree rev-parse HEAD

git -C /path/to/target-worktree apply --check --binary /tmp/worktree-net.patch
git -C /path/to/target-worktree apply --binary /tmp/worktree-net.patch
git -C /path/to/target-worktree status --short
git -C /path/to/target-worktree diff --stat
```

两个 `rev-parse HEAD` 命令必须输出相同的提交编号。`apply --check` 只做适用性检查，不会应用改动；确认检查通过后再运行实际的 `apply`。应用后可用 `status --short` 核对文件清单，并用 `diff --stat` 查看变化规模；必要时再逐个审阅文件差异。分享前也请检查补丁文件本身是否含有不应外传的源码、配置或其他敏感内容。

### 单文件另存：从多条暂存中找回指定版本

只需要一个文件时，无需应用整条暂存。用 `stash files` 按路径查找，用 `stash diff-file` 将选定版本与 `--repo` 指定的工作区比较，再用 `stash export-file` 写出副本。将副本放在工作区外，就能保留当前文件、暂存区和原 stash 不变。

**准备三条暂存。** 确认已安装 `branchdock`，在同一个终端依次运行以下示例。临时仓库和另存目录互为同级目录。

```sh
demo="$(mktemp -d)"
repo="$demo/repo"
out="$demo/另存"
git init -q -b main "$repo"
git -C "$repo" config user.name "Branchdock 演练"
git -C "$repo" config user.email "branchdock-demo@example.invalid"
mkdir "$repo/notes" "$out"
printf '原计划\n' > "$repo/notes/plan.txt"
printf '会议前\n' > "$repo/notes/会议 记录.txt"
git -C "$repo" add notes
git -C "$repo" commit -qm "创建初始版本"

printf '已确认的计划\n' > "$repo/notes/plan.txt"
git -C "$repo" add notes/plan.txt
printf '待讨论的补充\n' >> "$repo/notes/plan.txt"
git -C "$repo" stash push -m "计划的两个版本"

printf '会议结论\n' > "$repo/notes/会议 记录.txt"
printf '会后修订版\n' > "$repo/notes/plan.txt"
git -C "$repo" stash push -m "整理会议记录"

printf '尚未提交的草稿' > "$repo/notes/草稿.txt"
git -C "$repo" stash push -u -m "收起新草稿"
git -C "$repo" stash list
```

先记录当前提交、分支、工作区状态、索引条目和暂存列表，供另存后比较：

```sh
snapshot() {
  git -C "$repo" rev-parse HEAD
  git -C "$repo" status --porcelain=v1 --branch --untracked-files=all
  git -C "$repo" ls-files --stage
  git -C "$repo" stash list --format='%gd %H %gs'
}
snapshot > "$demo/before"
```

**查找并预览。** `--query` 填文件名或路径片段，`--file` 填匹配结果中的完整仓库相对路径。`--ref` 可用 `stash@{n}` 或仍在暂存列表中的完整提交编号。这里先记下最早一条暂存的编号，避免与另一条暂存里的同名文件混淆。`files` 和 `diff-file` 都可以追加 `--json` 输出结构化结果。

```sh
branchdock stash files --repo "$repo" --query 'notes/'
plan=$(git -C "$repo" rev-parse 'stash@{2}')
branchdock stash diff-file --repo "$repo" --ref "$plan" --file notes/plan.txt --version index
branchdock stash diff-file --repo "$repo" --ref "$plan" --file notes/plan.txt --version worktree
branchdock stash diff-file --repo "$repo" --ref 'stash@{1}' --file 'notes/会议 记录.txt' --version worktree
branchdock stash diff-file --repo "$repo" --ref 'stash@{0}' --file 'notes/草稿.txt' --version untracked
```

- `stash@{2}` 的 `notes/plan.txt` 有两个版本：`index` 是执行 `git add` 时的内容，只有“已确认的计划”；`worktree` 是保存暂存时的完整文件，还包含“待讨论的补充”。
- `stash@{1}` 的 `notes/plan.txt` 已是“会后修订版”。同条暂存还包含 `notes/会议 记录.txt`，路径中的空格需要用引号保护。
- `stash@{0}` 中的 `notes/草稿.txt` 是通过 `git stash push -u` 收纳的未跟踪文件，选 `untracked`。用 Branchdock 保存时，对应选项是 `stash save --include-untracked`。

**另存并核对。** `--out` 指定新文件的完整路径。`export-file` 写出选中版本的原始内容，不是差异文本；目标已存在时会拒绝覆盖，重试请换一个文件名。

```sh
branchdock stash export-file --repo "$repo" --ref "$plan" --file notes/plan.txt --version index --out "$out/计划-暂存区.txt"
branchdock stash export-file --repo "$repo" --ref "$plan" --file notes/plan.txt --version worktree --out "$out/计划-工作区.txt"
branchdock stash export-file --repo "$repo" --ref 'stash@{1}' --file 'notes/会议 记录.txt' --version worktree --out "$out/会议 记录.txt"
branchdock stash export-file --repo "$repo" --ref 'stash@{0}' --file 'notes/草稿.txt' --version untracked --out "$out/草稿.txt"
```

用 `cmp` 逐字节比较副本和 Git 中的文件内容。这里 `^2` 指向暂存区快照，`^3` 指向 `-u` 保存的未跟踪文件快照；工作区版本直接从暂存提交读取。四次 `cmp` 和最后的 `diff` 都应无输出且退出码为零，表示副本内容一致，仓库状态与操作前相同。

```sh
git -C "$repo" cat-file blob "${plan}^2:notes/plan.txt" | cmp - "$out/计划-暂存区.txt"
git -C "$repo" cat-file blob "${plan}:notes/plan.txt" | cmp - "$out/计划-工作区.txt"
git -C "$repo" cat-file blob 'stash@{1}:notes/会议 记录.txt' | cmp - "$out/会议 记录.txt"
git -C "$repo" cat-file blob 'stash@{0}^3:notes/草稿.txt' | cmp - "$out/草稿.txt"
snapshot > "$demo/after"
diff -u "$demo/before" "$demo/after"
```

**网页端另存。** 运行 `branchdock serve --repo "$repo" --open`，在要比较的工作区卡片上选择“查找暂存文件”。在工作区详情中输入 `plan.txt` 并点击“查找”，按备注找到“计划的两个版本”，切换暂存区和工作区版本，查看与当前文件的差异。选定版本后通过浏览器下载，保存到工作区外；无需在暂存列表中点击“预览并恢复到所选工作区”。

### 挑选其他分支的提交

在目标工作区查看本地分支及来源分支的近期提交，再指定提交编号应用：

```sh
branchdock pick branches --path ../worktrees/feature/search
branchdock pick commits --path ../worktrees/feature/search --branch feature/other
branchdock pick preview --path ../worktrees/feature/search --branch feature/other --commit 0123456789ab
branchdock pick apply --path ../worktrees/feature/search --branch feature/other --commit 0123456789ab
```

从 `pick commits` 的结果中复制完整或无歧义的缩写提交编号后，可先用 `pick preview` 检查再应用。预览会显示来源分支、提交编号、说明、作者、时间、变更文件及统一 diff。提交必须属于指定的本地来源分支；预览只读，不会切换分支、修改工作区或索引，也不会开始 `cherry-pick`。

**网页操作。** 运行 `branchdock serve --repo . --open`，在目标工作区卡片中选择“挑选提交”，选择来源分支，再对目标提交点击“查看提交差异并确认”。差异预览会同时列出来源分支和目标工作区分支；只有点击“应用此提交”并确认后才会执行真实的 `cherry-pick`。操作完成后页面会刷新提交记录和工作区状态。

目标工作区必须没有未提交的已跟踪或未跟踪文件；若有，命令会拒绝开始挑选。若存在其他未完成的 Git 操作（不是 `cherry-pick`），请先在 Git 中完成或放弃该操作，再挑选提交。挑选未完成时，可在网页处理，或在命令行查看状态、解决并继续，或备份所需编辑后放弃：

```sh
branchdock pick status --path ../worktrees/feature/search
branchdock pick continue --path ../worktrees/feature/search
branchdock pick abort --path ../worktrees/feature/search
```

若 `pick status` 显示 `cherry-pick` 尚未结束、但没有未合并文件，先运行 `git status` 检查索引和工作区；确认挑选结果完整后再继续，否则先备份需保留的编辑再放弃。

可用 `bash scripts/smoke_cherry_pick_preview.sh` 在临时真实 Git 仓库中验证只读预览、网页确认、冲突提示及放弃后的状态恢复；网页步骤会保存截图到 `artifacts/cherry-pick-preview/`。脚本需要 Python Playwright 和已安装的 Chromium。

### 查看提交去向

要确认一条提交已进入哪些分支或标签，使用 `branchdock commit-locations --repo . --commit <完整或无歧义缩写hash> [--json]`。`--commit` 接受完整提交编号或无歧义的十六进制缩写，不接受分支名；`--json` 输出便于脚本处理的 JSON。在源码目录中可直接复制以下命令，查询当前提交：

```sh
go build -o branchdock .
commit="$(git rev-parse HEAD)"
./branchdock commit-locations --repo . --commit "$commit"
./branchdock commit-locations --repo . --commit "$commit" --json
```

结果分为三类：

- **本地分支**：列出包含该提交的本地分支；若分支已在工作区检出，同时显示其工作区目录。
- **已缓存远端分支**：仅检查本地保存的远端跟踪引用，不会执行 `fetch` 或联网，因此不代表远端服务器的实时状态。
- **标签**：列出指向该提交或其后代提交的标签，即标签对应的历史中包含该提交。

“包含”依据 Git 提交祖先关系判断：只有该提交本身或其后代引用才会出现在结果中，未包含它的分支不会列出。`cherry-pick` 生成的不同提交，即使改动相同，也不因此视为包含原提交；需要比较改动内容时，请使用下文的“补丁等价比较”。查询不会切换分支，也不会修改仓库。没有匹配引用时会给出中文空结果提示；提交编号无效、有歧义或对象不是提交时会给出中文错误说明。

**网页入口。** 运行 `branchdock serve --repo . --open`，在工作区卡片上选择“提交去向”，输入完整或无歧义的缩写提交编号并点击“查询去向”。也可从工作区卡片进入“挑选提交”，选择“来源分支”，在目标提交卡片上点击“查看提交去向”；“找回提交”的提交预览也提供相同入口。网页同样按本地分支、仅本地缓存的远端跟踪分支和标签分组显示结果，不会切换分支或修改仓库。

### 比较补丁等价性

例如，修复先提交到了发布分支 `release/1.8`，之后需要检查是否应回迁到 `main`。在网页管理台中，从工作区卡片打开“补丁等价比较”，选择源分支 `release/1.8` 和目标分支 `main`。比较方向是“源 → 目标”：Branchdock 检查源分支上的提交在目标分支中是否已有等价补丁。

CLI 可在仓库目录中运行以下完整命令：

```sh
branchdock patch-equivalence --repo . --source release/1.8 --target main
```

结果按以下状态解读：

- **待应用**：源分支上的补丁在目标分支中未发现等价补丁，可据此审阅是否需要回迁。
- **已有等价补丁**：目标分支中已找到等价改动，即使对应提交编号或提交说明不同，也可能是此前回迁或独立实现的结果。这表示补丁内容相当，不表示源提交已进入目标分支的提交历史。
- **不确定**：合并提交包含多个父提交，单靠补丁等价比较无法可靠判断其改动归属，需结合提交和差异人工检查。

补丁等价比较是只读检查，不会执行 `cherry-pick`、切换分支、修改工作区或推送到远端。补丁等价也不等同于提交历史合并，是否需要回迁仍应根据比较结果和项目流程判断。

### 比较两个分支并导出差异

`branch-diff` 支持两种比较模式。`--repo` 指定仓库；`--base` 和 `--target` 只接受本地分支名（也可使用 `--compare` 作为 `--target` 的兼容别名），执行相对共同基点的三点比较：报告双方相对共同基点的提交范围，比较共同基点到目标分支的文件差异，并预览将目标合入基准时的潜在冲突。它不是工作区差异，也不是只列 `base..target` 中的提交；两分支没有共同基点时会报错。方向是“基准 ← 目标”，比较不会切换分支。

本地分支比较会分别列出基准侧和目标侧独有提交，并按目标分支相对共同基点的最终文件状态显示新增、修改和删除项及行数统计；文件状态是分支端点的净变化，不是逐条提交的文件清单。CLI、网页管理台和 Markdown 报告使用相同的比较结果。

标签、提交 SHA 和其他 Git 可解析为提交的表达式（例如 `feature~2`）应使用成对的 `--base-ref` 和 `--target-ref`，进行精确端点比较：比较基准提交快照与目标提交快照之间的文件差异，不计算共同基点、不列独有提交，也不执行合并冲突预览。两组参数模式互斥，精确比较必须同时提供两个 `*-ref` 参数：

```sh
branchdock branch-diff --repo . --base-ref v1.8.0 --target-ref 'feature~2' --format markdown --output release-to-feature.md
```

下面的冷启动示例需要 Git 2.41 或更高版本（`merge-tree --write-tree` 自 Git 2.38 起支持，`--attr-source` 自 Git 2.41 起支持）以及 Go 1.22 或更高版本。先按上文安装 `branchdock`，再在任意目录运行；如果要从源码验证，可将示例中的 `branchdock` 替换为源码目录中的额外入口 `go run ./cmd/branchdock`，但它不是安装后 CLI 的默认入口。所有演练提交均写入独立临时仓库，源码仓库的分支不受影响：

```sh
export TMPDIR="${TMPDIR:-$(mktemp -d)}"
mkdir -p "$TMPDIR"
TMP_REPO="$(mktemp -d "$TMPDIR/branchdock-demo.XXXXXX")"
git -C "$TMP_REPO" init -q -b main
git -C "$TMP_REPO" config user.name "Branchdock Demo"
git -C "$TMP_REPO" config user.email "demo@example.invalid"
git -C "$TMP_REPO" config commit.gpgsign false
printf 'baseline\n' > "$TMP_REPO/notes.txt"
git -C "$TMP_REPO" add notes.txt
git -C "$TMP_REPO" commit -q -m "创建共同基线"
git -C "$TMP_REPO" switch -q -c feature
printf 'feature change\n' > "$TMP_REPO/notes.txt"
printf 'new file\n' > "$TMP_REPO/added.txt"
git -C "$TMP_REPO" add notes.txt added.txt
git -C "$TMP_REPO" commit -q -m "更新功能分支"
git -C "$TMP_REPO" switch -q main
printf 'main-only change\n' > "$TMP_REPO/main-only.txt"
git -C "$TMP_REPO" add main-only.txt
git -C "$TMP_REPO" commit -q -m "更新基准分支"

branchdock branch-diff --repo "$TMP_REPO" --base main --target feature --format markdown --output "$TMPDIR/branch-diff.md"
branchdock branch-diff --repo "$TMP_REPO" --base main --target feature --type code
```

Markdown 报告保存在 `$TMPDIR/branch-diff.md`。省略 `--output` 时，`--format markdown` 将报告写到终端；不指定格式时默认显示比较摘要。精确端点模式也可将提交 SHA 作为固定快照比较：

```sh
BASE_COMMIT="$(git -C "$TMP_REPO" rev-parse main^{commit})"
TARGET_COMMIT="$(git -C "$TMP_REPO" rev-parse feature^{commit})"
branchdock branch-diff --repo "$TMP_REPO" --base-ref "$BASE_COMMIT" --target-ref "$TARGET_COMMIT" --format markdown --output "$TMPDIR/commit-snapshots.md"
```

还可在同一终端预览指定文件并导出完整 Git 补丁：

```sh
branchdock branch-diff --repo "$TMP_REPO" --base main --target feature --file notes.txt
branchdock branch-diff --repo "$TMP_REPO" --base main --target feature --patch "$TMPDIR/branch-diff.patch"
```

`--type` 可按 `code`（代码）、`config`（配置）、`docs`（文档）或 `other`（其他）筛选文件清单，也接受对应中文值；省略或指定 `--type all` 可显示全部文件。筛选仅改变终端清单或 Markdown 报告中的文件列表和逐文件差异，摘要仍统计完整比较范围；网页分支审阅和提交范围入口也可用“清除筛选”恢复全部文件。`--file` 可重复指定；对于重命名文件，使用文件清单中显示的新路径。`--patch` 始终导出完整补丁，不受类型筛选影响。`--root` 是 `--repo` 的兼容别名，`--compare` 是 `--target` 的兼容别名；`--report FILE` 仍可导出 Markdown。不要同时使用 `--report` 和 `--output`。比较实际仓库时，将 `$TMP_REPO` 换为仓库路径；分支模式使用本地分支名，精确模式使用能解析为提交的 ref。

Markdown 报告适合存档或贴入代码审查。两种模式都会列出比较方向、比较方式、端点范围、总体及逐文件统计；只有分支模式会报告共同基线、两侧提交范围和提交列表，并包含合并冲突预览结果。补丁可交给 `git apply` 等 Git 工具使用。重命名会列出新路径和原路径，补丁保留 Git 重命名信息。二进制文件会列入清单并标记为二进制；无法计算文本行数时新增/删除行显示为 `0`，这不代表文件未变化，完整补丁仍可包含 Git 二进制补丁。若希望检查文本改动，可使用 CLI 的 `--file` 或在网页比较结果中展开对应文件的统一差异。

若比较结果没有文件差异，CLI 会明确提示没有文件差异，Markdown 报告会显示“无文件差异”和“无补丁内容”，导出的补丁文件为空。分支模式下，文件差异为空不一定代表两侧没有独有提交：空提交或提交后的树内容相同仍可能出现在提交列表中；精确端点模式不生成提交列表。

比较只读取两个已提交端点的 Git 对象，不会把当前工作区的暂存改动、未暂存改动、未跟踪文件或忽略文件纳入报告；工作区即使处于脏状态也不会因此被切换、覆盖或清理。比较前后的 `git status`、当前 `HEAD`、索引和文件内容保持不变。Git 的合并预览可能在本地对象库写入计算用对象，但不会应用合并结果。

已安装 CLI 可启动完整网页管理台：

```sh
branchdock serve --repo "$TMP_REPO" --open
```

也可将 `--repo "$TMP_REPO"` 换为实际仓库路径，例如 `--repo .`。打开命令启动的网页管理台，在“分支差异与补丁”区域输入基准和目标端点，再点击“比较分支”。输入两个本地分支时，结果展示双方独有提交、共同基线、文件与行数统计及合并冲突预览；输入标签或指定提交端点时，执行精确端点比较，只展示文件差异和统计。也可直接填写 `base..target` 精确范围。展开文件可查看统一差异，也可下载 Git 补丁和 Markdown 报告。网页比较只读取已提交内容，不包含当前工作区的暂存、未暂存或未跟踪改动，也不会改变工作区状态。若在源码目录测试额外入口，也可运行 `go run ./cmd/branchdock web --root "$TMP_REPO"`；安装后使用 `branchdock serve` 作为网页管理台入口。

`GET /api/worktrees/branch-diff?path=...&base=...&target=...` 返回 JSON 比较结果（含补丁内容），对应的 `/patch` 和 `/markdown` 路径分别下载 Git 补丁和 Markdown 报告。API 若将 `base`、`target` 解析为本地分支，则执行相对共同基点比较；否则尝试将二者作为精确提交端点解析。需要明确比较快照时，可改用 `?path=...&range=BASE..TARGET`；`range` 必须是两个提交端点之间的双点范围，不能与 `base`/`target` 同时使用，也不支持三点语法。比较不会切换分支或改写引用、索引和工作区；分支模式的 Git `merge-tree` 冲突预览可能在本地对象库中写入预览对象，但不会应用合并结果。精确端点模式不执行冲突预览。分支模式需要 Git 2.41 或更高版本；若 Git 不识别 `merge-tree --write-tree` 或 `--attr-source`，请升级 Git 后重试；错误时不会导出不完整的比较结果。

遇到错误可按以下步骤恢复：

- **端点不存在、无法解析或不是提交**：运行 `git -C "$TMP_REPO" rev-parse --verify 'main^{commit}'` 检查端点能否解析为提交，并核对仓库路径。CLI 精确模式的端点使用 `--base-ref` 和 `--target-ref`；API 显式范围使用 `BASE..TARGET`。网页端点输入可以填写分支、标签或提交表达式。
- **本地分支不存在或没有共同基线**：确认 `--base`、`--target` 指向本地分支，并运行 `git -C "$TMP_REPO" merge-base main feature` 核对共同祖先。改选具有共同历史的分支；若仓库是浅克隆，先按项目流程补齐所需历史再重试。精确端点模式不要求共同基线；不要仅为生成报告强制合并无关历史。
- **没有文件差异或补丁为空**：确认基准、目标端点和比较方向；空补丁没有可应用的文件改动。分支模式的提交列表仍可能包含空提交或树内容相同的提交，精确端点模式则不会列提交。

应用补丁前，在要接收改动的工作区确认当前内容对应指定的基准分支或基准提交，并检查 `git status`；工作区有未提交改动时，先按项目流程保存或清理。建议先检查补丁是否适用于当前内容，再应用；以下操作会修改演练仓库的工作区，而不是执行分支合并：

```sh
git -C "$TMP_REPO" apply --check --binary "$TMPDIR/branch-diff.patch"
git -C "$TMP_REPO" apply --binary "$TMPDIR/branch-diff.patch"
```

`--check` 或应用失败时，不要假设 Git 已自动回滚；检查 `git status`，再结合合并预览和差异人工处理。若 `branch-diff` 报告潜在冲突，应先审阅冲突，不要把导出的补丁当作无冲突合并。导出补丁本身不会自行应用补丁。

### 查看文件历史

冷机器需要安装 Git 和 Go 1.22 或更高版本；Git 用于读取本地仓库，Go 用于安装 Branchdock。先确认 `git --version` 和 `go version` 可用，再安装 CLI：

```sh
go install github.com/zhyzx35607/branchdock@latest
export PATH="$(go env GOPATH)/bin:$PATH"
```

`file-history` 可列出文件的提交记录，也可查看指定提交对该文件的差异。路径相对于仓库根目录，历史只包含已提交的内容。下面的命令会创建一个临时 Git 仓库、提交两版文件，再查询历史和最新一次改动：

```sh
demo_repo="$(mktemp -d)"
git -C "$demo_repo" init -q
git -C "$demo_repo" config user.name "示例用户"
git -C "$demo_repo" config user.email "demo@example.invalid"
printf '第一版\n' > "$demo_repo/notes.txt"
git -C "$demo_repo" add notes.txt
git -C "$demo_repo" commit -q -m "添加示例文件"
first_commit="$(git -C "$demo_repo" rev-parse HEAD)"
printf '第二版\n' > "$demo_repo/notes.txt"
git -C "$demo_repo" add notes.txt
git -C "$demo_repo" commit -q -m "更新示例文件"

branchdock file-history --root "$demo_repo" --file notes.txt
commit="$(git -C "$demo_repo" rev-parse HEAD)"
branchdock file-history --root "$demo_repo" --file notes.txt --commit "$commit"
```

要另存历史版本，可用历史条目中的提交编号和该条目在该提交中的路径。文件曾重命名时，不要直接使用当前路径；应以所选历史条目显示的路径为准。以下命令把第一版写入新建的临时目录，不会覆盖已有目标，也不会改动仓库工作区：

```sh
historical_path='notes.txt'
export_dir="$(mktemp -d "${demo_repo%/*}/branchdock-file-history-export.XXXXXX")"
branchdock file-history --root "$demo_repo" \
  --file "$historical_path" --commit "$first_commit" \
  --out "$export_dir/notes-old.txt"
cat "$export_dir/notes-old.txt"
```

查询历史的完整语法是 `branchdock file-history --root DIR --file PATH [--commit HASH] [--json] [--out DEST]`；添加 `--json` 可输出 JSON，添加 `--out DEST` 可将指定提交中的文件另存到新文件。网页中也可查看文件历史：启动 `branchdock serve --repo "$demo_repo" --open`，在页面选择工作区、输入 `notes.txt` 并查看提交记录，点击记录可查看该次差异。按 `Ctrl+C` 可停止网页服务。

### 预览分支合并

在网页管理台的工作区卡片中选择“分支比较”，在“合并预览”区域选择来源和目标本地分支并开始预览，即可查看来源分支合入目标分支后的文件清单和冲突内容。方向是“来源 → 目标”。预览需要 Git 2.38 或更高版本；版本不足时，请通过系统软件源或 Git 官方发行渠道安装或升级 Git，并用 `git --version` 确认当前命令使用了新版本。程序不会在版本不足时退化为实际合并；若两端提交没有共同祖先，也无法生成预览。下面的 CLI 演练可从 Branchdock 源码仓库根目录复制运行，需要 Git 2.38 或更高版本及 Go 1.22 或更高版本；它会在临时目录中创建仓库、生成一个可快进的提交并预览结果。可通过 `TMPDIR` 指定其他已存在且可写的临时目录：

```sh
temporary_root="${TMPDIR:-/tmp}"
demo_dir="$(mktemp -d "${temporary_root%/}/branchdock-merge-preview.XXXXXX")"
trap 'rm -rf "$demo_dir"' EXIT
git -C "$demo_dir" init -q -b main
git -C "$demo_dir" config user.name "Branchdock 演练"
git -C "$demo_dir" config user.email "branchdock-demo@example.invalid"
printf '初始版本\n' > "$demo_dir/说明.txt"
git -C "$demo_dir" add 说明.txt
git -C "$demo_dir" commit -q -m "演练：建立基线"
git -C "$demo_dir" switch -q -c feature/demo
printf '来源分支改动\n' > "$demo_dir/新内容.txt"
git -C "$demo_dir" add 新内容.txt
git -C "$demo_dir" commit -q -m "演练：添加新内容"
go run . merge-preview --repo "$demo_dir" --source feature/demo --target main
```

结果会区分“可快进”“无需合并”“可自动合并”和“存在冲突”，并列出受影响文件与冲突路径。网页可展开冲突详情查看双方内容。此命令生成合并预览，不会执行实际合并或切换分支；Git 可能在本地对象库写入计算用对象，但不会改动 HEAD、分支引用、索引或工作区文件。确认结果后，仍需按项目流程另行执行合并。

运行 `python3 scripts/smoke_branch_merge_preview.py` 可在隔离的临时 Git 仓库中构建并调用真实 CLI，验证可自动合并、存在冲突及工作区已有暂存、未暂存和未跟踪改动时的只读行为，并保存 CLI 输出。运行 `bash scripts/smoke_merge_preview.sh` 可再启动网页管理台，以真实浏览器检查自动合并与冲突详情并保存截图；该检查需要 Python 3、Playwright Python 包及可用的 Chromium 浏览器。两项脚本都会将临时仓库放在 `TMPDIR` 指定的目录中。

自动合并预览展示方向、状态和受影响文件：

![自动合并预览](artifacts/merge-preview-auto.png)

冲突预览展开后展示目标分支、来源分支和共同基线内容：

![冲突详情预览](artifacts/merge-preview-conflict.png)

### 搜索多个工作区

搜索命令位于额外入口 `cmd/branchdock`，与上文的 `branchdock` 主命令分开。可列出仓库工作区并搜索 Git 已跟踪文件；`--workspace` 可重复指定搜索范围，`--context` 设置命中前后显示的行数：

```sh
go run ./cmd/branchdock workspaces --root .
go run ./cmd/branchdock workspace-search --root . --context 2 "配置加载"
go run ./cmd/branchdock workspace-search \
  --root . \
  --workspace . \
  --workspace ../worktrees/feature/search \
  --context 3 "配置加载"
go run ./cmd/branchdock web --root .
```

`workspace-search` 使用字面文本搜索 Git 已跟踪的非二进制文件，上下文行数可设为 0 到 20。运行 `web` 后打开命令输出中的本机地址，即可在独立搜索页面中选择一个或多个工作区；不选择时会搜索全部工作区。网页搜索与命令行搜索使用相同的工作区范围和上下文限制。

该额外入口也提供分支清理命令，分支选择参数和安全检查与上文相同；此外，它支持只读 `preview`，并在交互删除时对每个可删除分支分别确认。输入非 `y` 只跳过该分支；`--yes` 跳过所有逐项确认。已安装的 `branchdock` 则只提供 `list` 和 `delete`，并对整组选中分支请求一次确认：

```sh
go run ./cmd/branchdock branch-cleanup list --repo . --target main
go run ./cmd/branchdock branch-cleanup preview --repo . --target main --all
go run ./cmd/branchdock branch-cleanup delete --repo . --target main --all
```

## 数据保护范围

- Branchdock 在本机选定的 Git 仓库和工作区中运行，不会把仓库文件上传到 Branchdock 云服务。创建工作区由 `git worktree` 完成，不会把其他工作区里未提交的改动自动复制过去。
- `stash save` 将 Git 可记录的已跟踪文件改动（包括已暂存与未暂存状态）存入仓库的 stash；只有显式传入 `--include-untracked` 才会纳入未跟踪文件。被忽略的文件、仓库外文件、编辑器状态和其他 Git 不跟踪的本地状态不在其保护范围内。这是 Git stash，不是整个目录的逐字节备份。
- `stash apply` 成功或发生冲突后都保留原 stash，但 Git 可能已经在目标工作区应用了部分内容。出错不代表目标工作区未变化；Branchdock 不会替你清理冲突或自动回滚。遇到错误应先检查目标工作区的 `git status`，不要立即重试。
- `pick apply` 在目标工作区有未提交改动时会拒绝启动；Git 忽略的文件不属于该检查范围。工作区清理功能也不是备份工具：移除前应自行确认重要文件已有副本。Branchdock 会检查未提交改动和被忽略的本地内容，并且不会移除主工作区或删除分支。
- 只读的工作区列表、改动预览和挑选状态查询不会刷新 Git 索引；主工作区与关联工作区的索引内容及修改时间均保持不变。`pick status` 只查询状态，`pick continue` 和 `pick abort` 则会执行相应的 Git 操作，不属于只读查询。
- Git 命令可能受钩子、过滤器、配置、权限或外部进程影响。发生异常时，最终文件、索引、分支和操作状态以实际 Git 状态为准；Branchdock 不承诺对任意 Git 失败提供事务式回滚。

## 冲突与恢复指南

### 工作区有未提交改动

先查看目标工作区状态：

```sh
git -C ../worktrees/feature/search status --short --untracked-files=all
```

`pick apply` 要求工作区干净。请先提交改动，或用 `branchdock stash preview` 确认内容后保存；若还需保存未跟踪文件，使用 `--include-untracked`。被忽略的文件不会进入 Branchdock stash；需要时请另行备份。保存命令报错时，先检查 `git status` 和 `git stash list --stat`，确认当前文件与 stash 内容后再决定是否重试，避免重复保存。

### 撤销单个提交

先预览指定提交的反向差异，再确认应用：

```sh
branchdock revert preview --path ../worktrees/feature/search --commit <提交编号>
branchdock revert apply --path ../worktrees/feature/search --commit <提交编号> --yes
```

`revert` 会新增一个提交，用反向改动抵消目标提交，不会移动已有提交或改写分支历史；对已共享的分支，通常应优先使用它。`reset` 则移动当前分支指针到另一个提交，可能让后续提交离开分支历史；`reset --hard` 还会覆盖索引和工作区文件，可能丢失未提交改动。两者用途不同，不要把 `reset --hard` 当作撤销共享提交的替代方案。

成功后会生成标题为 `撤销提交：<目标提交短编号>` 的新提交。预览只读取提交差异，不会修改工作区；CLI 的 `apply` 需要交互确认，或显式传入 `--yes`。

运行 `branchdock serve --repo . --open` 打开网页管理台，在“文件历史”选择目标工作区、输入仓库相对文件路径并点击“查看历史”。选择提交记录后点击“预览撤销此提交”，核对目标分支、提交信息和整个提交的反向差异，再点击“确认撤销此提交”并确认弹窗。

合并提交会被拒绝。开始撤销时，目标工作区必须没有未提交的已跟踪或未跟踪文件，且没有未完成的 Git 操作。若已有操作，请先继续或放弃该操作，再开始新的撤销。

若撤销遇到冲突，先检查状态并查看 Git 报告的冲突文件：

```sh
branchdock revert status --path ../worktrees/feature/search
git -C ../worktrees/feature/search status
```

手动编辑冲突文件、移除冲突标记并确认保留内容，然后暂存解决结果并继续：

```sh
git -C ../worktrees/feature/search add path/to/resolved-file
branchdock revert continue --path ../worktrees/feature/search
```

若要放弃，先将仍需保留的冲突解决编辑复制或备份到工作区外，再运行 `branchdock revert abort --path ../worktrees/feature/search`，并用 `git status` 核对结果。放弃会调用 Git 的 `revert --abort`，可能丢弃本次撤销及冲突解决时对相关文件所作的编辑；若检测到撤销之外的暂存改动，Branchdock 会拒绝放弃以避免覆盖。未确认备份前不要运行 `git reset --hard`。

### Cherry-pick 冲突

冲突是真实的 Git `cherry-pick` 未完成状态，不是预览结果。Git 可能已经应用可自动合并的部分；冲突文件会保留未合并索引项，Branchdock 不会替你选择冲突内容。先检查状态：

```sh
branchdock pick status --path ../worktrees/feature/search
git -C ../worktrees/feature/search status
```

手动编辑冲突文件并检查结果，然后逐个暂存解决后的文件，再继续：

```sh
git -C ../worktrees/feature/search add path/to/resolved-file
branchdock pick continue --path ../worktrees/feature/search
```

若决定放弃，先把需要保留的冲突解决内容复制或备份到别处，再运行：

```sh
branchdock pick abort --path ../worktrees/feature/search
git -C ../worktrees/feature/search status
```

放弃操作会调用 Git 的 `cherry-pick --abort`，由 Git 根据操作记录退回挑选前的提交和工作区状态；它不是 Branchdock 保存的字节级备份。放弃会丢弃本次挑选及冲突解决过程中对相关文件所作的编辑。Branchdock 检测到挑选提交以外的已暂存改动时会拒绝放弃，以免覆盖这些改动；遇到拒绝或 Git 报错时，先检查 `git status` 并备份仍需保留的内容，再自行决定如何完成或放弃 Git 操作。不要在未确认数据可丢弃前运行 `git reset --hard`。

### 应用 stash 时冲突

应用 stash 不会启动 cherry-pick，因此不能用 `branchdock pick continue` 或 `branchdock pick abort` 处理。原 stash 仍保留；目标工作区可能已部分改动并包含冲突。网页会显示冲突文件，但解决过程需在目标工作区的终端中手动完成：检查状态，编辑文件解决冲突，再暂存解决后的文件并复查。

```sh
git -C ../worktrees/feature/search status
git -C ../worktrees/feature/search add path/to/resolved-file
git -C ../worktrees/feature/search diff --cached
git -C ../worktrees/feature/search status
```

在运行 `git add` 前，先手动编辑冲突文件，删除冲突标记并保留需要的内容。

Branchdock 没有 stash apply 的自动继续或撤销命令。若要放弃这次应用，请先备份希望保留的编辑，再根据实际状态手动恢复目标工作区；不存在适用于所有冲突现场的安全一键回滚。遇到应用错误时也应先检查状态，不要立即重试。

### 误执行 reset 后找回提交

下面在一个全新的临时仓库中演练：先提交重要改动，再用 `git reset --hard` 模拟误操作。**仅在这个临时仓库中运行演练里的重置命令**；真实仓库中的 `reset --hard` 可能丢弃未提交的文件改动。演练开始前请按上文安装 Branchdock，并确保 `branchdock` 命令可运行。

```sh
demo_dir="$(mktemp -d)"
git -C "$demo_dir" init -b main
git -C "$demo_dir" config user.name "Branchdock 演练"
git -C "$demo_dir" config user.email "branchdock-demo@example.invalid"
printf '初始版本\n' > "$demo_dir/notes.txt"
git -C "$demo_dir" add notes.txt
git -C "$demo_dir" commit -m "创建初始版本"
printf '重要内容：误删前的新版本\n' > "$demo_dir/notes.txt"
git -C "$demo_dir" add notes.txt
git -C "$demo_dir" commit -m "加入重要改动"
recover_commit="$(git -C "$demo_dir" rev-parse HEAD)"
git -C "$demo_dir" reset --hard HEAD~1
```

现在 `main` 已退回前一个提交；`recover_commit` 保存了被移出分支历史的提交编号，便于重复执行以下步骤。先列出可找回的候选，再预览提交说明和文件差异，确认选中的是重要改动后创建找回分支：

```sh
branchdock recover list --path "$demo_dir"
branchdock recover preview --path "$demo_dir" --commit "$recover_commit"
branchdock recover create --path "$demo_dir" --commit "$recover_commit" --branch recover/important-change --yes
```

`--yes` 只跳过创建前的确认提示；检查预览后，也可省略它并在提示时确认。创建成功后，找回提交由新分支 `recover/important-change` 引用。该操作**不会切换当前分支或工作区，也不会覆盖已有分支**；若指定分支名已经存在，命令会拒绝创建，而不是移动或强制覆盖该分支。可用以下命令验证当前仍在 `main`，而新分支保留了找回的提交：

```sh
git -C "$demo_dir" branch --show-current
git -C "$demo_dir" show --stat --oneline recover/important-change
git -C "$demo_dir" status --short
```

`reset` 会把旧 `HEAD` 记入本地 reflog；提交因此可能暂时不再由分支或标签引用。`recover list` 依靠本地 reflog 记录发现提交，`preview` 和 `create` 则要求提交对象仍存在。reflog 是本地记录，不是远端备份，也不是永久保存：Git 默认一般将普通 reflog 条目保留 90 天，将不再从当前分支尖端可达的条目保留 30 天；此外，默认的松散对象裁剪宽限期通常为两周。这些期限彼此不同，配置或显式清理命令都可能改变实际保留时间。reflog 条目过期后，即使对象暂时还没有被裁剪，`recover list` 也可能无法再发现它；当对象不再被引用并被 Git 垃圾回收清除后，Branchdock 无法重建它。发生误操作后应尽快检查并创建找回分支，避免运行清理或强制裁剪操作。创建的分支会重新引用该提交，避免它继续作为无引用对象被回收。

### 误删本地分支后找回提交

下面在一个全新的临时仓库中演练：在功能分支提交独有文件，切回 `main` 后删除该分支，再从仍可发现的提交创建一个新的找回分支。示例中的 `git branch -D` 会强制删除未合并分支；**只在这个临时仓库中运行删除命令**，不要将它用于真实仓库。演练开始前请按上文安装 Branchdock，并确保 `branchdock` 命令可运行。

```sh
demo_dir="$(mktemp -d)"
git -C "$demo_dir" init -b main
git -C "$demo_dir" config user.name "Branchdock 演练"
git -C "$demo_dir" config user.email "branchdock-demo@example.invalid"
printf '初始版本\n' > "$demo_dir/notes.txt"
git -C "$demo_dir" add notes.txt
git -C "$demo_dir" commit -m "创建初始版本"
git -C "$demo_dir" checkout -b feature/important-change
printf '功能分支中的重要内容\n' > "$demo_dir/important.txt"
git -C "$demo_dir" add important.txt
git -C "$demo_dir" commit -m "加入重要内容"
recover_commit="$(git -C "$demo_dir" rev-parse HEAD)"
git -C "$demo_dir" checkout main
git -C "$demo_dir" branch -D feature/important-change
```

记录的提交编号不依赖已删除的分支名。先列出本地 reflog 中仍可发现的候选，再通过提交编号预览差异；确认无误后，创建一个新的分支名来保存提交：

```sh
branchdock recover list --path "$demo_dir"
branchdock recover preview --path "$demo_dir" --commit "$recover_commit"
branchdock recover create --path "$demo_dir" --commit "$recover_commit" --branch recover/important-change --yes
git -C "$demo_dir" branch --show-current
git -C "$demo_dir" show --stat --oneline recover/important-change
```

恢复会创建指向该提交的新本地分支，不会重建原分支的名称或配置，也不会切换当前分支、改动索引或工作区；若新分支名已存在，命令会拒绝覆盖。列表中的 reflog selector 只表示 Git 记录所在的位置（例如 `HEAD`），**不能证明提交原先属于哪个分支**；请结合提交说明、时间和预览差异确认目标。该功能只能发现本地仍留有 reflog 线索且提交对象仍存在的内容，不能恢复已过期或已被 Git 清除的对象，也不能找回未提交文件。reflog 与对象的保留限制同样适用于误删分支场景。

要在隔离的临时仓库中运行删分支恢复 CLI 冒烟演练，可从源码目录执行：

```sh
bash scripts/smoke_deleted_branch_recovery.sh
```

此功能只找回仍存在于本地对象库中的**已提交内容**，不能恢复未提交的编辑、未跟踪文件、被忽略文件、已从对象库清除的提交，也不是备份或回滚工具。真实仓库中操作前请先预览候选和差异；若目标分支名已占用，请选择另一个新名称，不要强制覆盖。

## 开发与测试

查看源码中额外 CLI 的完整命令列表：

```sh
go run ./cmd/branchdock --help
```

运行 Go 测试、静态检查和构建：

```sh
go test ./...
go vet ./...
go build ./...
```

CI 还会检查 Go 格式，并单独重跑 Git 工作区端到端测试。运行冒烟检查前，请确认本机已安装 Git、Go 及相应脚本所需的 Python 和浏览器依赖。

本地可用 `gofmt -l .` 列出未格式化的 Go 文件；CI 使用 `test -z "$(gofmt -l .)"`，要求该命令无输出。工作区列表的 CLI 冒烟验证会构建真实程序，在临时 Git 仓库中检查主/当前工作区标记、分支、未提交状态和路径：

```sh
export TMPDIR="${TMPDIR:-$(mktemp -d)}"
mkdir -p "$TMPDIR"
bash scripts/smoke_worktree_list.sh
```

脚本会清理自己创建的临时仓库和二进制；运行前可将 `TMPDIR` 指向可写的临时目录。

### 其他冒烟检查

此前 CI 失败运行的首个有效异常是 `go vet ./...` 报 `main.go:28:2: no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files`。失败提交 `440d1ac517f574c4839c8019fc2c9738e57fa198` 的 Git 树缺少 `internal/stash_files`。恢复该本地包及其测试后，同一 `go vet ./...` 已为 0。

正式分支审阅入口可在源码目录运行：

```sh
go run ./scripts/smoke_branchdock_ci_recovery
```

该入口会在真实临时 Git 仓库中创建 `main`、`feature/alpha` 和 `feature/beta`，构建并调用正式 `branchdock` CLI，启动真实 Web 服务下载两个目标分支的 Markdown 报告，检查结果不串支且仓库状态不变。2026-12-22 本地实跑通过：CLI 分支差异与 Web Markdown 下载均返回 HTTP 200，两个目标分支结果独立，最终输出“CI 恢复后的分支审阅验证通过”。

主管理台的分支审阅冒烟检查需要 Git 2.41 或更高版本、Go 1.22 或更高版本、Python 3、Python Playwright 和可用的 Chromium。在源码仓库根目录运行：

```sh
go run ./scripts/smoke_branchdock_review_recovery
```

脚本启动 `branchdock serve`，在浏览器中从真实工作区卡片打开分支比较，在 `core.quotePath=true`（Git 默认）与 `core.quotePath=false` 两种配置下，检查 ASCII 空格、中文空格及重命名路径的逐文件差异，填写备注并下载 Markdown 和补丁。它核对下载内容、比较失败后的导出清理与恢复，以及源仓库和演练工作区在审阅前后的状态。可设置 `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` 以复用已有的 Chromium 可执行文件。

运行历史文件导出 CLI 冒烟检查会构建真实程序，在临时 Git 仓库中验证中文路径、重命名前后分别使用对应历史路径、二进制逐字节导出，以及存在暂存、未暂存和未跟踪修改时工作区、索引与当前分支保持不变：

```sh
bash scripts/smoke_historical_file_export.sh
```

分支比较 CLI 的冒烟检查需要 Git 2.41 或更高版本（`merge-tree --write-tree` 自 Git 2.38 起支持，`--attr-source` 自 Git 2.41 起支持）以及 Go 1.22 或更高版本。脚本会构建 CLI，在隔离的临时仓库中检查提交列表、统计、指定文件差异、补丁与 Markdown 导出，并核对比较前后的分支引用、索引和工作区快照。请从源码仓库目录运行，并将 `TMPDIR` 指向可写的临时目录：

```sh
export TMPDIR="${TMPDIR:-$(mktemp -d)}"
mkdir -p "$TMPDIR"
bash scripts/smoke_branch_compare.sh
```

脚本会自动删除其创建的临时仓库和构建产物；`TMPDIR` 无需位于源码仓库内。

比较报告导出冒烟检查需要 Git 2.41 或更高版本及 Go 1.22 或更高版本。它会在真实临时 Git 仓库中创建多提交分支，验证中文路径、新增、修改、删除、重命名、二进制文件、空差异和脏工作区隔离，并回读 CLI 导出的 Markdown：

```sh
bash scripts/smoke_compare_report_export.sh
```

从源码目录运行单文件查找、预览与另存的冒烟测试：

```sh
bash scripts/smoke_stash_files.sh
```

从源码目录运行暂存列表、差异预览、确认恢复和冲突现场的完整冒烟测试：

```sh
export TMPDIR="${TMPDIR:-$(mktemp -d)}"
mkdir -p "$TMPDIR"
bash scripts/smoke_stash_workflow.sh
```

脚本会在临时 Git 仓库中生成多条暂存，构建并调用真实 `branchdock` CLI，启动真实网页服务，验证恢复后的暂存区与工作区内容、原暂存仍然保留，以及冲突文件和未合并索引没有被自动清理。网页检查会复用已安装的 Playwright Chromium，并在产物目录保存成功与冲突截图；脚本不会修改当前源码仓库。

提交去向的命令行与网页冒烟测试需要 Git、Go 1.22 或更高版本、Python 3、Playwright Python 包及可用的 Chromium 浏览器。在源码目录中运行：

```sh
export TMPDIR="${TMPDIR:-$HOME/tmp}"
mkdir -p "$TMPDIR"
bash scripts/smoke_commit_locations.sh
```

`TMPDIR` 应指向可写且已存在的临时目录，供脚本创建演练仓库。若已安装的 Chromium 位于自定义的 Playwright 浏览器缓存中，请在运行前将 `PLAYWRIGHT_BROWSERS_PATH` 设置为该缓存目录；使用默认缓存时无需设置。直接复用已有浏览器，不需要重复下载。

## 许可证

本项目采用 MIT 许可证，详见 [LICENSE](LICENSE)。
