# 静态检查故障调查与复核

## 失败运行证据

- 失败运行编号：`49144524036`（公开页面显示为 CI #26、PR #18）。
- 运行的 `head_sha`：`440d1ac517f574c4839c8019fc2c9738e57fa198`；运行元数据与作业 `151176950481` 的 `head_sha` 一致。
- 工作流：`.github/workflows/ci.yml` 中名为“静态检查”的步骤执行 `go vet ./...`。
- 可读取到的步骤注释指向 `main.go:28`，错误为：`no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files`。

在 2026-12-13 通过 GitHub API 成功核对运行元数据、作业步骤和检查注释；完整 Actions 日志下载接口仍返回 `403`，且 `gh` 未登录。因此无法保存完整日志，只能如实记录 API 可见的步骤及注释。注释还包括 Node.js 20 弃用警告、Git 退出码 128 的上游诊断和 Go 缓存缺少 `go.sum` 的警告；这些不是 `go vet` 报错本身。工作流配置确认静态检查命令是 `go vet ./...`。

## 根因分类与修复范围

失败提交 `440d1ac517f574c4839c8019fc2c9738e57fa198` 的 `main.go` 导入了 `internal/stash_files`，但该提交树没有这个包。当前基线 `a647a7203902afa3af7efc3e5816e615c4a0d553` 已包含 `internal/stash_files/stash_files.go` 和 `stash_files_test.go`；与失败提交相比，这两个源码文件正是新增内容。因此失败属于源码包缺失，不是生成文件问题，也不是工具版本不兼容。作业的 Go 安装步骤成功，失败发生于源码导入解析；Node.js 弃用提示及 `go.sum` 缓存提示均为非致命警告。

本次不改 Go 源码、静态检查配置或检查范围，也不增加忽略规则。当前基线已经包含缺失的包；本次仅补充故障证据边界、文档准确性和可重复的真实 CLI/网页冒烟入口，不重复恢复该包。

## 复核方式

本地复核保留 CI 的全部五项命令：格式检查、`go vet ./...`、`go test ./...`、强制重跑 `TestE2EWorktreeLifecycle`、`go build ./...`。运行 `bash scripts/smoke_ci_recovery.sh` 会调用现有真实冒烟测试：在已设置的 `$TMPDIR` 下创建临时 Git 仓库，执行 CLI 分支预览并验证四种状态，启动网页并验证自动合并与冲突结果，生成浏览器截图，并比较预览前后的 HEAD、分支引用、索引和工作树状态。完整本地命令输出见 `ci-recovery-validation.log` 与 `ci-recovery-smoke.log`；网页截图见 `merge-preview-auto.png` 与 `merge-preview-conflict.png`。
