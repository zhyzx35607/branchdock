# WorkBuddy 验收记录：查看暂存工作并选择恢复到当前分支

- **验收日期**：2026-12-15（UTC）
- **结论**：通过（WorkBuddy 全套用户路径验收均为 GREEN）
- **仓库**：`/data/factory-workspaces/auto-20261215-branchdock-stash-workflow`
- **分支**：`ai/auto-20261215-branchdock-stash-workflow`
- **验收执行时提交**：`0def547ad2d1ef5f00023fa799793e72eaf5e945`

## 前置条件与实际入口

验收前确认：

```text
当前分支：ai/auto-20261215-branchdock-stash-workflow
当前 HEAD：0def547ad2d1ef5f00023fa799793e72eaf5e945
目标远端 HEAD：0def547ad2d1ef5f00023fa799793e72eaf5e945
工作区：干净（git status --short 无输出）
```

真实用户入口为：

```bash
bash scripts/smoke_stash_workflow.sh
```

它会通过真实 `branchdock serve` 启动网页管理台，再由 Playwright 完成选择工作区、读取预览、打开确认面板和确认应用；不会用 mock HTTP 响应替代入口。完整证据目录为：

```text
/data/factory-tmp/auto-20261215-branchdock-stash-workflow/branchdock-stash-restore-artifacts/run.D70nZR
```

## WorkBuddy 用户路径验收

1. **选择与查看**：网页展开 `stash@{2}` 的文件差异，预览包含 `Browser worktree version`；`web-stash-diff.png` 留存画面。
2. **刷新后的确认上下文**：选择 Web 目标工作区后，预览包含目标工作区原有的 `Local unstaged preview version`；确认面板同时显示 OID 前缀、目标路径和预览文本；`web-success-confirmation.png` 留存画面。
3. **成功恢复**：确认后恢复暂存区版本与工作区版本，目标工作区原有本地改动保持不变；页面消息含 `原暂存仍保留`；`web-success-result.png` 留存画面。
4. **冲突可见**：选择 Conflict 目标工作区后，确认并应用；页面消息含 `应用时发生冲突` 和 `conflict folder/shared file.txt`；`web-conflict-result.png` 留存画面。
5. **冲突可处理**：`conflict-after/unmerged-index` 留下同一文件的 stage 1/2/3，未清理 Git 冲突现场；页面提示人工检查解决，原 stash 仍保留。
6. **CLI 兼容路径**：同一真实冒烟还验证按 OID 的 CLI 应用、同名未跟踪文件拒绝覆盖和原文件/状态不变，确保网页入口所依赖的后端行为有独立可核验路径。

## OID 与保留语义证据

`web-actions.txt` 记录了实际选择和确认：

```text
web-success: selected stash@{2} (2bfd76d38261ae63155468a170e4fb8464c0c118)
web-success result: ... 原暂存仍保留在暂存架。
web-conflict: selected stash@{0} (ef65194eae0df48f558c2d85d1aec0bb4e43b80a)
web-conflict result: 应用时发生冲突，原暂存已保留。
```

冲突现场 `conflict-after/unmerged-index` 为：

```text
100644 ... 1	conflict folder/shared file.txt
100644 ... 2	conflict folder/shared file.txt
100644 ... 3	conflict folder/shared file.txt
```

`web-after/stashes` 仍包含网页成功恢复的 OID，`conflict-after/stashes` 仍包含冲突 OID；脚本在退出前对两者执行了精确 OID 保留断言。

## 测试与质量门禁

- `go test ./... -run 'TestE2EStashShelf|TestStash|TestApply' -count=1 -v`：暂存 CLI、冲突、OID 绑定、确认上下文相关测试全部通过。
- `.github/workflows/ci.yml` 的格式检查、`go vet`、全量 `go test`、3 个既有冒烟、工作区端到端测试和 `go build ./...` 全部退出码 `0`。
- 已执行 `git diff --check`，无问题。
- 已执行受 Git 跟踪文本文件的常见密钥/凭据模式扫描，`0 matches`；所有冒烟身份为 `.invalid` 测试邮箱，未写入真实秘密。

## 复核命令

```bash
git rev-parse HEAD
git status --short --branch
bash scripts/smoke_stash_workflow.sh
```

复核者应记录重新执行后打印的产物目录，并检查其中的 `web-actions.txt`、`web-*-confirmation.png`、`web-*-result.png`、`conflict-after/unmerged-index` 和 `*-after/stashes`。验收记录提交完成后，以 `git rev-parse HEAD` 的实际输出作为最终提交与 HEAD 凭证。
