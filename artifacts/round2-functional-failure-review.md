# Round 2 功能测试失败复核

复核日期：2026-12-27。范围是补充两次近期“功能测试”失败运行的可核验证据；不以推测填补缺失的 Actions 首错。

## 历史运行

| Actions run | job | `head_sha` | 失败入口 | 首个有效异常 |
| --- | --- | --- | --- | --- |
| `51227736973` | `158233237167` | `a1dfdcd8ca1d7a5b57ed2b86d8c12c432a2eb10d` | 功能测试：`go test ./...` | 无法核实；可见摘要只有 `Process completed with exit code 1`，没有测试名、断言或堆栈。 |
| `51237635662` | `158266070452` | `fb922dc9eeb0b4f16cf50addbcf8f10fad6ca951` | 功能测试：`go test ./...` | 无法核实；可见摘要只有 `Process completed with exit code 1`，没有测试名、断言或堆栈。 |

尝试读取两次 run/job 的 GitHub API 日志均返回 HTTP `403`（匿名 API rate limit 已耗尽）；本地 `gh auth status` 显示未登录。因而没有原始日志可用于确认首个有效异常。上述退出码是流程摘要，不是根因；`go.sum` 缓存提示、checkout 收尾退出码等信息也不能替代失败步骤中的首错。未猜测异常，也未声称存在对应的源码修复。

## 复现与结论

- 在两个失败 `head_sha` 的 detached worktree 上分别重跑同一命令 `go test ./...`，均退出 `0`；逐包结果见 `artifacts/recent-functional-failures-replay.log`。
- 当前基线 `8e5380f18e1317bf12282fb6f05f54d10fa169ba` 按 `.github/workflows/ci.yml` 顺序执行全部 29 条 `run` 命令，最终 `29/29` 通过。第 7 条 pip 安装先被宿主机 PEP 668 限制；在本地虚拟环境内原样重跑该命令通过，之后全部步骤通过。
- 因历史首错无法取回，无法诚实给出其“最小修复”；当前代码对同一功能测试入口未复现失败，现有证据不支持增加任何源码修复。

**结论与修复范围不变：**本轮只补充失败运行信息和复测证据，不调整原功能结论，不扩大源代码修复范围。若评审需要历史根因及最小修复判断，必须先取得对应 Actions 原始日志或可见测试诊断。
