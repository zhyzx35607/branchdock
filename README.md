# Branchdock

Branchdock 是一款本地 Git 并行工作区管理工具。它基于 `git worktree`，通过网页管理台和命令行查看、创建工作区，审阅改动，保存或应用 Git 暂存，并将本地分支上的提交挑选到其他工作区。Branchdock 不需要账号或云端服务；实际版本控制操作由本机 Git 执行。

## 功能

- **管理多个工作区**：查看工作区目录、分支、未提交文件数，以及相对上游或主工作区分支的领先/落后提交数；从当前提交或指定基准创建新分支工作区，也可检出未被其他工作区占用的本地分支。
- **审阅与清理**：查看文件状态、文本差异和分支比较；网页管理台仅允许移除非主工作区，且有未提交改动或被忽略的本地内容时会拒绝移除。网页和命令行均可清理已合并的本地分支；移除工作区不会删除其分支。
- **Git 暂存架**：预览已暂存、未暂存及未跟踪文件，将改动保存到 Git stash，或将暂存应用到另一个工作区。应用后原暂存仍保留，需手动确认后再删除。
- **挑选提交**：查看仓库本地分支的近期提交，并在目标工作区执行 `cherry-pick`；提供操作状态、继续和放弃入口。
- **找回已丢失的提交**：查看本地 reflog 中的提交及其引用状态；可预览仍保存在对象库中的提交，再创建新分支保存。
- **跨工作区搜索**：在一个或多个工作区中搜索 Git 已跟踪文件，并查看匹配位置和上下文。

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

或从源码构建：

```sh
git clone https://github.com/zhyzx35607/branchdock.git
cd branchdock
go build -o branchdock .
./branchdock serve --repo /你的/Git/仓库 --open
```

## 常用操作

### 查看与创建工作区

```sh
branchdock list --repo .
branchdock create --repo . --branch feature/search --base main
```

`create` 默认从当前 `HEAD` 创建新分支；用 `--base` 指定基准提交或分支。要检出一个尚未被其他工作区占用的本地分支，添加 `--existing`。`--path` 可指定工作区目录：

```sh
branchdock create --repo . --branch bugfix/login --existing
branchdock create --repo . --branch feature/search --base main --path "../worktrees/search feature"
```

命令会显示新工作区路径和进入该目录的命令。网页管理台也提供工作区创建、状态查看、差异审阅、分支比较和安全清理。

### 重命名工作区分支

在网页管理台的工作区卡片上选择“重命名分支”，输入新名称后先查看影响说明，再确认操作。此操作只重命名该工作区当前检出的本地分支引用；工作区目录、当前提交和文件内容保持不变，其他工作区及远端分支引用不变。目标名称必须是有效且尚不存在的本地分支名；分离头指针没有可重命名的当前分支，已在其他工作区检出的目标分支也不能覆盖。

也可以通过 CLI 重命名指定工作区的当前分支：

```sh
branchdock branch-rename --path ../worktrees/feature/search --branch feature/new-name
branchdock branch-rename --path ../worktrees/feature/search --branch feature/new-name --yes
```

命令会先显示旧名称、新名称和影响，再请求交互确认；非交互环境需使用 `--yes` 跳过确认。`--yes` 不会绕过分支名称有效性、占用状态或 Git 安全检查。

### 清理已合并的本地分支

先指定目标分支预览本地分支的合并状态、未推送提交和删除资格：

```sh
branchdock branch-cleanup list --repo . --target main
```

删除一个或多个指定分支，或选择所有分支并由安全检查自动跳过不符合条件的分支：

```sh
branchdock branch-cleanup delete --repo . --target main --branch feature/done
branchdock branch-cleanup delete --repo . --target main --branch feature/one --branch feature/two
branchdock branch-cleanup delete --repo . --target main --all
```

删除前命令会列出候选并要求输入 `y` 确认；非交互环境可显式添加 `--yes`。该选项只跳过确认，不绕过安全检查。默认保护 `main`、`master`、`develop`，可用 `--protect release,stable` 增加受保护分支。

当前分支、任何工作区正在检出的分支、有未提交改动或未推送提交的分支，以及尚未合并到目标分支的分支都会被跳过；目标分支本身也不会删除。网页管理台可通过 `branchdock serve --repo . --open` 启动，在“清理已合并的本地分支”区域选择目标、刷新列表、勾选可删分支或全选可删除项，并确认删除。界面也提供跳过当前分支和受保护分支的选项；已在工作区检出的分支仍会被安全检查保留。

### 保存和应用改动

先预览工作区改动，再保存并添加备注。默认只保存已跟踪文件的改动；未跟踪文件需显式加入：

```sh
branchdock stash preview --path ../worktrees/feature/search
branchdock stash save --path ../worktrees/feature/search --message "临时切换到线上问题"
branchdock stash save --path ../worktrees/feature/search --message "连同新文件一起保存" --include-untracked
branchdock stash list --repo . --diff
```

应用时使用列表显示的引用，例如 `stash@{0}`。Branchdock 通过 Git 的 `stash apply --index` 恢复暂存，并且不会自动删除原暂存：

```sh
branchdock stash apply --repo . --ref 'stash@{0}' --path ../worktrees/feature/search
branchdock stash drop --repo . --ref 'stash@{0}'
```

只有在确认改动已恢复且不再需要原暂存后，才执行 `stash drop`。未跟踪文件默认不进入暂存，且 `--include-untracked` 也不包含被 Git 忽略的文件。

### 挑选其他分支的提交

在目标工作区查看本地分支及来源分支的近期提交，再指定提交编号应用：

```sh
branchdock pick branches --path ../worktrees/feature/search
branchdock pick commits --path ../worktrees/feature/search --branch feature/other
branchdock pick apply --path ../worktrees/feature/search --branch feature/other --commit 0123456789ab
```

目标工作区必须没有未提交的已跟踪或未跟踪文件；若有，命令会拒绝开始挑选。发生冲突时，可在网页处理，或在命令行查看状态、解决并继续，或备份所需编辑后放弃：

```sh
branchdock pick status --path ../worktrees/feature/search
branchdock pick continue --path ../worktrees/feature/search
branchdock pick abort --path ../worktrees/feature/search
```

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

### 预览分支合并

在网页管理台的工作区卡片中选择“分支比较”，再选择来源分支和目标分支，即可查看来源分支合入目标分支后的文件清单和冲突内容。下面的 CLI 演练会在 `$TMPDIR` 下创建临时仓库、生成一个可自动合并的提交并预览结果：

```sh
demo_dir="$(mktemp -d "${TMPDIR:-/tmp}/branchdock-merge-preview.XXXXXX")"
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
branchdock merge-preview --repo "$demo_dir" --source feature/demo --target main
```

结果会区分“快进”“无需合并”“可自动合并”和“存在冲突”，并列出受影响文件与冲突路径。网页可展开冲突详情查看双方内容。此命令只读预览，不会执行实际合并、切换分支或改动索引和工作区；确认结果后，仍需按项目流程另行执行合并。

运行 `scripts/smoke_merge_preview.sh` 可在真实临时 Git 仓库中检查四种状态、预览前后的仓库不变性，以及旧版 Git 的安全拒绝行为。最近一次运行记录见 [冒烟日志](artifacts/merge-preview-smoke.log)。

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

## 数据保护范围

- Branchdock 在本机选定的 Git 仓库和工作区中运行，不会把仓库文件上传到 Branchdock 云服务。创建工作区由 `git worktree` 完成，不会把其他工作区里未提交的改动自动复制过去。
- `stash save` 将 Git 可记录的已跟踪文件改动（包括已暂存与未暂存状态）存入仓库的 stash；只有显式传入 `--include-untracked` 才会纳入未跟踪文件。被忽略的文件、仓库外文件、编辑器状态和其他 Git 不跟踪的本地状态不在其保护范围内。这是 Git stash，不是整个目录的逐字节备份。
- `stash apply` 成功或发生冲突后都保留原 stash，但 Git 可能已经在目标工作区应用了部分内容。出错不代表目标工作区未变化；Branchdock 不会替你清理冲突或自动回滚。遇到错误应先检查目标工作区的 `git status`，不要立即重试。
- `pick apply` 在目标工作区有未提交改动时会拒绝启动；Git 忽略的文件不属于该检查范围。工作区清理功能也不是备份工具：移除前应自行确认重要文件已有副本。Branchdock 会检查未提交改动和被忽略的本地内容，并且不会移除主工作区或删除分支。
- Git 命令可能受钩子、过滤器、配置、权限或外部进程影响。发生异常时，最终文件、索引、分支和操作状态以实际 Git 状态为准；Branchdock 不承诺对任意 Git 失败提供事务式回滚。

## 冲突与恢复指南

### 工作区有未提交改动

先查看目标工作区状态：

```sh
git -C ../worktrees/feature/search status --short --untracked-files=all
```

`pick apply` 要求工作区干净。请先提交改动，或用 `branchdock stash preview` 确认内容后保存；若还需保存未跟踪文件，使用 `--include-untracked`。被忽略的文件不会进入 Branchdock stash；需要时请另行备份。保存命令报错时，先检查 `git status` 和 `git stash list --stat`，确认当前文件与 stash 内容后再决定是否重试，避免重复保存。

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

应用 stash 不会启动 cherry-pick，因此不能用 `branchdock pick continue` 或 `branchdock pick abort` 处理。原 stash 仍保留；目标工作区可能已部分改动并包含冲突。先查看 Git 状态，手动解决并 `git add` 冲突文件，然后检查结果；Branchdock 没有 stash apply 的自动继续或撤销命令。若要放弃这次应用，请先备份希望保留的编辑，再根据实际状态由你手动恢复目标工作区；不存在适用于所有冲突现场的安全一键回滚。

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

此功能只找回仍存在于本地对象库中的**已提交内容**，不能恢复未提交的编辑、未跟踪文件、被忽略文件、已从对象库清除的提交，也不是备份或回滚工具。真实仓库中操作前请先预览候选和差异；若目标分支名已占用，请选择另一个新名称，不要强制覆盖。

## 开发与测试

```sh
go test ./...
go vet ./...
go build ./...
```

## 许可证

本项目采用 MIT 许可证，详见 [LICENSE](LICENSE)。
