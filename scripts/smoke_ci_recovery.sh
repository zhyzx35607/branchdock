#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if [[ -z "${TMPDIR:-}" || ! -d "$TMPDIR" ]]; then
  printf '请先将 TMPDIR 设置为已存在的临时目录，例如：export TMPDIR="$HOME/tmp" 并创建该目录。\n' >&2
  exit 2
fi
if ! command -v python3 >/dev/null 2>&1 || ! python3 -c 'from playwright.sync_api import sync_playwright' >/dev/null 2>&1; then
  printf '网页冒烟测试需要 Python 3 和 Playwright Python 包。\n' >&2
  exit 2
fi

artifacts_dir="$repo_root/artifacts"
mkdir -p "$artifacts_dir"
log_file="$artifacts_dir/ci-recovery-smoke.log"

printf '命令：bash scripts/smoke_ci_recovery.sh\n' > "$log_file"
bash "$repo_root/scripts/smoke_merge_preview.sh" 2>&1 | tee -a "$log_file"
cp "$log_file" "$artifacts_dir/merge-preview-smoke.log"
printf '冒烟日志已保存：artifacts/ci-recovery-smoke.log\n'
