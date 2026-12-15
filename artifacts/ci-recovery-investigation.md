# 静态检查故障调查与复核

## 失败运行证据

- 失败运行编号：`49144524036`（公开页面显示为 CI #26、PR #18）。
- 运行的 `head_sha`：`440d1ac517f574c4839c8019fc2c9738e57fa198`；运行元数据与作业 `151176950481` 的 `head_sha` 一致。
- 工作流：`.github/workflows/ci.yml` 中名为“静态检查”的步骤执行 `go vet ./...`。
- 可读取到的步骤注释指向 `main.go:28`，错误为：`no required module provides package github.com/zhyzx35607/branchdock/internal/stash_files`。

在 2026-12-13 通过 GitHub API 成功核对运行元数据、作业步骤和检查注释；完整 Actions 日志下载接口仍返回 `403`，且 `gh` 未登录。因此无法保存完整日志，只能如实记录 API 可见的步骤及注释。注释还包括 Node.js 20 弃用警告、Git 退出码 128 的上游诊断和 Go 缓存缺少 `go.sum` 的警告；这些不是 `go vet` 报错本身。工作流配置确认静态检查命令是 `go vet ./...`。

## 根因分类与修复范围

失败提交 `440d1ac517f574c4839c8019fc2c9738e57fa198` 的 `main.go` 导入了 `internal/stash_files`，但该提交树没有这个包。此前修复提交 `573a182` 增加了 `internal/stash_files/stash_files.go` 和 `stash_files_test.go`；当前默认分支 `main` 的 SHA 为 `efbaf46e09953b3cca4db13a84276417ca99f412`，仍包含这两个文件。因此失败属于已修复提交上的历史源码包缺失，不是当前分支静态检查复发、生成文件问题或工具版本不兼容。作业的 Go 安装步骤成功，失败发生于源码导入解析；Node.js 弃用提示及 `go.sum` 缓存提示均为非致命警告。

本次不改 Go 源码、静态检查配置或检查范围，也不增加忽略规则。当前默认分支已经包含缺失的包；本次修复真实 CLI/网页 cherry-pick 冒烟检查中的误报，不重复恢复该包。

## 复核方式

2026-12-15 复核时，相关开放 PR #70 的提交为 `c4536ae7249a4442eb0b8576303c10efba06cfe3`，对应 Actions 运行 `49618536487` 已成功；该 SHA 不是本次修复后的最终提交。复核发现 `bash scripts/smoke_cherry_pick_preview.sh` 曾在网页成功流程后因全页路径断言失败：页面工作区卡片会正常显示工作区路径。现改为只检查 cherry-pick 结果区域，同时保留 API 响应路径检查和原有功能断言。该次本地复核的完整 CI 命令、额外冒烟检查及真实 CLI/网页回放记录见 `static-recurrence-validation.log`；最终提交的远端 Actions 状态须按最终 SHA 单独核验。
