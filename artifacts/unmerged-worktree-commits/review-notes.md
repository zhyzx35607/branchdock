# 未合入提交比较：复审材料

## 两次提交的实际差异

- `8dbb3e2`（`feat(standalone_products): 对照主线查看各工作树尚未合入的提交`）：18 个文件，新增 1,789 行、删除 28 行。功能代码和测试集中在下列文件；另更新 `README.md`，并刷新 6 个既有冒烟证据文件（合并预览的 2 个文本文件、工作区文件差异的 3 张 PNG 和 1 份 JSON），这些证据更新不改变本功能逻辑。
- `bbc3dd3`（`修正工作区概览冒烟测试列数断言`）：仅修改 `scripts/smoke_worktree_overview.go` 一行，把空结果单元格断言从 `colSpan = 6` 改为 `colSpan = 7`，与新增后的工作区概览 7 列表头一致。

## 功能实现

- Git 比较：`internal/gitrepo/repo.go` 新增 `ListWorktreesAgainstBase`。先将输入限制并解析为本地 `refs/heads/*` 提交，再逐个登记工作区读取 HEAD；通过 `git rev-list --left-right --count base...HEAD` 得到落后/领先数，通过 `git log base..HEAD` 收集基准分支不可达的提交摘要，并复用只读状态查询收集暂存、未暂存和未跟踪文件。结果按主工作区优先、再按路径排序；查询不 fetch、不切换分支、不写索引或更新引用。
- 数据结构：`internal/gitrepo/types.go` 为工作区比较结果增加基准引用、领先提交与未提交文件字段。
- CLI：`cmd/branchdock/main.go` 注册顶层 `unmerged-worktree-commits` 和 `worktree unmerged-commits` 两种入口；根目录 `main.go` 注册同名顶层 CLI。两种入口均要求本地基准分支，支持文本/JSON 输出。
- Web：`internal/webui/server.go` 注册 `GET /api/worktrees/unmerged-commits?base=...`；`internal/webui/index.html` 在工作区概览表加入本地基准选择、刷新操作、领先/落后计数、提交和未提交文件详情。

## 相关测试

- `internal/gitrepo/worktree_compare_test.go` 覆盖提交范围与脏文件、仅接受本地分支引用、保留仓库状态和 unborn HEAD 错误。
- `cmd/branchdock/worktree_unmerged_commits_test.go` 覆盖命令 JSON 输出、别名、必填参数和帮助；`unmerged_worktree_commits_cli_test.go` 覆盖根 CLI 文本/JSON 输出及参数校验。
- `internal/webui/server_test.go` 覆盖比较 API 正常响应和非法请求校验。
- `scripts/smoke_unmerged_worktree_commits.py` 创建隔离 Git fixtures，以独立 Git 命令结果为 oracle，检查 CLI 文本/JSON、两个基准的 HTTP API、浏览器切换/刷新、四种状态以及查询前后仓库只读性。浏览器材料已脱敏。

## 冒烟材料

- `smoke-report.json`：通过状态、检查清单及四种场景的结构化比较结果。
- `cli-main.txt`：以 `main` 为基准的实际 CLI 文本输出（仅将临时绝对路径替换为稳定占位符）。
- `cli-main.json`：同次 CLI 调用的 JSON 输出，路径同样脱敏。
- `unmerged-worktree-commits.png`：浏览器实际页面截图，聚焦工作区概览并展开详情；临时路径脱敏。

报告基准为 `main`，四种情形对应：

| 情形 | 工作区 | 领先/落后 | 未合入提交 | 未提交文件 |
| --- | --- | ---: | --- | --- |
| 全部合入 | `merged` | `0/2` | 无 | 无 |
| 仅领先 | `ahead` | `1/0` | `7be925c6c786`（增加领先文件） | 无 |
| 双方分叉 | `diverged` | `1/3` | `7d16393f1851`（增加分叉文件） | 无 |
| 未提交文件 | `dirty` | `0/0` | 无 | `base.txt` 未暂存修改、`untracked-note.txt` 未跟踪 |

## 复核命令

```sh
python3 scripts/smoke_unmerged_worktree_commits.py --output-dir artifacts/unmerged-worktree-commits
```
