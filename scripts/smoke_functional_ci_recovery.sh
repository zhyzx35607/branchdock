#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if [[ -z "${TMPDIR:-}" || ! -d "$TMPDIR" ]]; then
  printf '请先将 TMPDIR 设置为已存在的临时目录，例如：export TMPDIR="$PWD/.tmp/functional-ci-recovery" 并创建该目录。\n' >&2
  exit 2
fi
if ! command -v go >/dev/null 2>&1; then
  printf '功能 CI 回归检查需要 Go。\n' >&2
  exit 2
fi
if ! command -v git >/dev/null 2>&1; then
  printf '功能 CI 回归检查需要 Git。\n' >&2
  exit 2
fi

artifacts_dir="$repo_root/artifacts"
mkdir -p "$artifacts_dir"
log_file="$artifacts_dir/functional-ci-recovery.log"

(
  cd "$repo_root"
  printf '命令：go test ./internal/web -run ^TestReadOnlyWebAPIsDoNotRefreshWorktreeIndexes$ -count=1 -v\n'
  go test ./internal/web -run '^TestReadOnlyWebAPIsDoNotRefreshWorktreeIndexes$' -count=1 -v
  printf '\n命令：bash scripts/smoke_ci_recovery.sh\n'
  bash "$repo_root/scripts/smoke_ci_recovery.sh"
  printf '\n功能 CI 回归检查通过。\n'
) 2>&1 | tee "$log_file"

printf '功能 CI 回归日志已保存：artifacts/functional-ci-recovery.log\n'
