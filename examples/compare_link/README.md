# GitHub Compare 链接示例

该示例读取本地 Git 仓库的 GitHub 远程地址，并将两个分支名称编码为 Compare 链接。

在 Branchdock 仓库根目录执行下面的命令。脚本会创建临时仓库，提交 `main` 和 `feature/login` 两个分支，依次验证 SSH、HTTPS 和缺少远程地址的情况，最后自动清理临时仓库。所有操作均在本地执行，不会连接或推送到示例远程仓库。

```sh
repo_dir="$(mktemp -d "${TMPDIR:-/tmp}/branchdock-compare-example.XXXXXX")"
trap 'rm -rf "$repo_dir"' EXIT

git -C "$repo_dir" init --quiet --initial-branch=main
git -C "$repo_dir" config user.name "Branchdock Compare Example"
git -C "$repo_dir" config user.email "branchdock-example@example.invalid"
git -C "$repo_dir" config commit.gpgsign false

printf '共享基线内容\n' > "$repo_dir/readme.txt"
git -C "$repo_dir" add readme.txt
git -C "$repo_dir" commit --quiet -m '建立比较基线'

git -C "$repo_dir" switch --quiet -c feature/login
printf '登录功能审阅内容\n' > "$repo_dir/login.txt"
git -C "$repo_dir" add login.txt
git -C "$repo_dir" commit --quiet -m '新增登录功能'
git -C "$repo_dir" remote add origin git@github.com:octocat/branchdock-compare-example.git

go run ./examples/compare_link --repo "$repo_dir" --base main --target feature/login

git -C "$repo_dir" remote set-url origin https://github.com/octocat/branchdock-compare-example.git
go run ./examples/compare_link --repo "$repo_dir" --base main --target feature/login

git -C "$repo_dir" remote remove origin
go run . branch-diff --repo "$repo_dir" --base main --target feature/login
```

SSH 和 HTTPS 两次生成的链接相同，会将分支名称中的斜杠编码为 `%2F`。

```text
https://github.com/octocat/branchdock-compare-example/compare/main...feature%2Flogin
```

移除远程地址后，正式 CLI 仍正常显示本地审阅结果，并明确提示：

```text
仓库未配置远程仓库，无法生成 GitHub Compare 链接
```

对已有仓库运行时，可通过参数指定仓库目录和分支名称。

```sh
go run ./examples/compare_link --repo /path/to/repository --base main --target feature/login
```
