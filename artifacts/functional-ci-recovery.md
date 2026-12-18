# CI 全绿修复与功能回归验证记录

## 交付边界

本轮（Round 2/3）是**回归验证与恢复文档**，不是再次修改实现。实际验证的实现快照为 `5e326d5eb3df3548c682bdaf796f895148f23e24`，其父版本 `bc45ae2df0090b6aa2a6ad4b0906018fbb0a7fd3` 已包含静态检查所需的 `internal/stash_files` 包，以及工作区变更摘要对 `diff.autoRefreshIndex=false` 的保护；本轮没有重复恢复 Go 实现，也没有扩大 CI 检查范围。

## 官方失败运行

- 官方运行：`49144524036`（CI #26，PR `#18`）；失败作业：`151176950481`。
- 运行步骤顺序：`actions/checkout@v4` → `actions/setup-go@v5`（`go-version-file: go.mod`、启用缓存）→ **检查 Go 格式**（`test -z "$(gofmt -l .)"`）→ **静态检查**（`go vet ./...`）。运行在静态检查步骤失败；前置格式步骤已完成，后续测试、冒烟与构建步骤未执行。
- 失败步骤的原始命令：`go vet ./...`。
- 运行提交（`head_sha`）：`440d1ac517f574c4839c8019fc2c9738e57fa198`。
- GitHub API 可见的原始诊断为：

  ```text
  main.go:28:2: no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files; to add it:
      go get github.com/zhyzx35607/branchdock/internal/stash_files
  ```

- 证据边界：此前已通过 GitHub API 核对运行元数据、作业步骤和检查注释；完整 Actions 日志下载接口返回 `403`，当前环境的 `gh` 未登录。本轮再次查询公共 API 时也因未认证请求速率限制返回 `403`。因此上面保留官方 API 可见的步骤和原始错误，不把 Node.js 20 弃用、Git 退出码 128 上游诊断或 Go 缓存缺少 `go.sum` 警告误写成 `go vet` 根因。相同入口的本地双版本原始输出及退出码见 `artifacts/functional-ci-recovery-vet-comparison.log`。

## 失败到成功的同一入口复现

2026-12-18 使用真实 detached worktree 对官方失败提交和当前提交执行完全相同的入口命令（Go `go1.22.2 linux/amd64`）：

| 版本 | 入口操作 | 退出码 | 原始结果 |
| --- | --- | ---: | --- |
| 失败提交 `440d1ac517f574c4839c8019fc2c9738e57fa198` | `go vet ./...` | `1` | `main.go:28:2: no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files` |
| 本轮验证实现快照 `5e326d5eb3df3548c682bdaf796f895148f23e24` | `go vet ./...` | `0` | 无 stderr，静态检查通过 |

失败树的 `main.go:28` 确实导入 `github.com/zhyzx35607/branchdock/internal/stash_files`，但 `git ls-tree -r --name-only 440d1ac...` 没有 `internal/stash_files`；当前树包含 `internal/stash_files/stash_files.go` 和 `internal/stash_files/stash_files_test.go`。因此根因是失败提交的源码树缺少已被导入的包，而不是当前版本的工具链、生成文件或 CI 配置问题。该包在既有提交 `785886035acfd1be7e32e7f22541783c1e680758` 中已恢复，当前父分支沿用该修复。本次只是按同一入口重现历史失败与当前成功，不重复改 Go 实现。

## `diff.autoRefreshIndex` 既有修复

`diff.autoRefreshIndex=false` 已由既有提交 `bc45ae2df0090b6aa2a6ad4b0906018fbb0a7fd3`（`feat(standalone_products): 在工作台查看工作区变更摘要`）修复，位置为 `internal/gitrepo/repo.go:162` 的 `worktreeDiffStats`：调用 `git diff --numstat` 时显式传入 `-c diff.autoRefreshIndex=false`。本轮验证快照 `5e326d5...` 直接基于 `bc45ae2...`，本轮只验证该修复，不重复改实现。

## 本地 CI 原始命令

已按 `.github/workflows/ci.yml` 原顺序逐条执行，结果全部为退出码 `0`：

```text
test -z "$(gofmt -l .)"
go vet ./...
go test ./...
bash scripts/smoke_branch_compare.sh
bash scripts/smoke_compare_report_export.sh
bash scripts/smoke_historical_file_export.sh
go test ./... -run TestE2EWorktreeLifecycle -count=1 -v
bash scripts/smoke_worktree_list.sh
bash scripts/smoke_worktree_change_summary.sh
sh scripts/smoke_worktree_create.sh
go run scripts/smoke_worktree_overview.go
bash scripts/smoke_working_tree_patch_export.sh
bash scripts/smoke_patch_export.sh
bash scripts/smoke_prune_merged_branches.sh
bash scripts/smoke_merged_branch_review.sh
bash scripts/smoke_merged_branch_cleanup.sh
go build ./...
```

每条命令的完整 stdout/stderr 和退出码保存在本轮验证日志中；`git diff --check` 也通过。

## 新增真实工作区冒烟

命令：`python3 scripts/smoke_functional_ci_recovery.py`。

- 脚本创建隔离 Git 仓库和 linked worktree，准备已暂存、未暂存、未跟踪文件，并将工作树文件和索引置为陈旧时间戳。
- 脚本通过真实 `go build -o ... ./cmd/branchdock` 构建 CLI，再执行 `branchdock worktree list --root ...`。
- 前后快照比较 `HEAD`、引用、索引字节、索引 mtime、状态、暂存/未暂存差异、工作树文件和关联工作区清单。
- 实际运行结果：退出码 `0`（实际运行记录见 `artifacts/functional-ci-recovery-python.log`）；输出 `最终 Git 状态断言：通过（HEAD、引用、索引字节/mtime、差异、工作树文件和工作区清单均未变化）。`。

## CLI 与 Playwright 真实操作

命令：`export TMPDIR="$PWD/.tmp/functional-ci-recovery" && mkdir -p "$TMPDIR" && bash scripts/smoke_functional_ci_recovery.sh`，实际退出码 `0`。该入口会运行只读 API 测试、`scripts/smoke_ci_recovery.sh`、真实 `branchdock merge-preview` CLI 和网页回归。

Playwright 操作记录：

1. 启动真实 `branchdock serve --repo ... --addr ...`，打开首个工作区的“分支比较”。
2. 选择 `auto-source → auto-target`，断言页面显示“可自动合并”和 `auto-source-only.txt`，保存 `artifacts/merge-preview-auto.png`；该截图对应**无冲突自动合并预览**。
3. 选择 `conflict-source → conflict-target`，断言页面显示“存在冲突”，展开冲突详情并核对来源/目标/基线内容，保存 `artifacts/merge-preview-conflict.png`；该截图对应**同一文件冲突详情预览**。
4. 检查页面无 HTTP 5xx、`console.error`、`pageerror` 和临时绝对路径泄露；CLI 与网页操作前后均断言 HEAD、分支引用、索引和工作树不变。

## 脱敏、密钥与最终状态

- 已扫描本轮 8 个文档、日志和冒烟脚本中的工作区/临时仓库绝对路径及 GitHub、AWS、Slack/API token、私钥头模式，均为 0 命中；检查范围与结果见 `artifacts/functional-ci-recovery-sanitization.log`。截图中的临时路径已替换为占位文本。
- 冒烟脚本隔离测试仓库的最终 Git 状态断言通过，实际 Python 脚本退出码为 `0`；断言覆盖 HEAD、引用、索引字节与 mtime、暂存/未暂存差异、工作树文件和 worktree 清单。它验证的是被测仓库状态，不代表本轮文档改动提交前的工作区干净。
- `git diff --check` 退出码 `0`；本轮文档与日志在提交前仍是待提交改动，提交后再核对工作区状态。
