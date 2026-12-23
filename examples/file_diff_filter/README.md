# 按文件筛选分支差异

在 Branchdock 源码仓库根目录运行。需要 Bash、Git 2.41 或更高版本，以及用于构建 CLI 的 Go 1.22 或更高版本。

```sh
bash examples/file_diff_filter/check.sh
```

脚本在 `${TMPDIR:-/tmp}` 下创建临时目录，在其中构建正式 CLI，并用真实 Git 提交准备 `main` 和 `feature/file-filter`。指定 `BRANCHDOCK_BIN` 可使用已有的 CLI，例如 `BRANCHDOCK_BIN=/path/to/branchdock bash examples/file_diff_filter/check.sh`。脚本退出时清理临时仓库、补丁和构建产物。

`--file-path` 按路径片段筛选，重复值之间取并集。`--extension` 按扩展名筛选，也可重复指定并取并集。路径、扩展名和 `--type` 条件之间取交集。扩展名可带前导点且忽略大小写。`branch-review` 的 `--path` 用于指定仓库目录，是 `--repo` 的兼容别名。筛选变更文件仍使用 `--file-path`。

| 演练 | 预期结果 |
| --- | --- |
| `branch-diff --file-path src/ --file src/app.go` | 只列出修改的 `src/app.go`，并预览该文件的差异。 |
| `branch-diff --extension .YAML` | 只列出已删除的 `config/legacy.yaml`。 |
| `branch-review --path REPO --file-path docs/ --extension md --type docs` | 只列出新增的 `docs/guide.MD`，并显示当前分支的同步状态。 |
| `branch-diff --file-path src/ --file-path docs/ --extension go --extension .md --patch FILE` | `git apply --stat` 列出 `src/app.go` 和 `docs/guide.MD` 两个文件。 |
| `branch-diff --file-path no-such-file` | 显示无匹配文件的中文提示。 |
| 移除远程后再次筛选 `src/` | 显示缺少远程配置的原因，以及可复制的本地 Git 命令。 |

`branch-diff` 未指定 `--file-path` 或 `--extension` 时导出完整补丁；示例中的重复路径和扩展名只让补丁包含 `src/app.go` 与 `docs/guide.MD`。路径或扩展名均无匹配文件时，CLI 会显示中文提示。

有 GitHub 远程配置时，文件行会给出带文件锚点的 Compare 链接。脚本的远程地址仅用于生成链接。实际分享时，接收者需要能访问对应的 GitHub 仓库，待比较的分支也需要已推送到远程。演练全程在本地进行。
