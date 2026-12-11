# branchdock

branchdock 是一个本地 Git 并行开发工作区管理工具。通过网页管理台或命令行查看主工作区和关联工作区、创建新分支工作区、检查代码改动与分支差异，并在确认后移除干净的工作区目录。

branchdock 使用 Git worktree 管理多个独立目录，不需要账户、云服务或外部运行时服务。仓库和代码始终留在本机。

## 功能

- 查看仓库的主工作区和关联工作区，包括目录、分支、未提交改动数量，以及相对比较目标的领先和落后提交数。已配置上游的分支使用上游作为目标，其余分支使用主工作区当前分支。
- 从指定基准创建新分支工作区，或检出尚未被其他工作区占用的已有分支。
- 查看文件状态、文本差异和二进制文件标记。
- 选择目标分支查看提交列表与文件差异。
- 在工作区详情审阅相对本地基准分支的改动，按文件查看逐行差异，并切换已提交或未提交范围。
- 通过 `branchdock review` 在终端查看相同范围内的文件改动摘要。
- 确认后移除没有未提交改动的非主工作区。移除仅清理工作区目录，不会删除对应分支。
- 通过本机网页管理台或命令行完成常用操作。

## 前置要求

- 已安装 Git，并确保 `git` 命令可从终端调用。branchdock 启动时会检查 Git 是否可用。
- 使用 `go run` 或从源码构建时，需要安装 Go。

## 安装与启动

### 一条命令启动

在目标 Git 仓库目录中运行：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo . --open
```

branchdock 会启动本地网页管理台，并尝试打开浏览器。也可以省略 `--open`，然后在浏览器中访问终端输出的本机地址：

```sh
go run github.com/zhyzx35607/branchdock@latest serve --repo .
```

### 安装单个可执行文件

通过 Go 安装 branchdock：

```sh
go install github.com/zhyzx35607/branchdock@latest
```

安装后，在任意 Git 仓库目录中运行：

```sh
branchdock serve --repo . --open
```

安装结果是一个 `branchdock` 命令行可执行文件，无需额外的服务或运行时依赖。

## 常见流程

### 查看工作区

```sh
branchdock list --repo .
```

网页管理台首页也会展示主工作区和关联工作区的目录、分支、未提交改动数量及领先/落后情况。

### 从基准创建新分支

```sh
branchdock create --repo . --branch feature/search --base main
```

branchdock 会创建独立工作区，并输出可复制的目录切换命令。网页表单提供相同操作，也可以指定工作区目录；若目录包含空格，请在命令行中使用引号：

```sh
branchdock create --repo . --branch feature/search --base main --path "../worktrees/search feature"
```

### 使用已有分支

已有分支必须尚未被其他工作区检出：

```sh
branchdock create --repo . --branch bugfix/login --base main --existing
```

网页管理台中可选择“使用已有分支”，并指定工作区目录。

### 检查改动与比较分支

创建工作区后，可在管理台查看文件状态和文本差异。二进制文件会显示为二进制差异，不会按文本错误渲染。选择目标分支后，管理台会展示相对该分支的提交与文件差异。

在工作区详情打开改动审阅，选择本地已有的基准分支，即可查看新增、修改和删除的文件、增删行数及逐行差异。文件名筛选可用于定位文件；范围切换分别查看当前分支已提交的改动和工作区尚未提交的改动。

命令行使用相同的比较范围。`--base` 指定本地已有的基准分支；默认范围为 `committed`，比较基准分支与当前分支从合并基准点开始的提交改动。`uncommitted` 比较当前工作区相对 `HEAD` 的已暂存、未暂存及未跟踪文件，不包含已提交改动：

```sh
# 查看 feature/search 相对 main 的已提交改动
branchdock review --repo ../branchdock-worktrees/feature/search --base main

# 查看该工作区尚未提交的改动
branchdock review --repo ../branchdock-worktrees/feature/search --base main --scope uncommitted
```

### 移除工作区

在管理台选择要移除的工作区并确认。只有没有未提交改动的非主工作区可以移除。移除会删除该工作区目录，但会保留对应的 Git 分支；如需删除分支，请在 Git 中另行操作。

## 开发与测试

```sh
go test ./...
go vet ./...
```

## 许可证

branchdock 采用 MIT 许可证发布，完整条款见仓库中的 [LICENSE](LICENSE)。

## 多工作区搜索

在多个关联工作区中同时查找字面文本，并直接对照命中所在的工作区、分支、文件、行号和代码上下文。搜索复用 `git grep`，因此范围是 Git 已跟踪的文件，不包含未跟踪文件。

列出工作区并搜索：

```sh
branchdock list --repo .
branchdock workspace-search --repo . --context 2 FeatureToggle
```

`--context` 设置命中前后显示的行数。可以重复指定 `--workspace`，将搜索限制到所选工作区：

```sh
branchdock workspace-search \
  --repo . \
  --workspace . \
  --workspace ../branchdock-worktrees/feature/search \
  --context 3 FeatureToggle
```

网页管理台也提供同一搜索入口，可多选工作区、展开命中上下文并复制文件路径。启动后访问终端输出的本机地址：

```sh
branchdock serve --repo .
```
