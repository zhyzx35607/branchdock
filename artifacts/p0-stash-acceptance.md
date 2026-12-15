# P0 验收记录：查看暂存工作并选择恢复到当前分支

- **验收日期**：2026-12-15（UTC）
- **结论**：通过（P0 全套验收项均为 GREEN）
- **仓库**：`/data/factory-workspaces/auto-20261215-branchdock-stash-workflow`
- **分支**：`ai/auto-20261215-branchdock-stash-workflow`
- **验收执行时提交**：`0def547ad2d1ef5f00023fa799793e72eaf5e945`（`feat(standalone_products): 查看暂存工作并选择恢复到当前分支`）

## 前置条件核验

验收开始前执行：

```text
git status --short --branch
## ai/auto-20261215-branchdock-stash-workflow...origin/ai/auto-20261215-branchdock-stash-workflow
git rev-parse HEAD
0def547ad2d1ef5f00023fa799793e72eaf5e945
git rev-parse refs/remotes/origin/ai/auto-20261215-branchdock-stash-workflow
0def547ad2d1ef5f00023fa799793e72eaf5e945
```

本地 `HEAD` 与目标远端分支一致，`git status --short --branch` 无工作区改动；因此满足真实入口审查的前置条件。

## 真实入口与现场产物

实际执行入口为：

```bash
bash scripts/smoke_stash_workflow.sh
```

该入口真实转调 `scripts/smoke_stash_restore.sh`，构建 CLI、启动真实网页管理台和 Playwright 浏览器；临时仓库、工作区、截图与日志均写在仓库外。最近一次完整产物目录：

```text
/data/factory-tmp/auto-20261215-branchdock-stash-workflow/branchdock-stash-restore-artifacts/run.D70nZR
```

脚本最终输出：

```text
✓ CLI 按 OID 应用了多条暂存中的指定条目，并恢复暂存区/工作区版本；原暂存保留。
✓ 同名未跟踪文件导致 CLI 拒绝覆盖；原文件与目标状态未变，暂存保留。
✓ 网页完成目标工作区选择、当前改动预览、确认和成功应用；已有本地改动保留。
✓ 网页展示合并冲突；Git 未合并索引项与原暂存均保留。
```

## P0 验收矩阵

| 验收项 | 可核验记录 | 结果 |
| --- | --- | --- |
| CLI 暂存列表与差异预览 | `cli-stash-list-diff.txt` 含 `CLI staged/worktree` 文件及 `CLI worktree version` | 通过 |
| CLI 按 OID 恢复暂存区和工作区 | `cli-command.txt`、`cli-after/index.diff`、`cli-after/worktree.diff`；OID `36180842d1c411e2f3e64f43ed0a206725d013a2` 仍在 `cli-after/stashes` | 通过 |
| 同名未跟踪文件覆盖保护 | `collision-exit-code.txt` 为 `1`；`collision-before/status` 与 `collision-after/status` 一致；原文件内容未变 | 通过 |
| 网页选择目标工作区、预览、确认并恢复 | `web-actions.txt` 记录选择 `stash@{2}`、目标工作区及确认内容；`web-success-confirmation.png`、`web-success-result.png` 可复核 | 通过 |
| 网页恢复不破坏目标已有本地改动 | `web-actions.txt` 的成功结果含 `原暂存仍保留`；脚本对 `keep local edits.txt` 执行字节级 `cmp` | 通过 |
| 网页冲突现场可见且可继续人工处理 | `web-conflict-result.png`；`conflict-after/unmerged-index` 含 `conflict folder/shared file.txt` 的 stage 1/2/3；OID `ef65194eae0df48f558c2d85d1aec0bb4e43b80a` 仍在 `conflict-after/stashes` | 通过 |
| 原 stash 始终保留 | `cli-after/stashes`、`web-after/stashes`、`conflict-after/stashes` 均保留对应完整 OID | 通过 |

## 自动化验证

暂存高信号测试：

```bash
go test ./... -run 'TestE2EStashShelf|TestStash|TestApply' -count=1 -v
```

结果：`TestE2EStashShelf`、`TestStashSaveListApplyAndConflictKeepEntries`、`TestStashListIncludesChangesSavedOnlyInIndexParent`、`TestStashListUsesLiteralPathspecForGlobCharacters`、`TestApplyRefusesPreexistingTargetConflicts`、4 个网页 API/确认测试全部 `PASS`。

`.github/workflows/ci.yml` 中的 8 条命令均已逐条执行并退出码为 `0`：

| 命令 | 结果 |
| --- | --- |
| `test -z "$(gofmt -l .)"` | GREEN |
| `go vet ./...` | GREEN |
| `go test ./...` | GREEN |
| `bash scripts/smoke_branch_compare.sh` | GREEN |
| `go test ./... -run TestE2EWorktreeLifecycle -count=1 -v` | GREEN |
| `bash scripts/smoke_worktree_list.sh` | GREEN |
| `bash scripts/smoke_prune_merged_branches.sh` | GREEN |
| `go build ./...` | GREEN |

## 脱敏与秘密检查

- 冒烟脚本使用 `branchdock-smoke@example.invalid`，不使用真实账号、令牌或凭据。
- 临时仓库、工作区、截图和日志均位于 `/data/factory-tmp/...`，未写入源码或工作区产物。
- 已执行 `git diff --check`，无空白错误。
- 已对受 Git 跟踪的文本文件执行常见密钥模式扫描（AWS access key、私钥头、Bearer/token/password 等），无命中；扫描结果为 `0 matches`。

## 复核方式

在同一分支重新执行 `bash scripts/smoke_stash_workflow.sh`，读取脚本打印的新产物目录；再执行 `git rev-parse HEAD`、`git status --short --branch`，即可核对实际提交、HEAD 与工作区状态。原 stash 不会被自动删除，冲突场景会保留 Git 未合并索引供人工处理。
