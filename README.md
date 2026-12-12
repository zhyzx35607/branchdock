# Branchdock

Branchdock 是一个本地 Git 并行工作区管理工具。它用 Git worktree 在同一个仓库中维护多个独立工作目录，并提供网页管理台与命令行，方便查看、创建和清理工作区，也可以把手头改动收进暂存架，稍后恢复到指定工作区。

仓库内容和操作都留在本机，不需要账户、云服务或额外运行时服务。

## 功能

- 查看主工作区和关联工作区的目录、分支、未提交改动数量，以及相对比较目标的领先和落后提交数。已配置上游的分支使用上游作为目标；其他分支使用主工作区当前分支。
- 从指定基准创建新分支工作区，或检出尚未被其他工作区占用的已有分支。
- 查看工作区文件状态、文本差异和二进制文件标记，并比较目标分支的提交与文件差异。
- 在暂存前预览已暂存、未暂存及未跟踪文件，为暂存添加备注，并选择是否包含未跟踪文件。
- 查看 Git 实际保存的暂存及其分支提示和文件差异；将暂存应用到指定工作区，或单独删除暂存。应用使用保留暂存的方式，因此成功恢复和发生冲突时都可以再次查看或处理原暂存。
- 确认后移除没有未提交改动的非主工作区。移除只清理工作区目录，不会删除对应分支。

## 前置要求

- 已安装 Git，且 `git` 命令可以从终端调用。
- 从源码运行或构建需要 Go 1.22 或更高版本。

## 安装与启动

### 一条命令启动

在目标 Git 仓库目录中运行：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo . --open
```

Branchdock 会启动本机网页管理台并尝试打开浏览器。省略 `--open` 后，可按终端显示的地址手动打开网页：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo .
```

### 安装命令行程序

通过 Go 安装：

```sh
go install github.com/zhyzx35607/branchdock@latest
```

安装后，在任意 Git 仓库中启动管理台：

```sh
branchdock serve --repo . --open
```

### 从源码构建

```sh
git clone https://github.com/zhyzx35607/branchdock.git
cd branchdock
go build -o branchdock .
./branchdock serve --repo /你的/Git/仓库 --open
```

## 常见操作

### 查看或创建工作区

```sh
branchdock list --repo .
branchdock create --repo . --branch feature/search --base main
```

创建后命令会显示新工作区目录和切换目录的命令。也可以复用尚未被其他工作区检出的已有分支：

```sh
branchdock create --repo . --branch bugfix/login --existing
```

需要指定工作区目录时使用 `--path`；目录名包含空格时请加引号：

```sh
branchdock create --repo . --branch feature/search --base main --path "../worktrees/search feature"
```

网页管理台首页提供相同的创建操作，并会显示各工作区的状态、改动和分支比较信息。

### 暂存并恢复改动

先预览某个工作区的改动。预览会分别列出已暂存、未暂存和未跟踪文件及其差异：

```sh
branchdock stash preview --path ../branchdock-worktrees/feature/search
```

给暂存添加备注。默认不收纳未跟踪文件；需要一起保存时显式添加 `--include-untracked`：

```sh
branchdock stash save --path ../branchdock-worktrees/feature/search --message "临时切换到线上问题"
branchdock stash save --path ../branchdock-worktrees/feature/search --message "连同新文件一起保存" --include-untracked
```

查看仓库当前真实暂存列表及文件差异：

```sh
branchdock stash list --repo .
```

把指定暂存应用到目标工作区。`--ref` 可使用列表显示的引用，例如 `stash@{0}`：

```sh
branchdock stash apply --repo . --ref 'stash@{0}' --path ../branchdock-worktrees/feature/search
```

应用后暂存会保留在列表中，便于确认恢复结果或处理冲突。网页管理台也可在工作区面板中预览、保存、应用和删除暂存；冲突时会显示 Git 报告的冲突文件。确认不再需要某份暂存后可单独删除：

```sh
branchdock stash drop --repo . --ref 'stash@{0}'
```

### 检查改动与移除工作区

管理台可以展开工作区文件查看文本差异；二进制文件会标记为二进制差异。选择目标分支后，可以查看提交列表和文件差异。

只有没有未提交改动的非主工作区可以移除。请在管理台选择工作区并确认；移除不会删除对应分支。

### 从其他分支挑选提交

在管理台的工作区卡片中打开“挑选提交”，选择该工作区仓库中的本地来源分支。提交列表会显示提交说明、作者、时间和变更文件；确认后，Branchdock 会在当前目标工作区执行 `git cherry-pick`。操作成功后可在该工作区的提交记录中确认结果。

命令行也可以完成相同操作。先查看本地分支和来源分支近期提交，再指定提交编号应用到目标工作区：

```sh
branchdock pick branches --path ../branchdock-worktrees/feature/search
branchdock pick commits --path ../branchdock-worktrees/feature/search --branch feature/other
branchdock pick apply --path ../branchdock-worktrees/feature/search --branch feature/other --commit 0123456789ab
```

如果发生冲突，网页和命令行都会显示冲突文件。请在目标工作区中解决冲突并暂存相关文件，然后继续操作；也可以放弃本次挑选并恢复操作前的工作区状态：

```sh
branchdock pick status --path ../branchdock-worktrees/feature/search
branchdock pick continue --path ../branchdock-worktrees/feature/search
# 或放弃本次挑选
branchdock pick abort --path ../branchdock-worktrees/feature/search
```

网页面板会提供相应的继续和放弃操作。目标工作区已有未完成的 Git 操作时，Branchdock 会明确提示；请先处理该操作，再开始挑选提交。

## 多工作区文本搜索

仓库还提供一个源码目录下的独立搜索命令，可在多个工作区中搜索 Git 已跟踪文件。该命令与上面的管理程序分别构建：

```sh
go run ./cmd/branchdock workspaces --root .
go run ./cmd/branchdock workspace-search --root . --context 2 FeatureToggle
```

可重复指定 `--workspace` 将搜索限制到指定工作区，`--context` 设置命中前后显示的行数：

```sh
go run ./cmd/branchdock workspace-search \
  --root . \
  --workspace . \
  --workspace ../branchdock-worktrees/feature/search \
  --context 3 "配置加载"
```

该搜索程序的网页入口为：

```sh
go run ./cmd/branchdock web --root .
```

## 开发与测试

```sh
go test ./...
go vet ./...
go build ./...
```

### 使用真实 Git 仓库验收暂存架

暂存架直接调用 Git，开发时可以用临时仓库走一遍保存和恢复流程：

```sh
tmp=$(mktemp -d)
git -C "$tmp" init -b main
git -C "$tmp" config user.email branchdock@example.invalid
git -C "$tmp" config user.name Branchdock
printf '初始内容\n' > "$tmp/README.txt"
git -C "$tmp" add README.txt && git -C "$tmp" commit -m '初始化'
printf '临时改动\n' >> "$tmp/README.txt"
printf '新文件\n' > "$tmp/new.txt"
go run . stash preview --path "$tmp"
go run . stash save --path "$tmp" --message '切换任务前保存' --include-untracked
go run . stash list --repo "$tmp" --diff
go run . stash apply --repo "$tmp" --ref 'stash@{0}' --path "$tmp"
```

`stash apply` 成功或发生冲突后都会保留原暂存。确认恢复结果后，再用 `stash drop` 清理不需要的暂存。

## 许可证

Branchdock 采用 MIT 许可证，完整条款见 [LICENSE](LICENSE)。
