# 官方静态检查故障调查与复核

## 官方运行证据

- 运行 `49144524036`（CI #26，PR #18），失败作业 `151176950481`，运行 `head_sha=440d1ac517f574c4839c8019fc2c9738e57fa198`。
- `.github/workflows/ci.yml` 前置格式命令 `test -z "$(gofmt -l .)"` 通过；“静态检查”步骤执行 `go vet ./...` 并失败，后续步骤未运行。
- GitHub API 可见诊断：`main.go:28:2: no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files`。完整 Actions 日志接口返回 HTTP `403`，所以没有声称获得完整日志。

## 根因和修正归属

在官方失败 SHA 的树内，`main.go:28` 导入本模块的 `internal/stash_files`，但 `git ls-tree -r --name-only 440d1ac517f574c4839c8019fc2c9738e57fa198` 没有该目录。于是静态检查无法解析本地导入；错误末尾建议 `go get` 不适用于此模块内包，也不需要新增外部依赖。

当前 `main` 基线（验证 SHA `474bfe5a01785c813763b7c0b95545eb1d04e24e`）已包含 `internal/stash_files/stash_files.go` 和 `internal/stash_files/stash_files_test.go`，`main.go:32` 继续导入它；相同 `go vet ./...` 当前退出码为 `0`。当前源码修正早已存在于上游基线 `bc45ae2`，而官方失败 SHA 不是当前分支祖先。准确结论是“历史失败树缺源码包；当前代码树已有包，并非 Round 3 文档/脚本/夹具修复了 vet”。本轮没有 Go 依赖或实现变更，因为当前被测代码不存在该缺包故障；双快照复现及文件/blob 证据见 `artifacts/functional-ci-recovery-vet-comparison.log`。

工作区无副作用的另一个已存在保护为 `internal/gitrepo/repo.go:162` 的 `diff.autoRefreshIndex=false`，只读 CLI/API 及工作区列表操作在 `artifacts/functional-ci-recovery-python.log`、`artifacts/functional-ci-recovery.log` 中验证。这与官方静态检查缺包是两个独立问题，不能混为同一根因。

## Round 3 验证

2026-12-18 在官方失败 SHA 与当前验证 SHA 的 detached worktree 中使用 Go `go1.22.2 linux/amd64` 执行同一官方命令 `go vet ./...`：失败树重现原始缺包错误并退出 `1`；当前树无输出、退出 `0`。本轮同时按 `.github/workflows/ci.yml` 顺序执行全部 17 条命令，结果 `0/17` 失败；完整命令输出见 `artifacts/ci-workflow-validation.log`。

工作区网页不是官方 vet 失败步骤；为补足真实操作证据，`artifacts/ci-recovery-smoke.log` 与 `artifacts/merge-preview-smoke.log` 记录了 Playwright 对真实本地 Web 服务的选择、点击、断言、页面输出、错误检查及截图 SHA-256。配套截图为 `artifacts/merge-preview-auto.png` 和 `artifacts/merge-preview-conflict.png`。
