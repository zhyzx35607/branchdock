#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-commit-locations.XXXXXX")"
artifact_dir="$repo_root/artifacts/commit-locations"
mkdir -p "$artifact_dir"

cleanup() {
  rm -rf "$temporary_dir"
  printf '临时 Git fixture 与构建产物已清理。\n' | tee -a "$artifact_dir/smoke.log"
}
trap cleanup EXIT

export GIT_OPTIONAL_LOCKS=0
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_AUTHOR_NAME='Branchdock 冒烟演练'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_AUTHOR_DATE='2026-12-14T12:00:00+02:00'
export GIT_COMMITTER_DATE="$GIT_AUTHOR_DATE"
export LC_ALL=C

SMOKE_REPO_ROOT="$repo_root" \
SMOKE_TEMPORARY_DIR="$temporary_dir" \
SMOKE_ARTIFACT_DIR="$artifact_dir" \
python3 - <<'PY'
import importlib.metadata
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import signal
import stat
import subprocess
import sys
import time
import traceback

from playwright.sync_api import expect, sync_playwright


root = Path(os.environ["SMOKE_REPO_ROOT"])
temporary = Path(os.environ["SMOKE_TEMPORARY_DIR"])
artifacts = Path(os.environ["SMOKE_ARTIFACT_DIR"])
repository = temporary / "fixture repo"
linked = temporary / "linked worktree with spaces"
detached = temporary / "detached worktree with spaces"
binary = temporary / "branchdock"
real_git = shutil.which("git")
server = None
browser = None
log_file = (artifacts / "smoke.log").open("w", encoding="utf-8")
replacements = {
    str(repository): "<演练主工作树>",
    str(linked): "<关联工作树 含空格>",
    str(detached): "<分离工作树 含空格>",
    str(temporary): "<临时目录>",
    str(root): "<项目目录>",
    os.environ["GIT_AUTHOR_EMAIL"]: "<测试邮箱>",
}


def redact(value):
    text = str(value)
    for source, replacement in sorted(replacements.items(), key=lambda item: -len(item[0])):
        text = text.replace(source, replacement)
    return text


def report(message):
    message = redact(message)
    print(message, flush=True)
    log_file.write(message + "\n")
    log_file.flush()


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def execute(arguments, *, cwd=None, environment=None, input_bytes=None, check=True):
    result = subprocess.run(
        [str(argument) for argument in arguments],
        cwd=cwd,
        env=environment,
        input=input_bytes,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    if check and result.returncode:
        raise RuntimeError(
            "命令失败：" + " ".join(str(argument) for argument in arguments)
            + "\n" + result.stderr.decode("utf-8", errors="replace")
        )
    return result


def git(worktree, *arguments, input_bytes=None, index_path=None):
    environment = {**os.environ, "GIT_OPTIONAL_LOCKS": "0", "GIT_ALLOW_PROTOCOL": ""}
    if index_path is not None:
        environment["GIT_INDEX_FILE"] = str(index_path)
    return execute(
        [real_git, "--no-optional-locks", "-C", worktree, *arguments],
        environment=environment,
        input_bytes=input_bytes,
    ).stdout


def git_text(worktree, *arguments):
    return git(worktree, *arguments).decode("utf-8").strip()


def write_json(name, value):
    content = redact(json.dumps(value, ensure_ascii=False, sort_keys=True, indent=2)) + "\n"
    (artifacts / name).write_text(content, encoding="utf-8")


def worktree_files(worktree):
    entries = {}
    for current, directories, filenames in os.walk(worktree, followlinks=False):
        if Path(current) == worktree:
            directories[:] = [name for name in directories if name != ".git"]
            filenames = [name for name in filenames if name != ".git"]
        for name in sorted(directories + filenames):
            path = Path(current) / name
            metadata = path.lstat()
            relative = str(path.relative_to(worktree))
            mode = stat.S_IMODE(metadata.st_mode)
            if path.is_symlink():
                entries[relative] = ("symlink", mode, os.readlink(path))
            elif path.is_file():
                entries[relative] = ("file", mode, path.read_bytes())
            elif path.is_dir():
                entries[relative] = ("directory", mode)
            else:
                entries[relative] = ("other", mode)
    return entries


def git_path(worktree, name):
    path = Path(git_text(worktree, "rev-parse", "--git-path", name))
    return path if path.is_absolute() else worktree / path


worktrees = [repository, linked, detached]
snapshots = 0


def capture_state(label):
    global snapshots
    snapshots += 1
    destination = temporary / "snapshots" / (str(snapshots) + "-" + label)
    destination.mkdir(parents=True)
    state = {}
    for number, worktree in enumerate(worktrees):
        index_file = git_path(worktree, "index")
        index_metadata = index_file.stat()
        index_bytes = index_file.read_bytes()
        index_copy = destination / (str(number) + "-index.bin")
        index_copy.write_bytes(index_bytes)
        state[str(worktree)] = {
            "原始索引字节": index_bytes,
            "原始索引mtime_ns": index_metadata.st_mtime_ns,
            "原始HEAD": git_path(worktree, "HEAD").read_bytes(),
            "HEAD提交": git(worktree, "rev-parse", "HEAD"),
            "全部引用": git(worktree, "for-each-ref", "--sort=refname", "--format=%(refname)%00%(objectname)%00%(symref)"),
            "工作树状态": git(worktree, "status", "--porcelain=v2", "-z", "--untracked-files=all"),
            "已暂存差异": git(worktree, "diff", "--cached", "--binary", "--no-ext-diff", "--", index_path=index_copy),
            "未暂存差异": git(worktree, "diff", "--binary", "--no-ext-diff", "--", index_path=index_copy),
            "工作树原始文件": worktree_files(worktree),
        }
        require(git_path(worktree, "index").read_bytes() == index_bytes, "快照命令自身改写了索引")
    state["关联工作树清单"] = git(repository, "worktree", "list", "--porcelain", "-z")
    return state


def assert_unchanged(before, label):
    after = capture_state(label)
    for worktree in worktrees:
        for component, previous in before[str(worktree)].items():
            require(previous == after[str(worktree)][component], f"{label} 改变了 {worktree} 的{component}")
    require(before["关联工作树清单"] == after["关联工作树清单"], label + " 改变了关联工作树清单")
    report(f"  ✓ {label}：三个工作树原始索引逐字节、HEAD、全部引用、状态、暂存差异和文件字节均未变化")


def oracle(commit):
    records = git_text(
        repository, "for-each-ref", "--contains=" + commit,
        "--sort=refname", "--format=%(refname)%00%(symref)",
        "refs/heads/", "refs/remotes/", "refs/tags/",
    )
    result = {"commit": commit, "local_branches": [], "remote_branches": [], "tags": []}
    branch_paths = {}
    for worktree in worktrees:
        branch = execute([real_git, "-C", worktree, "symbolic-ref", "--quiet", "--short", "HEAD"], check=False)
        if branch.returncode == 0:
            branch_paths.setdefault(branch.stdout.decode().strip(), []).append(str(worktree.resolve()))
    for record in records.splitlines():
        name, symbolic = record.split("\x00", 1)
        if symbolic:
            continue
        if name.startswith("refs/heads/"):
            branch = name.removeprefix("refs/heads/")
            result["local_branches"].append({"name": branch, "worktree_paths": sorted(branch_paths.get(branch, []))})
        elif name.startswith("refs/remotes/"):
            result["remote_branches"].append({"name": name.removeprefix("refs/remotes/"), "worktree_paths": []})
        elif name.startswith("refs/tags/"):
            result["tags"].append(name.removeprefix("refs/tags/"))
    commands = [
        ("本地分支", ["branch", "--contains", commit, "--format=%(refname:short)", "--sort=refname"]),
        ("远端分支", ["branch", "-r", "--contains", commit, "--format=%(refname:short)%00%(symref)", "--sort=refname"]),
        ("标签", ["tag", "--contains", commit, "--sort=refname"]),
    ]
    outputs = {}
    transcript = []
    for label, arguments in commands:
        output = git_text(repository, *arguments)
        outputs[label] = output
        transcript.extend(["$ git " + " ".join(arguments), output.replace("\x00", " | "), ""])
    local_names = outputs["本地分支"].splitlines()
    remote_names = [name for name, symbolic in (record.split("\x00", 1) for record in outputs["远端分支"].splitlines()) if not symbolic]
    require(local_names == [branch["name"] for branch in result["local_branches"]], "git branch --contains 与 for-each-ref 不一致")
    require(remote_names == [branch["name"] for branch in result["remote_branches"]], "git branch -r --contains 与 for-each-ref 不一致")
    require(outputs["标签"].splitlines() == result["tags"], "git tag --contains 与 for-each-ref 不一致")
    (artifacts / "git-oracle.txt").write_text(redact("\n".join(transcript)), encoding="utf-8")
    report("Git 原生命令对照：\n" + "\n".join(transcript).strip())
    return result


def application_environment():
    environment = {**os.environ, "GIT_ALLOW_PROTOCOL": "", "GIT_NO_LAZY_FETCH": "1"}
    environment.pop("GIT_OPTIONAL_LOCKS", None)
    environment["PATH"] = str(temporary / "audit-bin") + os.pathsep + environment["PATH"]
    environment["BRANCHDOCK_SMOKE_REAL_GIT"] = real_git
    environment["BRANCHDOCK_SMOKE_GIT_AUDIT"] = str(temporary / "git-audit.jsonl")
    return environment


def check_cli(label, worktree, commit, expected):
    before = capture_state("before-" + label)
    command = [binary, "commit-locations", "--repo", worktree, "--commit", commit, "--json"]
    result = execute(command, environment=application_environment())
    require(not result.stderr, label + " 输出了非预期 stderr")
    actual = json.loads(result.stdout)
    require(actual == expected, label + " 与 git for-each-ref --contains oracle 不一致")
    assert_unchanged(before, label)
    write_json(label + ".json", actual)
    report("命令：" + " ".join(str(argument) for argument in command))
    report(result.stdout.decode("utf-8").strip())


def check_cli_invalid(label, worktree):
    before = capture_state("before-" + label)
    invalid_message = "提交编号必须是完整或至少 4 位的十六进制提交哈希，不接受分支名或修订表达式"
    command = [binary, "commit-locations", "--repo", worktree, "--commit", "not-a-commit"]
    result = execute(command, environment=application_environment(), check=False)
    stderr = result.stderr.decode("utf-8")
    require(result.returncode != 0, label + " 接受了无效提交编号")
    require(invalid_message in stderr, label + " 未显示预期的无效提交提示：" + stderr)
    assert_unchanged(before, label)
    report("CLI 无效提交提示：" + invalid_message)


def stop_server():
    if server is None:
        return
    if server.poll() is None:
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
            server.wait(timeout=5)
    require(server.poll() is not None, "网页服务未退出")


def interrupted(signum, frame):
    raise SystemExit("冒烟演练收到中断信号")


signal.signal(signal.SIGTERM, interrupted)

try:
    report("提交去向真实 Git fixture、CLI 与浏览器冒烟演练")
    report("Git 环境：" + execute([real_git, "--version"]).stdout.decode().strip())
    report("Go 环境：" + execute(["go", "version"]).stdout.decode().strip())
    report("Python 环境：" + sys.version.split()[0])
    report("Playwright 环境：" + importlib.metadata.version("playwright"))
    report("快照 Git 命令使用 GIT_OPTIONAL_LOCKS=0，diff 使用索引副本；CLI 与服务器不预设该变量，避免掩盖应用写索引。")
    execute(["go", "build", "-o", binary, "."], cwd=root, environment={**os.environ, "GOPROXY": "off", "GOSUMDB": "off"})
    repository.mkdir()
    git(repository, "init", "--quiet", "--initial-branch=main")
    git(repository, "config", "core.hooksPath", "/dev/null")
    git(repository, "config", "protocol.allow", "never")
    git(repository, "config", "remote.origin.url", "https://example.invalid/branchdock-smoke.git")
    for filename in ["base.txt", "staged.txt", "unstaged.txt", "observed.txt"]:
        (repository / filename).write_text("公开冒烟演练基线\n", encoding="utf-8")
    git(repository, "add", ".")
    git(repository, "commit", "--quiet", "-m", "冒烟演练：建立基线")
    base = git_text(repository, "rev-parse", "HEAD")
    git(repository, "switch", "--quiet", "--create", "release")
    (repository / "target.txt").write_text("公开冒烟演练目标补丁\n", encoding="utf-8")
    git(repository, "add", "target.txt")
    git(repository, "commit", "--quiet", "-m", "冒烟演练：添加目标提交")
    target = git_text(repository, "rev-parse", "HEAD")
    git(repository, "branch", "feature/review", target)
    git(repository, "tag", "release/target", target)
    git(repository, "tag", "--annotate", "release/annotated", "--message", "冒烟演练：注释标签", target)
    git(repository, "tag", "release/ancestor", base)
    git(repository, "update-ref", "refs/remotes/origin/release", target)
    git(repository, "update-ref", "refs/remotes/origin/older", base)
    git(repository, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release")
    (repository / "release.txt").write_text("公开冒烟演练后续提交\n", encoding="utf-8")
    git(repository, "add", "release.txt")
    git(repository, "commit", "--quiet", "-m", "冒烟演练：推进发布分支")
    git(repository, "tag", "release/descendant", "HEAD")
    git(repository, "switch", "--quiet", "--create", "patch-copy", base)
    (repository / "independent.txt").write_text("公开冒烟演练独立历史\n", encoding="utf-8")
    git(repository, "add", "independent.txt")
    git(repository, "commit", "--quiet", "-m", "冒烟演练：建立独立历史")
    git(repository, "cherry-pick", "--quiet", target)
    cherry_pick = git_text(repository, "rev-parse", "HEAD")
    require(cherry_pick != target, "cherry-pick fixture 没有生成不同哈希")
    patch_ids = []
    for commit in [target, cherry_pick]:
        patch = git(repository, "show", "--pretty=format:", commit)
        patch_ids.append(git(repository, "patch-id", "--stable", input_bytes=patch).split()[0])
    require(patch_ids[0] == patch_ids[1], "cherry-pick fixture 不是真正的 patch 等价提交")
    git(repository, "update-ref", "refs/remotes/origin/patch-copy", cherry_pick)
    git(repository, "tag", "release/patch-copy", cherry_pick)
    git(repository, "switch", "--quiet", "main")
    git(repository, "worktree", "add", "--quiet", str(linked), "feature/review")
    git(repository, "worktree", "add", "--quiet", "--detach", str(detached), base)
    for worktree in worktrees:
        (worktree / "staged.txt").write_text("公开冒烟演练已暂存修改\n", encoding="utf-8")
        git(worktree, "add", "staged.txt")
        (worktree / "unstaged.txt").write_text("公开冒烟演练未暂存修改\n", encoding="utf-8")
        (worktree / "untracked.txt").write_text("公开冒烟演练未跟踪文件\n", encoding="utf-8")
        observed = worktree / "observed.txt"
        metadata = observed.stat()
        os.utime(observed, ns=(metadata.st_atime_ns, metadata.st_mtime_ns + 2_000_000_000))
        status_output = git_text(worktree, "status", "--porcelain=v1", "--untracked-files=all")
        for expected_status in ["M  staged.txt", " M unstaged.txt", "?? untracked.txt"]:
            require(expected_status in status_output, "fixture 缺少预期脏状态：" + expected_status)
    expected = oracle(target)
    require([branch["name"] for branch in expected["local_branches"]] == ["feature/review", "release"], "oracle 本地分支不符合 fixture")
    require([branch["name"] for branch in expected["remote_branches"]] == ["origin/release"], "oracle 没有过滤远端别名或不同历史")
    require(expected["tags"] == ["release/annotated", "release/descendant", "release/target"], "oracle 标签不符合 fixture")
    write_json("git-oracle.json", expected)
    report("Git oracle：for-each-ref --contains；符号远端 HEAD 已排除；不同哈希但 patch 等价的 cherry-pick 已排除。")
    report("三个工作树均有已暂存、未暂存、未跟踪改动；另保留内容相同但 stat 过期的文件以检测索引刷新。")
    audit_bin = temporary / "audit-bin"
    audit_bin.mkdir()
    audit_wrapper = audit_bin / "git"
    audit_wrapper.write_text(
        "#!/usr/bin/env python3\n"
        "import json, os, sys\n"
        "with open(os.environ['BRANCHDOCK_SMOKE_GIT_AUDIT'], 'a', encoding='utf-8') as output:\n"
        "    output.write(json.dumps(sys.argv[1:], ensure_ascii=False) + '\\n')\n"
        "os.execv(os.environ['BRANCHDOCK_SMOKE_REAL_GIT'], ['git', *sys.argv[1:]])\n",
        encoding="utf-8",
    )
    audit_wrapper.chmod(0o755)
    initial = capture_state("initial")
    check_cli("cli-full", repository, target, expected)
    check_cli("cli-abbreviated", repository, target[:10], expected)
    check_cli_invalid("cli-invalid-commit", repository)
    check_cli("cli-linked-worktree", linked, target[:10], expected)
    before_human = capture_state("before-cli-human")
    human = execute([binary, "commit-locations", "--repo", repository, "--commit", target], environment=application_environment())
    human_text = human.stdout.decode("utf-8")
    for expected_text in [target, "本地分支", "远端", "标签", "feature/review", str(linked), "不联网", "cherry-pick"]:
        require(expected_text in human_text, "中文 CLI 输出缺少：" + expected_text)
    (artifacts / "cli-human.txt").write_text(redact(human_text), encoding="utf-8")
    report("中文 CLI 实际输出：\n" + human_text.strip())
    assert_unchanged(before_human, "cli-human")
    before_browser = capture_state("before-browser")
    server_log = (temporary / "server.log").open("w", encoding="utf-8")
    server = subprocess.Popen(
        [str(binary), "serve", "--repo", str(repository), "--addr", "127.0.0.1:0"],
        env=application_environment(), stdout=subprocess.PIPE, stderr=server_log, text=True, bufsize=1,
    )
    selector = selectors.DefaultSelector()
    selector.register(server.stdout, selectors.EVENT_READ)
    server_url = None
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        require(server.poll() is None, "网页服务器提前退出")
        if not selector.select(timeout=max(0, deadline - time.monotonic())):
            break
        line = server.stdout.readline()
        match = re.search(r"网页管理台已启动：(http://\S+)", line)
        if match:
            server_url = match.group(1)
            break
    selector.close()
    require(server_url, "网页服务器启动超时")
    replacements[server_url] = "<本机服务>"
    with sync_playwright() as playwright:
        expect.set_options(timeout=90000)
        browser = playwright.chromium.launch(headless=True)
        report("浏览器环境：Chromium " + browser.version)
        context = browser.new_context(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
        page = context.new_page()
        page.set_default_timeout(90000)
        page_errors = []
        console_errors = []
        server_errors = []
        external_requests = []
        location_responses = []
        pick_branch_responses = []
        page.on("pageerror", lambda error: page_errors.append(str(error)))

        def capture_console(message):
            if message.type != "error":
                return
            console_errors.append({"text": message.text, "url": message.location.get("url", "")})

        page.on("console", capture_console)
        page.on("response", lambda response: server_errors.append(f"{response.status} {response.url}") if response.status >= 500 else None)

        def restrict_requests(route):
            if route.request.url.startswith(server_url + "/") or route.request.url == server_url:
                route.continue_()
            else:
                external_requests.append(route.request.url)
                route.abort()

        context.route("**/*", restrict_requests)
        with page.expect_response(lambda response: response.url == server_url + "/api/worktrees") as received_worktrees:
            page.goto(server_url, wait_until="domcontentloaded")
        worktree_response = received_worktrees.value
        require(worktree_response.status == 200, "工作区列表请求失败：" + worktree_response.text())
        require(
            any(worktree["path"] == str(repository) and worktree["is_main"] for worktree in worktree_response.json()),
            "网页工作区列表没有演练主工作树：" + worktree_response.text(),
        )
        main_card = page.locator("article.worktree").filter(has=page.locator(".worktree-title", has_text="主工作区"))
        expect(main_card).to_have_count(1)
        before_pick_panel = capture_state("before-pick-panel")
        with page.expect_response(lambda response: "/api/worktrees/pick/status?" in response.url) as received_pick_status:
            with page.expect_response(lambda response: "/api/worktrees/pick/branches?" in response.url) as received_branches:
                main_card.get_by_role("button", name="挑选提交", exact=True).click()
        pick_status_response = received_pick_status.value
        require(pick_status_response.status == 200, "挑选提交状态请求失败：" + pick_status_response.text())
        pick_status = pick_status_response.json()
        require(pick_status.get("pending") is False, "干净 fixture 意外检测到待完成挑选：" + pick_status_response.text())
        branch_response = received_branches.value
        pick_branch_responses.append({"status": branch_response.status, "url": branch_response.url, "body": branch_response.text()})
        require(branch_response.status == 200, "挑选提交来源分支请求失败：" + json.dumps(pick_branch_responses, ensure_ascii=False))
        require("release" in branch_response.json(), "来源分支 API 没有 release：" + json.dumps(pick_branch_responses, ensure_ascii=False))
        branch_selector = page.locator("#pick-branch")
        expect(branch_selector.locator('option[value="release"]')).to_have_count(1)
        options = branch_selector.locator("option").evaluate_all("elements => elements.map(element => ({value: element.value, text: element.textContent}))")
        require(
            any(option["value"] == "release" for option in options),
            "挑选提交分支选项中没有 release："
            + json.dumps({"options": options, "responses": pick_branch_responses, "message": page.locator("#pick-message").inner_text(), "commits": page.locator("#pick-commits").inner_text()}, ensure_ascii=False),
        )
        require(page.locator("#pick-status").inner_text().strip() == "", "没有待处理挑选时仍显示状态警告")
        with page.expect_response(lambda response: "/api/worktrees/pick/commits?" in response.url and "branch=release" in response.url) as received_commits:
            branch_selector.select_option("release")
        commit_response = received_commits.value
        require(commit_response.status == 200, "挑选提交列表请求失败：" + commit_response.text())
        commits = commit_response.json()
        require(any(commit.get("hash") == target for commit in commits), "来源提交 API 没有目标提交：" + commit_response.text())
        details_button = page.locator(f'button[data-commit-locations="{target}"]')
        expect(details_button).to_have_count(1)
        expect(details_button).to_have_text("查看提交去向")
        target_card = details_button.locator("xpath=ancestor::article[contains(concat(' ', normalize-space(@class), ' '), ' pick-card ')]")
        expect(target_card).to_have_count(1)
        expect(target_card).to_contain_text("冒烟演练：添加目标提交")
        assert_unchanged(before_pick_panel, "浏览器挑选面板加载状态、分支和提交（含索引字节与mtime）")
        target_card.screenshot(path=str(artifacts / "browser-entry.png"), animations="disabled")
        with page.expect_response(lambda response: "/api/worktrees/commit-locations?" in response.url) as received:
            details_button.click()
        response = received.value
        require(response.status == 200, "从提交详情进入查询时 HTTP 状态不是 200")
        actual_response = response.json()
        require(actual_response == expected, "浏览器 HTTP 结果与 Git oracle 不一致")
        location_responses.append(actual_response)
        section = page.locator("#commit-locations-section")
        expect(section).to_be_visible()
        expect(page.locator("#commit-locations-resolved code")).to_have_text(target)

        def read_dom():
            result = {"commit": page.locator("#commit-locations-resolved code").inner_text(), "local_branches": [], "remote_branches": [], "tags": []}
            for kind, field in [("local", "local_branches"), ("remote", "remote_branches")]:
                rows = page.locator(f'[data-commit-locations-group="{kind}"] li[data-commit-location-kind="{kind}"]')
                for number in range(rows.count()):
                    row = rows.nth(number)
                    paths = [text.removeprefix("工作树目录：") for text in row.locator("[data-commit-location-worktree]").all_text_contents()]
                    result[field].append({"name": row.locator("code").first.inner_text(), "worktree_paths": paths})
            result["tags"] = page.locator('[data-commit-locations-group="tag"] li[data-commit-location-kind="tag"] code').all_text_contents()
            return result

        actual_dom = read_dom()
        require(actual_dom == expected, "浏览器实际渲染内容与 Git oracle 不一致")
        write_json("browser-dom.json", actual_dom)
        page.locator("#commit-locations-commit").fill(target[:10])
        with page.expect_response(lambda response: "/api/worktrees/commit-locations?" in response.url) as received_abbreviation:
            page.locator("#commit-locations-form").get_by_role("button", name="查询去向", exact=True).click()
        require(received_abbreviation.value.status == 200, "网页缩写哈希查询失败")
        require(received_abbreviation.value.json() == expected, "网页缩写哈希没有解析为完整提交")
        expect(page.locator("#commit-locations-resolved code")).to_have_text(target)
        require(read_dom() == expected, "网页缩写哈希的渲染结果错误")
        section_text = section.inner_text()
        for notice in ["祖先", "cherry-pick", "本地缓存", "不联网", "不切换", "不修改"]:
            require(notice in section_text, "网页缺少只读或祖先关系说明：" + notice)
        page.locator("#commit-locations-commit").fill("not-a-commit")
        with page.expect_response(lambda response: "/api/worktrees/commit-locations?" in response.url) as received_invalid:
            page.locator("#commit-locations-form").get_by_role("button", name="查询去向", exact=True).click()
        invalid_response = received_invalid.value
        require(invalid_response.status == 400, "网页无效提交编号没有返回 HTTP 400")
        invalid_message = invalid_response.json().get("error", "")
        require(
            invalid_message == "提交编号必须是完整或至少 4 位的十六进制提交哈希，不接受分支名或修订表达式",
            "网页无效提交编号返回了意外错误提示：" + invalid_message,
        )
        expect(page.locator("#commit-locations-message")).to_have_text(invalid_message)
        require(not page.locator("#commit-locations-result").inner_text(), "网页无效提交查询仍显示陈旧结果")
        report("网页无效提交提示：" + invalid_message)
        page.evaluate(
            """replacements => {
              const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
              while (walker.nextNode()) {
                for (const [source, replacement] of replacements) {
                  walker.currentNode.nodeValue = walker.currentNode.nodeValue.split(source).join(replacement);
                }
              }
            }""",
            sorted(replacements.items(), key=lambda item: -len(item[0])),
        )
        visible_text = page.locator("body").inner_text()
        for sensitive in [str(temporary), str(root), os.environ["GIT_AUTHOR_EMAIL"]]:
            require(sensitive not in visible_text, "截图脱敏后仍包含敏感标识")
        section.screenshot(path=str(artifacts / "browser-result.png"), animations="disabled")
        page.wait_for_load_state("networkidle")
        require(not page_errors, "浏览器 pageerror：" + "; ".join(page_errors))
        expected_http_400_console_errors = [
            error
            for error in console_errors
            if error["text"] == "Failed to load resource: the server responded with a status of 400 (Bad Request)"
            and error["url"] == invalid_response.url
        ]
        unexpected_console_errors = [error for error in console_errors if error not in expected_http_400_console_errors]
        require(not unexpected_console_errors, "浏览器 console error：" + json.dumps(unexpected_console_errors, ensure_ascii=False))
        require(len(expected_http_400_console_errors) <= 1, "无效查询产生多条 HTTP 400 浏览器网络提示")
        require(not server_errors, "浏览器 HTTP 5xx：" + "; ".join(server_errors))
        require(not external_requests, "浏览器尝试访问外部地址：" + "; ".join(external_requests))
        report("  ✓ 浏览器：主工作区 → 挑选提交 → release → 目标提交详情 → 完整/缩写哈希分类与错误提示")
        report("  ✓ 网页实际 DOM 与 Git oracle 相同，含分支、标签、工作树和缓存远端说明；pageerror=0、应用 console error=0、HTTP 5xx=0、外部请求=0")
        context.close()
        browser.close()
        browser = None
    stop_server()
    server_log.close()
    assert_unchanged(before_browser, "完整浏览器流程（服务器未预设可选锁环境）")
    assert_unchanged(initial, "全部 CLI 与网页查询")
    forbidden = {"fetch", "pull", "push", "clone", "ls-remote", "send-pack", "receive-pack", "checkout", "switch", "add", "commit", "reset", "update-index", "update-ref", "write-tree", "read-tree", "cherry-pick", "apply", "rebase", "merge", "revert", "clean"}
    audit = [json.loads(line) for line in (temporary / "git-audit.jsonl").read_text(encoding="utf-8").splitlines()]
    for arguments in audit:
        require(not forbidden.intersection(arguments), "只读查询调用了联网或写入 Git 命令：" + " ".join(arguments))
    write_json("git-command-audit.json", audit)
    report(f"  ✓ Git 子命令审计：{len(audit)} 次调用，没有联网、切换分支、提交或索引写入命令")
    report("  ✓ 网页服务已退出；公开截图与日志均已脱敏；未执行提交或推送")
    report("commit-locations CLI 与真实浏览器冒烟测试通过。")
except BaseException:
    report("冒烟测试失败：\n" + traceback.format_exc())
    raise SystemExit(1)
finally:
    if browser is not None:
        try:
            browser.close()
        except Exception:
            pass
    stop_server()
    log_file.close()
PY
