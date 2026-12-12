# Branchdock

Branchdock 是本地 Git 并行工作区管理工具。它基于 `git worktree`，用一个网页管理台集中查看、创建和清理工作区，并提供命令行、改动暂存与提交挑选功能。仓库数据保留在本机，无需账号、云服务或额外后台。

## 功能亮点

- **一处管理多个工作区**：查看目录、分支、文件改动及相对目标分支的领先/落后提交数；创建新分支工作区或检出未被占用的本地分支。
- **审阅改动与安全清理**：查看文件状态、文本差异和分支比较；仅可移除没有未提交改动的非主工作区，且不会删除分支。
- **改动暂存架**：预览已暂存、未暂存及未跟踪文件，添加备注后保存；可将暂存应用到指定工作区。应用成功或冲突后都会保留原暂存。
- **跨分支挑选提交**：浏览本地来源分支的提交，并在目标工作区执行 `cherry-pick`；提供冲突后的继续或放弃操作。
- **跨工作区文本搜索**：在多个工作区搜索 Git 已跟踪文件，并查看命中位置及上下文。

## 安装与启动

需要安装 Git；从源码构建或运行需要 Go 1.22 或更高版本。

### 一键启动网页管理台

在目标 Git 仓库目录运行：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo . --open
```

程序会在本机启动管理台并尝试打开浏览器。无需自动打开浏览器时，去掉 `--open`，再访问终端显示的地址：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo .
```

默认只监听本机 `127.0.0.1:8765`。也可以先安装命令：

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

### 工作区

```sh
branchdock list --repo .
branchdock create --repo . --branch feature/search --base main
```

`create` 默认从 `HEAD` 创建新分支。要从指定基准创建，可使用 `--base`；要复用尚未被其他工作区检出的本地分支，添加 `--existing`。可用 `--path` 指定目录：

```sh
branchdock create --repo . --branch bugfix/login --existing
branchdock create --repo . --branch feature/search --base main --path "../worktrees/search feature"
```

创建命令会显示工作区路径和切换目录的命令。网页管理台也提供创建、状态查看、文件差异、分支比较及清理操作。

### 暂存与恢复改动

先查看工作区改动，再保存并添加备注。未跟踪文件默认不包含在暂存中，需要时显式添加 `--include-untracked`：

```sh
branchdock stash preview --path ../worktrees/feature/search
branchdock stash save --path ../worktrees/feature/search --message "临时切换到线上问题"
branchdock stash save --path ../worktrees/feature/search --message "连同新文件一起保存" --include-untracked
branchdock stash list --repo . --diff
```

将暂存应用到目标工作区时，使用列表显示的引用（例如 `stash@{0}`）。原暂存会保留，可在确认恢复结果后单独删除：

```sh
branchdock stash apply --repo . --ref 'stash@{0}' --path ../worktrees/feature/search
branchdock stash drop --repo . --ref 'stash@{0}'
```

发生冲突时，暂存仍会保留；请在目标工作区处理冲突后再决定如何继续。网页管理台也支持预览、保存、应用和删除暂存。

### 挑选其他分支的提交

在目标工作区查看本地分支及来源分支近期提交，然后指定提交编号应用：

```sh
branchdock pick branches --path ../worktrees/feature/search
branchdock pick commits --path ../worktrees/feature/search --branch feature/other
branchdock pick apply --path ../worktrees/feature/search --branch feature/other --commit 0123456789ab
```

如果发生冲突，解决并暂存冲突文件后继续，或放弃本次挑选：

```sh
branchdock pick status --path ../worktrees/feature/search
branchdock pick continue --path ../worktrees/feature/search
branchdock pick abort --path ../worktrees/feature/search
```

网页管理台也提供提交浏览和相应的冲突处理操作。

### 搜索多个工作区

搜索命令位于独立的源码入口 `./cmd/branchdock`，可列出仓库工作区并搜索 Git 已跟踪文件。`--workspace` 可重复指定搜索范围，`--context` 设置命中前后显示的行数：

```sh
go run ./cmd/branchdock workspaces --root .
go run ./cmd/branchdock workspace-search --root . --context 2 "配置加载"
go run ./cmd/branchdock workspace-search \
  --root . \
  --workspace . \
  --workspace ../worktrees/feature/search \
  --context 3 "配置加载"
```

也可启动搜索网页：

```sh
go run ./cmd/branchdock web --root .
```

## 开发与测试

```sh
go test ./...
go vet ./...
go build ./...
```

## 许可证

本项目采用 MIT 许可证，详见 [LICENSE](LICENSE)。
