#!/usr/bin/env python3
"""用隔离的真实工作树、正式 CLI/API 与 Chromium 验证合并预览只读。"""

from __future__ import annotations

import hashlib
import json
import os
import shlex
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path
from typing import Any
from urllib.error import HTTPError, URLError
from urllib.parse import parse_qs, quote, quote_plus, urlencode, urlsplit
from urllib.request import urlopen


ENDPOINT = "/api/worktrees/merge-preview-by-path"
NO_COMMON_BASE = "无法预测合并结果：来源和目标提交没有共同祖先，无法按普通分支合并规则计算冲突"
SCENARIOS = (
    ("auto-merge", "auto-source", "auto-target", "可自动合并"),
    ("conflict", "conflict-source", "conflict-target", "存在冲突"),
    ("unpredictable", "unrelated", "conflict-target", None),
    ("fast-forward", "auto-source", "main", "可快进"),
    ("no-merge", "main", "auto-target", "无需合并"),
)


def require(condition: bool, message: str) -> None:
    if not condition:
        raise AssertionError(message)


class Smoke:
    def __init__(self, root: Path, temporary: Path):
        self.root = root
        self.temporary = temporary
        self.artifacts = root / "artifacts/worktree-merge-preview"
        self.artifacts.mkdir(parents=True, exist_ok=True)
        for artifact in self.artifacts.iterdir():
            if artifact.name.startswith(("clean-", "dirty-", "smoke-")) or artifact.name in (
                "commands.log", "server.log",
            ):
                artifact.unlink()
        self.replacements = {str(temporary): "<TEMP_ROOT>", str(root): "<SOURCE_ROOT>"}
        self.environment = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
        self.environment.update({
            "GIT_AUTHOR_NAME": "Branchdock Merge Preview Smoke",
            "GIT_COMMITTER_NAME": "Branchdock Merge Preview Smoke",
            "GIT_AUTHOR_EMAIL": "branchdock-merge-preview@example.invalid",
            "GIT_COMMITTER_EMAIL": "branchdock-merge-preview@example.invalid",
            "GIT_AUTHOR_DATE": "2024-01-01T00:00:00Z",
            "GIT_COMMITTER_DATE": "2024-01-01T00:00:00Z",
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_OPTIONAL_LOCKS": "0",
            "GIT_TERMINAL_PROMPT": "0",
            "LC_ALL": "C.UTF-8",
            "TZ": "UTC",
        })
        self.paths = {label: temporary / (label + " worktree") for label in (
            "main", "auto-source", "auto-target", "conflict-source", "conflict-target", "unrelated",
        )}
        self.branches = {label: "main" if label == "main" else "smoke/" + label for label in self.paths}

    def redact(self, text: str) -> str:
        for source, replacement in self.replacements.items():
            for variant in (quote(source, safe=""), quote_plus(source, safe=""), source):
                text = text.replace(variant, replacement)
        return text

    def record(self, text: str) -> None:
        with (self.artifacts / "commands.log").open("a", encoding="utf-8") as stream:
            stream.write(self.redact(text).replace("\0", "\\0") + "\n")

    def save(self, name: str, payload: Any) -> None:
        text = json.dumps(payload, ensure_ascii=False, indent=2) + "\n"
        (self.artifacts / name).write_text(self.redact(text), encoding="utf-8")

    def run(self, arguments: list[str | Path], *, cwd: Path | None = None, check: bool = True) -> subprocess.CompletedProcess[bytes]:
        command = [str(argument) for argument in arguments]
        self.record(f"$ (cd {shlex.quote(str(cwd or self.root))} && {shlex.join(command)})")
        try:
            result = subprocess.run(command, cwd=cwd or self.root, env=self.environment,
                                    capture_output=True, timeout=120, check=False)
        except subprocess.TimeoutExpired as error:
            self.record(f"TIMEOUT\nstdout:\n{(error.stdout or b'').decode(errors='replace')}\nstderr:\n{(error.stderr or b'').decode(errors='replace')}")
            raise
        self.record(f"exit_code={result.returncode}\nstdout:\n{result.stdout.decode(errors='replace')}\nstderr:\n{result.stderr.decode(errors='replace')}")
        require(not check or result.returncode == 0, f"命令失败：{shlex.join(command)}")
        return result

    def git(self, label: str, *arguments: str) -> bytes:
        return self.run(["git", "--no-optional-locks", "-C", self.paths[label], *arguments]).stdout

    def fixture(self) -> dict[str, str]:
        self.run(["git", "init", "--quiet", "--initial-branch=main", self.paths["main"]])
        for key, value in (("core.hooksPath", os.devnull), ("core.autocrlf", "false"), ("commit.gpgsign", "false")):
            self.git("main", "config", key, value)
        self.commit("main", "conflict.txt", "base\n")
        for label, filename, content in (
            ("auto-source", "source-only.txt", "source addition\n"),
            ("auto-target", "target-only.txt", "target addition\n"),
            ("conflict-source", "conflict.txt", "source\n"),
            ("conflict-target", "conflict.txt", "target\n"),
        ):
            self.git("main", "worktree", "add", "--quiet", "-b", self.branches[label], str(self.paths[label]), "main")
            self.commit(label, filename, content)
        self.git("main", "switch", "--quiet", "--orphan", self.branches["unrelated"])
        self.commit("main", "conflict.txt", "unrelated root\n")
        self.git("main", "switch", "--quiet", "main")
        self.git("main", "worktree", "add", "--quiet", str(self.paths["unrelated"]), self.branches["unrelated"])
        return {label: self.git(label, "rev-parse", "HEAD").decode().strip() for label in self.paths}

    def commit(self, label: str, filename: str, content: str) -> None:
        self.write(label, filename, content)
        self.git(label, "add", "--", filename)
        self.git(label, "commit", "--quiet", "-m", f"fixture {label} {filename}")

    def write(self, label: str, filename: str, content: str) -> None:
        self.record(f"WRITE {self.paths[label] / filename}\n{content}")
        (self.paths[label] / filename).write_text(content, encoding="utf-8")

    def make_dirty(self) -> None:
        for label in self.paths:
            self.write(label, "conflict.txt", f"staged local only: {label}\n")
            self.git(label, "add", "--", "conflict.txt")
            self.write(label, "conflict.txt", f"unstaged local only: {label}\n")
            self.write(label, "untracked local.txt", f"untracked local only: {label}\n")
            require(self.git(label, "status", "--porcelain=v1", "-z", "--untracked-files=all") ==
                    b"MM conflict.txt\0?? untracked local.txt\0", f"{label} 缺少暂存、未暂存或未跟踪改动")

    def snapshot(self) -> dict[str, Any]:
        snapshot: dict[str, Any] = {
            "refs": self.git("main", "for-each-ref", "--sort=refname", "--format=%(refname) %(objectname)").decode(),
            "worktree_list": self.git("main", "worktree", "list", "--porcelain").decode(),
            "worktrees": {},
        }
        for label, path in self.paths.items():
            index = Path(self.git(label, "rev-parse", "--git-path", "index").decode().strip())
            if not index.is_absolute():
                index = path / index
            state = {
                "branch": self.git(label, "symbolic-ref", "--short", "HEAD").decode().strip(),
                "head": self.git(label, "rev-parse", "HEAD").decode().strip(),
                "index_sha256": hashlib.sha256(index.read_bytes()).hexdigest(),
                "index_mtime_ns": index.stat().st_mtime_ns,
                "status": self.git(label, "status", "--porcelain=v1", "-z", "--untracked-files=all").decode(),
                "staged_diff_sha256": hashlib.sha256(self.git(label, "diff", "--cached", "--binary", "--no-ext-diff")).hexdigest(),
                "unstaged_diff_sha256": hashlib.sha256(self.git(label, "diff", "--binary", "--no-ext-diff")).hexdigest(),
            }
            for kind, arguments in (("tracked", ("ls-files", "-z")), ("untracked", ("ls-files", "--others", "--exclude-standard", "-z"))):
                files = {}
                for name in self.git(label, *arguments).split(b"\0"):
                    if name:
                        filename = os.fsdecode(name)
                        file = path / filename
                        metadata = file.lstat()
                        files[filename] = {"mode": metadata.st_mode, "mtime_ns": metadata.st_mtime_ns,
                                           "sha256": hashlib.sha256(file.read_bytes()).hexdigest()}
                state[kind] = files
            snapshot["worktrees"][label] = state
        return snapshot

    def request(self, url: str) -> tuple[int, Any]:
        self.record(f"HTTP GET {url}")
        try:
            response = urlopen(url, timeout=10)
        except HTTPError as error:
            response = error
        with response:
            body = response.read().decode()
            self.record(f"HTTP {response.code}\n{body}")
            return response.code, json.loads(body)


def expected_result(smoke: Smoke, heads: dict[str, str], source: str, target: str, status: str | None) -> dict[str, Any]:
    if status is None:
        return {"error": NO_COMMON_BASE}
    files = [] if status == "无需合并" else [{"path": "source-only.txt", "status": "新增"}]
    conflicts = []
    if status == "存在冲突":
        files = [{"path": "conflict.txt", "status": "冲突"}]
        conflicts = [{"path": "conflict.txt", "base": "base\n", "target": "target\n", "source": "source\n"}]
    return {"source_branch": smoke.branches[source], "source_oid": heads[source],
            "target_branch": smoke.branches[target], "target_oid": heads[target],
            "status": status, "files": files, "conflicts": conflicts}


def expected_cli(payload: dict[str, Any]) -> str:
    lines = [f"预览方向：来源分支 {payload['source_branch']} → 目标分支 {payload['target_branch']}",
             f"来源提交：{payload['source_oid']}", f"目标提交：{payload['target_oid']}", f"预览状态：{payload['status']}"]
    lines += (["文件清单："] + [f"  [{file['status']}] {file['path']}" for file in payload["files"]]
              if payload["files"] else ["文件清单：无文件变化。"])
    lines += (["冲突路径："] + [f"  {conflict['path']}" for conflict in payload["conflicts"]]
              if payload["conflicts"] else ["冲突路径：无"])
    return "\n".join(lines) + "\n"


def browser_case(smoke: Smoke, page: Any, expect: Any, url: str, source: str, target: str,
                 expected: dict[str, Any], prefix: str) -> dict[str, Any]:
    events: dict[str, list[Any]] = {"pageerror": [], "console_error": [], "http_error": [], "requestfailed": []}
    page.on("pageerror", lambda error: events["pageerror"].append(str(error)))
    page.on("console", lambda message: events["console_error"].append({"text": message.text, "location": message.location}) if message.type == "error" else None)
    page.on("response", lambda response: events["http_error"].append({"url": response.url, "status": response.status}) if response.status >= 400 else None)
    page.on("requestfailed", lambda request: events["requestfailed"].append({"url": request.url, "failure": request.failure}))
    smoke.record(f"BROWSER goto {url}/; select #worktree-commit-first={smoke.paths[source]}; select #worktree-commit-second={smoke.paths[target]}; click #worktree-merge-preview-button")
    page.goto(url + "/", wait_until="networkidle")
    expect(page.locator("#worktree-commit-compare-status")).to_have_text("已读取 6 个工作区，请选择两项。")
    page.locator("#worktree-commit-first").select_option(str(smoke.paths[source]))
    page.locator("#worktree-commit-second").select_option(str(smoke.paths[target]))
    with page.expect_response(lambda response: urlsplit(response.url).path == ENDPOINT) as pending:
        page.locator("#worktree-merge-preview-button").click()
    response = pending.value
    expected_status = 400 if "error" in expected else 200
    require(response.status == expected_status and response.json() == expected, f"{prefix} 浏览器真实响应不符")
    query = parse_qs(urlsplit(response.url).query)
    require(query == {"source_path": [str(smoke.paths[source])], "target_path": [str(smoke.paths[target])]}, f"{prefix} 浏览器预览方向错误")
    status = page.locator("#worktree-merge-preview-status")
    result = page.locator("#worktree-merge-preview-result")
    expect(status).to_have_text(expected.get("error", "预览完成。"))
    expect(page.locator("#worktree-merge-preview-button")).to_be_enabled()
    if "error" in expected:
        expect(result).to_be_empty()
    else:
        expect(result.locator(".worktree-merge-preview-summary > *")).to_have_text([
            f"预览方向：{expected['source_branch']} → {expected['target_branch']}",
            f"来源提交：{expected['source_oid']}", f"目标提交：{expected['target_oid']}", f"预览状态：{expected['status']}",
        ])
        expect(result.locator("h4")).to_have_text([f"合并后文件清单（{len(expected['files'])}）", f"冲突文件（{len(expected['conflicts'])}）"])
        expect(result.locator("li")).to_have_text([f"[{file['status']}] {file['path']}" for file in expected["files"]] + [conflict["path"] for conflict in expected["conflicts"]])
        if not expected["files"]:
            expect(result).to_contain_text("无文件变化。")
        if not expected["conflicts"]:
            expect(result).to_contain_text("无冲突文件。")
    page.wait_for_load_state("networkidle")
    allowed_http = [{"url": response.url, "status": 400}] if expected_status == 400 else []
    require(events["http_error"] == allowed_http, f"{prefix} 浏览器出现非预期 HTTP 错误：{events}")
    unexpected_console = [event for event in events["console_error"] if not (
        expected_status == 400 and event["location"].get("url") == response.url and
        event["text"] == "Failed to load resource: the server responded with a status of 400 (Bad Request)"
    )]
    require(not events["pageerror"] and not events["requestfailed"] and not unexpected_console, f"{prefix} 浏览器报错：{events}")
    rendered = result.inner_text()
    payload = {"status": response.status, "body": response.json(), "query": query,
               "rendered": rendered, "events": events, "screenshot": prefix + ".png"}
    smoke.save(prefix + "-browser.json", payload)
    smoke.record(f"BROWSER verified {prefix}\n{json.dumps(payload, ensure_ascii=False)}")
    page.evaluate("""pairs => {
        const redact = value => pairs.reduce((text, pair) => text.split(pair[0]).join(pair[1]), value);
        const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
        let node;
        while ((node = walker.nextNode())) node.nodeValue = redact(node.nodeValue);
        for (const element of document.querySelectorAll('*')) {
            for (const attribute of Array.from(element.attributes)) element.setAttribute(attribute.name, redact(attribute.value));
        }
    }""", list(smoke.replacements.items()))
    dom = page.content()
    require(all(value not in dom for value in smoke.replacements), "截图 DOM 仍含临时路径或地址")
    page.locator('section[aria-labelledby="worktree-commit-compare-title"]').screenshot(path=str(smoke.artifacts / (prefix + ".png")), animations="disabled")
    return {"status": response.status, "body": response.json(), "rendered": rendered}


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory(prefix="branchdock-worktree-merge-") as directory:
        smoke = Smoke(root, Path(directory))
        report: dict[str, Any] = {"passed": False, "checkpoints": [], "screenshots": [], "phases": {}}
        server = None
        browser = None
        server_log = None
        baseline = None
        phase = "setup"
        try:
            for executable in ("git", "go"):
                require(shutil.which(executable) is not None, f"缺少命令：{executable}")
            from playwright.sync_api import expect, sync_playwright

            configured_browser = os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "").strip()
            require(not configured_browser or (Path(configured_browser).is_file() and os.access(configured_browser, os.X_OK)), "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 不是可执行浏览器")
            heads = smoke.fixture()
            report["fixture_heads"] = heads
            binary = smoke.temporary / "branchdock"
            smoke.run(["go", "build", "-o", binary, "."])
            with socket.socket() as listener:
                listener.bind(("127.0.0.1", 0))
                address = f"127.0.0.1:{listener.getsockname()[1]}"
            url = "http://" + address
            smoke.replacements.update({url: "<LOCAL_URL>", address: "<LOCAL_ADDR>"})
            command = [str(binary), "web", "--root", str(smoke.paths["main"]), "--addr", address]
            server_log = (smoke.temporary / "server.raw.log").open("wb")
            smoke.record("$ " + shlex.join(command))
            server = subprocess.Popen(command, cwd=root, env=smoke.environment, stdout=server_log, stderr=subprocess.STDOUT)
            deadline = time.monotonic() + 20
            while True:
                require(server.poll() is None, "正式网页服务提前退出")
                try:
                    smoke.record(f"HTTP GET {url}/ (readiness)")
                    with urlopen(url + "/", timeout=1) as response:
                        require(response.status == 200, "网页未成功启动")
                    smoke.record("HTTP 200 (HTML)")
                    break
                except (OSError, URLError) as error:
                    smoke.record(f"readiness retry: {error}")
                    require(time.monotonic() < deadline, "等待网页服务超时")
                    time.sleep(0.1)
            clean_results = {}
            with sync_playwright() as playwright:
                smoke.record(f"BROWSER launch chromium headless executable={configured_browser or '<PLAYWRIGHT_DEFAULT>'}")
                browser = playwright.chromium.launch(headless=True, executable_path=configured_browser or None)
                report["browser_version"] = browser.version
                for phase in ("clean", "dirty"):
                    if phase == "dirty":
                        smoke.make_dirty()
                    baseline = smoke.snapshot()
                    smoke.save(phase + "-before.json", baseline)
                    if phase == "clean":
                        require(all(not state["status"] for state in baseline["worktrees"].values()), "初始工作树不干净")
                    for name, source, target, status in SCENARIOS:
                        prefix = phase + "-" + name
                        expected = expected_result(smoke, heads, source, target, status)
                        cli = smoke.run([binary, "merge-preview", "--repo", smoke.paths["main"], "--source", smoke.branches[source], "--target", smoke.branches[target]], check=False)
                        cli_result = {"returncode": cli.returncode, "stdout": cli.stdout.decode(), "stderr": cli.stderr.decode()}
                        smoke.save(prefix + "-cli.json", cli_result)
                        require(cli_result == ({"returncode": 1, "stdout": "", "stderr": "错误：" + NO_COMMON_BASE + "\n"} if status is None else {"returncode": 0, "stdout": expected_cli(expected), "stderr": ""}), f"{prefix} 正式 CLI 结果不符：{cli_result}")
                        query = urlencode({"source_path": str(smoke.paths[source]), "target_path": str(smoke.paths[target])})
                        http_status, body = smoke.request(url + ENDPOINT + "?" + query)
                        api_result = {"status": http_status, "body": body}
                        smoke.save(prefix + "-api.json", api_result)
                        require(http_status == (400 if status is None else 200) and body == expected, f"{prefix} API 结果不符：{api_result}")
                        page = browser.new_page(viewport={"width": 1440, "height": 1100}, locale="zh-CN")
                        try:
                            browser_result = browser_case(smoke, page, expect, url, source, target, expected, prefix)
                        finally:
                            page.close()
                        actual = {"cli": cli_result, "api": api_result, "browser": browser_result}
                        if phase == "clean":
                            clean_results[name] = actual
                        else:
                            require(actual == clean_results[name], f"{name} 的未提交改动混入预测结果")
                        after = smoke.snapshot()
                        require(after == baseline, f"{prefix} 改动了分支、HEAD、引用、索引或工作区")
                        report["checkpoints"].append({"scenario": prefix, "cli_api_browser": "passed", "read_only": True})
                        report["screenshots"].append(prefix + ".png")
                        print(f"✓ {prefix}：CLI / API / 真实浏览器一致，六个工作树保持只读", flush=True)
                    smoke.save(phase + "-after.json", after)
                    report["phases"][phase] = {"scenarios": len(SCENARIOS), "read_only": True}
                browser.close()
                browser = None
            report.update({"passed": True, "uncommitted_changes_excluded": True, "read_only_verified": True})
        except Exception as error:
            report["error"] = f"{type(error).__name__}: {error}"
            print(smoke.redact(report["error"]), file=sys.stderr, flush=True)
        finally:
            if browser is not None:
                browser.close()
            if server is not None:
                server.terminate()
                try:
                    server.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait(timeout=5)
                smoke.record(f"SERVER stopped exit_code={server.returncode}")
            if server_log is not None:
                server_log.close()
                (smoke.artifacts / "server.log").write_text(smoke.redact((smoke.temporary / "server.raw.log").read_text()), encoding="utf-8")
            if baseline is not None:
                try:
                    final = smoke.snapshot()
                    smoke.save(phase + "-final.json", final)
                    require(final == baseline, "网页退出后只读快照不一致")
                except Exception as error:
                    report.update({"passed": False, "read_only_verified": False, "final_snapshot_error": str(error)})
            smoke.save("smoke-report.json", report)
            summary = smoke.redact(json.dumps(report, ensure_ascii=False, indent=2)) + "\n"
            (smoke.artifacts / "smoke.log").write_text(summary, encoding="utf-8")
        print(f"证据：{smoke.artifacts.relative_to(root)}；结果：{'通过' if report['passed'] else '失败'}")
        return 0 if report["passed"] else 1


if __name__ == "__main__":
    sys.exit(main())
