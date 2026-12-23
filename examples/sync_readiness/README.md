# 分支审阅与同步就绪检查示例

这个示例通过正式 CLI `branchdock branch-review --repo DIR --base TARGET [--json]`，演示当前分支相对本地分支或远程跟踪引用的一致、领先、落后、分叉和无法比较状态。输出包含双方名称、领先/落后提交数、中文提示，以及供手动执行的 Git 命令；命令只展示，不会自动执行。

脚本在临时目录中创建一个本地裸仓库、一个查询副本和一个发布副本，不连接真实远端、不向你的仓库推送，也不修改当前项目目录。结束时会自动删除全部临时仓库。

## 环境要求

- Git；
- Go 1.22 或更高版本（脚本默认使用源码运行 `go run ./cmd/branchdock`）。

在 Branchdock 仓库根目录运行：

```sh
bash examples/sync_readiness/check.sh
```

也可以使用已经安装的可执行文件，避免脚本运行时编译：

```sh
BRANCHDOCK_BIN=branchdock bash examples/sync_readiness/check.sh
```

## 观察重点

整个演练的当前分支都是 `feature/sync`。`ahead` 是当前分支独有的提交数，`behind` 是比较目标独有的提交数：

| 阶段 | 比较目标 | 预期状态 | 领先 / 落后 |
| --- | --- | --- | --- |
| 刚创建功能分支 | `main` | `synced` | 0 / 0 |
| 功能分支提交后，查询副本尚未获取远端更新 | `main`、`origin/main` | `ahead` | 1 / 0 |
| 显式 `fetch` 后，本地 `main` 尚未移动 | `origin/main` | `behind` | 0 / 1 |
| 同一时刻仍比较旧本地分支 | `main` | `ahead` | 1 / 0 |
| 显式更新未检出的本地 `main` 后 | `main` | `behind` | 0 / 1 |
| 功能分支再添加独有提交 | `main` | `diverged` | 1 / 1 |
| 删除临时远程配置后 | `refs/remotes/origin/main` | `uncomparable`，原因 `missing_remote` | 不可用 |
| 指定不存在的本地目标 | `missing-target` | `uncomparable`，原因 `missing_target` | 不可用 |

落后时应看到供手动执行的 `git merge --ff-only` 命令；分叉时会提示先人工审阅，再手动合并，并说明可能产生冲突。领先时会说明当前分支无需从该目标更新；无法比较时会给出检查分支或远程配置的提示，而不是把默认的零计数当作已同步。

脚本还会输出分叉和无法比较场景的完整 JSON 审阅对象，同步信息位于 `.sync`，包括 `current`、`target`、`ahead`、`behind`、`status`、`reason`、`message` 和 `commands`；每条命令都有中文 `label` 与可复制的 `command`。正常比较时 `reason` 为空，无法比较时给出原因代码，此时计数不可用于判断同步状态。未跟踪草稿场景会切换到 `--scope uncommitted`，演示未提交文件与同步计数是不同概念：草稿会出现在文件清单中，但不会改变提交之间的领先/落后数量。

缺远程场景显式使用 `refs/remotes/origin/main`，避免把带斜杠的名称误认为本地分支；删除远程配置也会移除对应的远程跟踪引用，短名称 `origin/main` 此时不能可靠表达原本的远程目标。

## 本地快照不等于实时远端

发布副本会先接收功能提交，再为远端 `main` 增加一个提交。查询副本尚未 `fetch` 时，`main...origin/main` 仍显示 `0 0`，但真实的临时远端已经变化。这不是远端没有更新，而是 Branchdock 只看得到已有的本地引用。

脚本接着明确运行以下准备操作：

```sh
git -C "$repo_dir" fetch --prune origin
git -C "$repo_dir" rev-list --left-right --count main...origin/main
```

此时 `main...origin/main` 显示 `0 2`，因为远端 `main` 已经包含功能提交和随后新增的提交；当前功能分支对 `origin/main` 则只落后 `1` 个提交。本地 `main` 不会被 `fetch` 自动移动，所以对 `main` 的审阅仍显示领先 `1`、落后 `0`。脚本在分别检查两个目标后，才显式移动未检出的临时 `main`：

```sh
git -C "$repo_dir" branch --force main origin/main
```

这条命令会修改临时仓库的分支引用，只用于构造演练状态，不是 Branchdock 的同步建议；不要照搬到真实仓库。之后对本地 `main` 的检查才变为落后 `1` 个提交。

## 只读边界

初始化、提交、分支切换、向临时本地裸仓库 `push`、发布副本的快进合并、显式 `fetch`、移动未检出的 `main` 和删除远程配置，都是脚本为构造场景而执行的准备动作。Branchdock 的检查命令本身不联网，不执行 `fetch`、`pull`、`push`、`merge`、`rebase`、`reset` 或分支切换，不修改索引、工作树或分支引用。

演练不会执行输出中的同步命令。真实使用时，请先确认目标引用是否需要自行获取更新、检查所在工作区与当前分支并妥善保存未提交内容，再决定是否手动运行复制的命令。即使显示 `synced`，也只表示所选本地引用快照一致，不能证明真实远端最新。
