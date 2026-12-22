# 离线审阅报告浏览器红灯取证

## 失败复现

- 基线提交：`98e59ede45c9a72b278b5ffc4c340269a298111c`，`feat(standalone_products): 将当前分支审阅导出为可离线查看的 HTML 报告 (Closes #139)`。
- 原始失败命令（与 `.github/workflows/ci.yml` 中的 `run` 一致）：`go run ./scripts/smoke_branchdock_offline_review/main.go`。复现时设置 `TMPDIR=/data/factory-tmp/auto-20261222-branchdock-offline-browser-ci-repair`，使用 `/usr/bin/google-chrome`。
- 该基线命令完整输出见 `offline-review-baseline-replay.log`，退出码为 `1`。Chrome 因临时目录导致 Unix socket 路径过长而中止（`Socket path too long`）。

## 修复验证

- 修复代码提交：`3ed389370ff2040ba2b1bd53c8ee955ec49faae3`，`fix: 修复离线审阅报告浏览器临时路径过长`。
- 在同一长 `TMPDIR` 下重跑同一命令，指定 `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH=/usr/bin/google-chrome`；完整输出见 `offline-review-fixed-replay.log`，退出码为 `0`。
- 测试脚本创建隔离的真实 Git 仓库并生成多条提交，先由真实 Chrome 下载报告，再停止 WebUI，最后由同一浏览器通过 `file://` 打开。离线校验覆盖提交摘要、文件目录、差异内容、恶意 HTML 转义，并确认没有 HTTP(S) 请求。
- `offline-review-file-url.png` 是上述离线 `file://` 页面由真实 Chrome 实际保存的截图（1280 × 1522）。

## 必需检查与日志范围

- `ci-local-all-commands.log` 记录了提交 `3ed389370ff2040ba2b1bd53c8ee955ec49faae3` 上 `.github/workflows/ci.yml` 的全部 `run` 命令及输出，各步骤退出码均为 `0`，结尾为 `OVERALL_STATUS=GREEN`。
- 此处的失败与成功日志是本地对原始命令的完整复现记录，不冒充 GitHub Actions 远端运行日志。采集时 `gh auth status` 显示未登录，因此无法取得或核验远端失败运行的原始日志。
- 本说明、截图和日志用于补充审阅证据；源代码修复及对应必需检查记录在上述修复提交中。
