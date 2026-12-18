# CI 全绿修复与功能回归验证记录

## 本轮结论与边界

本轮（Round 3/3）在验证基线 `474bfe5a01785c813763b7c0b95545eb1d04e24e` 上复核官方失败，并验证工作区只读操作和真实网页。**本轮不声称脚本、文档或夹具修复了官方静态检查**：官方失败 SHA `440d1ac517f574c4839c8019fc2c9738e57fa198` 与当前分支不是同一祖先链；失败树确实没有被导入的包，而当前 `main` 基线早已包含该本地包。因此不需要在本轮重复增加 Go 实现或外部依赖；本轮变化限于验证记录与 Playwright 操作/截图证据。

## 官方失败运行及原始诊断

- 官方运行：`49144524036`（CI #26，PR `#18`）；失败作业：`151176950481`。
- `head_sha`：`440d1ac517f574c4839c8019fc2c9738e57fa198`。
- 失败步骤：`.github/workflows/ci.yml` 的“静态检查”，精确命令 `go vet ./...`。前置格式检查通过；后续功能测试、冒烟和构建未执行。
- GitHub 检查注释/API 可见错误：

  ```text
  main.go:28:2: no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files; to add it:
      go get github.com/zhyzx35607/branchdock/internal/stash_files
  ```

- 完整 Actions 日志下载接口返回 HTTP `403`，因此本记录只引用可见的运行元数据、步骤和诊断，不将未取得的完整日志冒称为原文，也不把 Node.js 弃用、Git 退出码 128 或缓存 `go.sum` 警告当成根因。

## 同一真实入口的失败与通过

2026-12-18 使用 Go `go1.22.2 linux/amd64`，分别在官方失败 SHA 和当前验证基线的 detached worktree 中运行同一官方入口 `go vet ./...`。完整命令、原始输出、退出码及树文件检查保存在 `artifacts/functional-ci-recovery-vet-comparison.log`。

| 版本 | 真实命令 | 退出码 | 结果 |
| --- | --- | ---: | --- |
| 官方失败快照 `440d1ac517f574c4839c8019fc2c9738e57fa198` | `go vet ./...` | `1` | `main.go:28:2: no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files` |
| 当前验证基线 `474bfe5a01785c813763b7c0b95545eb1d04e24e` | `go vet ./...` | `0` | stdout/stderr 为空，静态检查通过 |

## 根因与已有实际修正

失败树的 `main.go:28` 导入 `github.com/zhyzx35607/branchdock/internal/stash_files`，但该树的 `git ls-tree -r` 不含 `internal/stash_files/`；失败提交的源码树本身不完整，故本地 `go vet ./...` 在同一入口重现相同故障。该导入是模块内路径，不是应通过 `go get` 新增的第三方依赖。

当前 `main` 基线的实际修正位置为 `internal/stash_files/stash_files.go` 及配套 `internal/stash_files/stash_files_test.go`；当前 `main.go:32` 保留对应导入。当前实现 blob 为 `27ab0e032739051626b70042e21bc2a523737c70`，且 `go vet ./...` 已验证通过。修正已经存在于 `bc45ae2` 上游基线，而不是本轮新增的源代码变更；恢复工作只能来自已含本地包的当前代码树，不能归功于本轮日志、脚本或夹具。`go.mod`、`go.sum` 无需为此导入增加依赖。

另一个与本轮真实工作区只读验证相关、但与上述 `go vet` 故障无关的既有实现，是 `internal/gitrepo/repo.go:162` 在 `worktreeDiffStats` 调用 Git 时显式设置 `-c diff.autoRefreshIndex=false`。本轮的 CLI/API/工作区冒烟验证这一既有保护，不修改它。

## 官方 CI 全量复跑

本轮按 `.github/workflows/ci.yml` 顺序逐条运行全部 17 条 `run` 命令，均退出码 `0`（`0/17` 失败）。每条原始命令、输出和退出码见 `artifacts/ci-workflow-validation.log`。该次复跑涵盖格式检查、`go vet ./...`、`go test ./...`、全部官方冒烟和 `go build ./...`；没有跳过、重排或放宽门禁。

## 工作区真实 CLI 操作

执行 `python3 scripts/smoke_functional_ci_recovery.py`，记录见 `artifacts/functional-ci-recovery-python.log`。脚本创建隔离 Git 仓库和 linked worktree，构造已暂存、未暂存及未跟踪文件，再经 `go build -o ... ./cmd/branchdock` 编译正式 CLI 并执行 `branchdock worktree list --root ...`。前后比较 `HEAD`、引用、索引字节与 mtime、Git 状态、暂存/未暂存差异、工作树文件和 worktree 清单；最终断言通过，退出码 `0`。

## CLI 与 Playwright 真实操作

执行 `export TMPDIR="$PWD/.tmp/functional-ci-recovery" && mkdir -p "$TMPDIR" && bash scripts/smoke_functional_ci_recovery.sh`。脚本运行只读 API 回归、CI 恢复冒烟、正式 `branchdock merge-preview` CLI，以及真实本地 Web 服务。网页不是官方 `go vet` 失败步骤；此部分用于验证任务要求的真实工作区功能。

`artifacts/ci-recovery-smoke.log` 与 `artifacts/merge-preview-smoke.log` 保存本轮 Playwright 操作记录及实际页面结果：

1. 启动 `branchdock serve --repo ... --addr ...`，使用无头 Chromium 打开服务首页，等待工作区卡片，再点击“分支比较”。
2. 选择 `auto-source → auto-target`，点击“预览”，断言状态“可自动合并”及文件 `auto-source-only.txt`；保存无冲突截图 `artifacts/merge-preview-auto.png`。
3. 选择 `conflict-source → conflict-target`，点击“预览”，断言状态“存在冲突”及 `conflict.txt`；展开详情并核对来源、目标和基线内容，保存展开态截图 `artifacts/merge-preview-conflict.png`。
4. 日志逐项记录浏览器实际点击/断言、页面实测结果和截图 SHA-256；另断言无 `pageerror`、`console.error`、HTTP 5xx 或临时仓库路径泄露，并核对操作前后 HEAD、引用、索引及工作树不变。

## 脱敏、密钥与 Git 状态

- 截图在页面内容中将临时仓库路径替换为占位文本；冒烟日志使用临时仓库占位符。路径与密钥扫描结果见 `artifacts/functional-ci-recovery-sanitization.log`。
- 隔离仓库最终 Git 状态断言、脚本退出码和差异检查见上述日志；它们只代表被测临时仓库，不代替本工作区最终状态。
- 本轮提交前后工作区 Git 状态及推送结果以本次交付的终端核验为准；不得将 `go vet` 历史复现日志误写成对当前失败源码的提交修复。
