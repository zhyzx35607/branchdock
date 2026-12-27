package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"
)

const (
	reviewFile    = "docs/中文 评审 文件.md"
	reviewContext = "需要保留空格与中文路径。"
	reviewText    = "已确认完整路径 docs/中文 评审 文件.md 及原始差异内容。"
)

type reviewFixtureFile struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Context string `json:"context"`
}

var reviewFiles = []reviewFixtureFile{
	{Path: reviewFile, Context: reviewContext},
	{Path: "docs/ascii space.md", Context: "ASCII space path marker."},
	{Path: "renames/ascii-target.md", OldPath: "renames/中文 \"source\".md", Context: "Quoted source rename marker."},
	{Path: "renames/中文 \"target\".md", OldPath: "renames/ascii-source.md", Context: "Quoted target rename marker."},
	{Path: "three", OldPath: "one b/two", Context: "Ambiguous header first rename marker."},
	{Path: "two b/three", OldPath: "one", Context: "Ambiguous header second rename marker."},
}

type fileSnapshot struct {
	Mode     fs.FileMode
	Contents []byte
}

type repositorySnapshot struct {
	Head    string
	HeadRef string
	Refs    string
	Index   []byte
	Status  string
	Files   map[string]fileSnapshot
}

type serverInstance struct {
	command *exec.Cmd
	done    chan error
	log     *os.File
	url     string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Branchdock 中文空格路径审阅恢复冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("Branchdock 中文空格路径审阅恢复冒烟测试通过：两种 quotePath 的真实工作区入口、逐文件差异、备注与下载、失败后导出恢复，以及源仓库和两组工作区只读校验均已通过。")
}

func run() (runErr error) {
	moduleRoot, err := findModuleRoot()
	if err != nil {
		return err
	}
	temporaryRoot, err := os.MkdirTemp("", "branchdock-review-recovery-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer func() {
		if runErr != nil {
			fmt.Fprintln(os.Stderr, "诊断文件保留在", temporaryRoot)
			return
		}
		runErr = os.RemoveAll(temporaryRoot)
	}()
	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return err
	}
	for key, value := range map[string]string{
		"GIT_CONFIG_GLOBAL": globalConfig, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0", "LC_ALL": "C",
	} {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	configurations := []struct {
		name      string
		quotePath string
	}{
		{name: "default"},
		{name: "quote-path-false", quotePath: "false"},
	}
	repositories := []string{moduleRoot}
	for _, configuration := range configurations {
		fixtureRoot := filepath.Join(temporaryRoot, configuration.name)
		repository := filepath.Join(fixtureRoot, "main")
		feature := filepath.Join(fixtureRoot, "feature")
		if err := createFixture(repository, feature, configuration.quotePath); err != nil {
			return err
		}
		repositories = append(repositories, repository, feature)
	}
	before := make(map[string]repositorySnapshot)
	for _, repository := range repositories {
		state, err := snapshotRepository(repository)
		if err != nil {
			return err
		}
		before[repository] = state
	}
	if err := writeJSON(filepath.Join(temporaryRoot, "git-before.json"), before); err != nil {
		return err
	}
	executable := filepath.Join(temporaryRoot, "branchdock")
	build := exec.Command("go", "build", "-o", executable, ".")
	build.Dir = moduleRoot
	if output, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("构建正式 CLI：%w\n%s", err, output)
	}
	script := filepath.Join(temporaryRoot, "browser_smoke.py")
	if err := os.WriteFile(script, []byte(browserSmoke), 0o600); err != nil {
		return err
	}
	fixturePath := filepath.Join(temporaryRoot, "review-files.json")
	if err := writeJSON(fixturePath, reviewFiles); err != nil {
		return err
	}
	for _, configuration := range configurations {
		fixtureRoot := filepath.Join(temporaryRoot, configuration.name)
		server, serverErr := startServer(executable, filepath.Join(fixtureRoot, "main"), fixtureRoot)
		if serverErr != nil {
			runErr = errors.Join(runErr, serverErr)
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			browser := exec.CommandContext(ctx, "python3", script, server.url, fixtureRoot, reviewFile, reviewContext, reviewText, fixturePath, configuration.name)
			browser.Stdout = os.Stdout
			browser.Stderr = os.Stderr
			browserErr := browser.Run()
			cancel()
			if browserErr != nil {
				runErr = errors.Join(runErr, fmt.Errorf("真实 Chromium 审阅验证（%s）：%w", configuration.name, browserErr))
			}
			runErr = errors.Join(runErr, stopServer(server))
		}
	}
	after := make(map[string]repositorySnapshot)
	for repository, initial := range before {
		current, err := snapshotRepository(repository)
		if err != nil {
			runErr = errors.Join(runErr, err)
			continue
		}
		after[repository] = current
		if !reflect.DeepEqual(initial, current) {
			runErr = errors.Join(runErr, fmt.Errorf("审阅改变了仓库 %s 的 HEAD、引用、索引、状态或文件内容/模式；请检查 git-before.json 与 git-after.json", repository))
		}
	}
	runErr = errors.Join(runErr, writeJSON(filepath.Join(temporaryRoot, "git-after.json"), after))
	if runErr == nil {
		fmt.Println("Git 校验通过：源仓库及两种 quotePath 的 main 和 feature 的 HEAD、符号引用、全部 refs、原始索引、NUL 状态及文件字节和模式一致。")
	}
	return runErr
}

func createFixture(repository, feature, quotePath string) error {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock Review Recovery Smoke"},
		{"config", "user.email", "branchdock-review-recovery@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := gitOutput(repository, args...); err != nil {
			return err
		}
	}
	if quotePath != "" {
		if _, err := gitOutput(repository, "config", "core.quotePath", quotePath); err != nil {
			return err
		}
	}
	if err := writeFixtureFile(repository, "base.txt", "分支审阅路径恢复基线\n"); err != nil {
		return err
	}
	for _, file := range reviewFiles {
		if file.OldPath != "" {
			if err := writeFixtureFile(repository, file.OldPath, strings.Repeat("保留内容："+file.Context+"\n", 12)); err != nil {
				return err
			}
		}
	}
	for _, args := range [][]string{
		{"add", "--all"},
		{"commit", "--quiet", "-m", "初始化分支审阅演练仓库"},
		{"worktree", "add", "--quiet", "-b", "feature", feature, "main"},
	} {
		if _, err := gitOutput(repository, args...); err != nil {
			return err
		}
	}
	for _, file := range reviewFiles {
		contents := "# 分支审阅文件\n"
		if file.OldPath != "" {
			contents = strings.Repeat("保留内容："+file.Context+"\n", 12)
			if err := os.Remove(filepath.Join(feature, filepath.FromSlash(file.OldPath))); err != nil {
				return err
			}
		}
		if err := writeFixtureFile(feature, file.Path, contents+file.Context+"\n"); err != nil {
			return err
		}
	}
	for _, args := range [][]string{
		{"add", "--all"},
		{"commit", "--quiet", "-m", "添加空格路径与重命名审阅文件"},
	} {
		if _, err := gitOutput(feature, args...); err != nil {
			return err
		}
	}
	return nil
}

func writeFixtureFile(repository, path, contents string) error {
	fullPath := filepath.Join(repository, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(fullPath, []byte(contents), 0o644)
}

func snapshotRepository(repository string) (repositorySnapshot, error) {
	state := repositorySnapshot{Files: make(map[string]fileSnapshot)}
	for _, read := range []struct {
		destination *string
		args        []string
	}{
		{&state.Head, []string{"rev-parse", "--verify", "HEAD"}},
		{&state.Refs, []string{"for-each-ref", "--sort=refname", "--format=%(refname)%00%(objectname)%00%(symref)"}},
		{&state.Status, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}},
	} {
		value, err := gitOutput(repository, read.args...)
		if err != nil {
			return state, err
		}
		*read.destination = value
	}
	headRef, err := gitOutput(repository, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		var exitError *exec.ExitError
		if !errors.As(err, &exitError) || exitError.ExitCode() != 1 {
			return state, err
		}
	} else {
		state.HeadRef = headRef
	}
	indexPath, err := gitOutput(repository, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return state, err
	}
	state.Index, err = os.ReadFile(strings.TrimSpace(indexPath))
	if err != nil {
		return state, fmt.Errorf("读取 %s 原始索引：%w", repository, err)
	}
	err = filepath.WalkDir(repository, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == filepath.Join(repository, ".git") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var contents []byte
		if info.Mode()&os.ModeSymlink != 0 {
			target, readErr := os.Readlink(path)
			err = readErr
			contents = []byte(target)
		} else {
			contents, err = os.ReadFile(path)
		}
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(repository, path)
		if err != nil {
			return err
		}
		state.Files[relative] = fileSnapshot{Mode: info.Mode(), Contents: contents}
		return nil
	})
	return state, err
}

func gitOutput(repository string, args ...string) (string, error) {
	command := exec.Command("git", append([]string{"--no-optional-locks"}, args...)...)
	command.Dir = repository
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("git %s：%w\n%s", strings.Join(args, " "), err, output)
	}
	return string(output), nil
}

func writeJSON(path string, value any) error {
	contents, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, contents, 0o600)
}

func startServer(executable, repository, temporaryRoot string) (*serverInstance, error) {
	logPath := filepath.Join(temporaryRoot, "server.log")
	log, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	command := exec.Command(executable, "serve", "--repo", repository, "--addr", "127.0.0.1:0")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Stdout, command.Stderr = log, log
	if err := command.Start(); err != nil {
		log.Close()
		return nil, fmt.Errorf("启动 branchdock serve：%w", err)
	}
	server := &serverInstance{command: command, done: make(chan error, 1), log: log}
	go func() { server.done <- command.Wait() }()
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			contents, err := os.ReadFile(logPath)
			if err != nil {
				return nil, errors.Join(err, stopServer(server))
			}
			for _, line := range strings.Split(string(contents), "\n") {
				if strings.HasPrefix(line, "网页管理台已启动：") {
					server.url = strings.TrimSpace(strings.TrimPrefix(line, "网页管理台已启动："))
					return server, nil
				}
			}
		case err := <-server.done:
			log.Close()
			return nil, fmt.Errorf("正式 Web 服务提前退出：%v，请检查 %s", err, logPath)
		case <-timeout.C:
			return nil, errors.Join(errors.New("等待正式 Web 服务启动超时"), stopServer(server))
		}
	}
}

func stopServer(server *serverInstance) error {
	killErr := syscall.Kill(-server.command.Process.Pid, syscall.SIGTERM)
	if errors.Is(killErr, syscall.ESRCH) {
		killErr = nil
	}
	select {
	case <-server.done:
	case <-time.After(5 * time.Second):
		killErr = errors.Join(killErr, syscall.Kill(-server.command.Process.Pid, syscall.SIGKILL))
		<-server.done
	}
	return errors.Join(killErr, server.log.Close())
}

func findModuleRoot() (string, error) {
	directory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", errors.New("找不到 Branchdock Go 模块根目录")
		}
		directory = parent
	}
}

const browserSmoke = `from __future__ import annotations

import json
import os
import re
import sys
import traceback
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

base_url, artifact_dir, review_file, review_context, review_text, fixture_path, quote_path = sys.argv[1:]
artifacts = Path(artifact_dir)
fixture_files = json.loads(Path(fixture_path).read_text(encoding="utf-8"))
invalid_base = "branchdock-smoke-no-such-base"
expected_error = "基准端点不存在或无法解析为提交，请检查 ref 或提交 ID。"
events = {"console_errors": [], "page_errors": [], "http_errors": [], "request_failed": [], "downloads": []}
expected_http = []
expected_console = []
checks = []


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def comparison_response(response, base):
    parsed = urlsplit(response.url)
    query = parse_qs(parsed.query)
    return (parsed.path == "/api/worktrees/branch-diff"
            and response.request.method == "GET"
            and query.get("base") == [base]
            and query.get("target") == ["feature"]
            and not query.get("range"))


def submit_comparison(page, base):
    page.locator('#branch-diff-form input[name="base"]').fill(base)
    page.locator('#branch-diff-form input[name="target"]').fill("feature")
    page.locator('#branch-diff-form input[name="range"]').fill("")
    with page.expect_response(lambda response: comparison_response(response, base)) as pending:
        page.locator('#branch-diff-form button[type="submit"]').click()
    response = pending.value
    response.finished()
    expect(page.locator('#branch-diff-form button[type="submit"]')).to_be_enabled()
    return response


def validate_file_patch(patch, fixture):
    path = fixture["path"]
    require(patch.startswith("diff --git "), f"{path!r} 未显示真实文件补丁")
    require(len(re.findall(r"^diff --git ", patch, re.MULTILINE)) == 1, f"{path!r} 混入其他文件补丁")
    require("\n+" + fixture["context"] + "\n" in patch, f"{path!r} 缺少自己的新增标记")
    for other in fixture_files:
        if other["path"] != path:
            require("\n+" + other["context"] + "\n" not in patch, f"{path!r} 错配到 {other['path']!r} 的补丁")


def validate_patch_shapes(patch):
    require(len(re.findall(r"^diff --git ", patch, re.MULTILINE)) == len(fixture_files), "统一补丁文件数量不正确")
    require("diff --git a/docs/ascii space.md b/docs/ascii space.md\n" in patch, "未覆盖普通 ASCII 空格路径首行")
    require(patch.count("diff --git a/one b/two b/three\n") == 2, "未覆盖具有完全相同首行的两个重命名")
    require(re.search(r'^diff --git "a/.*" b/renames/ascii-target\.md$', patch, re.MULTILINE), "未覆盖仅旧路径带引号的重命名首行")
    require(re.search(r'^diff --git a/renames/ascii-source\.md "b/.*"$', patch, re.MULTILINE), "未覆盖仅新路径带引号的重命名首行")
    if quote_path == "default":
        require(r'diff --git "a/docs/\344\270\255' in patch, "默认 quotePath 未生成带八进制转义的中文首行")
    else:
        require(quote_path == "quote-path-false", f"未知 quotePath 配置 {quote_path!r}")
        require(f"diff --git a/{review_file} b/{review_file}\n" in patch, "quotePath=false 未生成未加引号的中文空格路径首行")


def validate_result(page, response):
    require(response.status == 200, f"比较返回 HTTP {response.status}")
    result = response.json()
    require(result.get("base") == "main" and result.get("target") == "feature", "比较响应方向不正确")
    require(result.get("read_only") is True, "比较未声明只读")
    require(any(file.get("path") == review_file for file in result.get("files", [])), "比较响应丢失完整中文空格路径")
    require("diff --git " in result["patch"] and "+" + review_context in result["patch"], "响应缺少实际补丁")
    expect(page.locator("#branch-diff-result .merge-direction")).to_have_text("方向：main → feature")
    file_detail = page.locator("#branch-diff-result .branch-diff-file-detail").filter(
        has=page.locator("summary code", has_text=re.compile("^" + re.escape(review_file) + "$")))
    expect(file_detail).to_have_count(1)
    file_detail.locator("summary").click()
    expect(file_detail.locator("pre")).to_be_visible()
    expect(file_detail.locator("pre")).to_contain_text("+" + review_context)
    files = result.get("files", [])
    require(len(files) == len(fixture_files), "比较响应文件数量不正确")
    require({file.get("path") for file in files} == {fixture["path"] for fixture in fixture_files}, "比较响应文件路径集合不正确")
    validate_patch_shapes(result["patch"])
    expect(page.locator("#branch-diff-result .branch-diff-file-detail")).to_have_count(len(fixture_files))
    for fixture in fixture_files:
        path = fixture["path"]
        metadata = next(file for file in files if file.get("path") == path)
        require(metadata.get("old_path", "") == fixture.get("old_path", ""), f"{path!r} 的原路径不正确")
        require(metadata.get("status") == ("重命名" if fixture.get("old_path") else "新增"), f"{path!r} 的文件状态不正确")
        require(metadata.get("binary") is False, f"{path!r} 被错误识别为二进制")
        require("\n+" + fixture["context"] + "\n" in result["patch"], f"统一补丁缺少 {path!r} 的新增标记")
        detail = page.locator("#branch-diff-result .branch-diff-file-detail").filter(
            has=page.locator("summary code", has_text=re.compile("^" + re.escape(path) + "$")))
        expect(detail).to_have_count(1)
        expected_paths = [fixture["old_path"], path] if fixture.get("old_path") else [path]
        expect(detail.locator("summary code")).to_have_text(expected_paths)
        if detail.get_attribute("open") is None:
            detail.locator("summary").click()
        expect(detail.locator("pre")).to_be_visible()
        patch = detail.locator("pre").text_content()
        validate_file_patch(patch, fixture)
        require(patch in result["patch"], f"{path!r} 的文件补丁与原始响应不同")
    return result


def download_reports(page, result, note, prefix):
    expect(page.locator("#branch-diff-note[data-review-note]")).to_have_value("")
    page.locator("#branch-diff-note[data-review-note]").fill(note)
    for selector, extension in (("#branch-diff-markdown", "md"), ("#branch-diff-download", "patch")):
        link = page.locator(selector)
        expect(link).to_be_visible()
        require(bool(link.get_attribute("href")), f"{selector} 缺少有效导出地址")
        with page.expect_download() as pending:
            link.click()
        download = pending.value
        require(download.failure() is None, f"下载失败 {download.failure()}")
        require(download.suggested_filename == "branch-diff." + extension, "下载文件名不正确")
        destination = artifacts / (prefix + "." + extension)
        download.save_as(destination)
        contents = destination.read_text(encoding="utf-8")
        if extension == "md":
            require(contents == result["markdown_report"] + "\n## 评审备注\n\n" + note + "\n", "Markdown 未完整保留报告与原样备注")
            for expected in ("main", "feature", "→", review_file, "diff --git ", "+" + review_context, note):
                require(expected in contents, f"Markdown 缺少 {expected!r}")
        else:
            require(contents == result["patch"], "下载补丁与当前比较响应不同")
            require("+" + review_context in contents, "下载补丁缺少中文新增行")
        for fixture in fixture_files:
            require("\n+" + fixture["context"] + "\n" in contents, f"下载缺少 {fixture['path']!r} 的新增标记")
            if extension == "md":
                require(fixture["path"] in contents, f"Markdown 缺少完整路径 {fixture['path']!r}")
                if fixture.get("old_path"):
                    require(fixture["old_path"] in contents, f"Markdown 缺少原路径 {fixture['old_path']!r}")
        checks.append(prefix + "." + extension)


with sync_playwright() as playwright:
    launch = {"headless": True, "args": ["--no-sandbox"]}
    configured = os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "").strip()
    if configured:
        browser_path = Path(configured)
        require(browser_path.is_file() and os.access(browser_path, os.X_OK), "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 必须指向可执行浏览器")
        launch["executable_path"] = configured
    browser = playwright.chromium.launch(**launch)
    context = browser.new_context(accept_downloads=True, viewport={"width": 1440, "height": 1000})
    context.tracing.start(screenshots=True, snapshots=True, sources=True)
    page = context.new_page()
    page.set_default_timeout(15_000)
    expect.set_options(timeout=15_000)
    page.on("console", lambda message: events["console_errors"].append({"text": message.text, "location": message.location}) if message.type == "error" else None)
    page.on("pageerror", lambda error: events["page_errors"].append(str(error)))
    page.on("response", lambda response: events["http_errors"].append({"status": response.status, "url": response.url}) if response.status >= 400 else None)
    page.on("requestfailed", lambda request: events["request_failed"].append({"url": request.url, "failure": request.failure}))
    page.on("download", lambda download: events["downloads"].append(download.suggested_filename))
    failure = None
    try:
        response = page.goto(base_url, wait_until="domcontentloaded")
        require(response is not None and response.status == 200, "主管理台未正常加载")
        card = page.locator("article.worktree").filter(
            has=page.locator(".worktree-title", has_text=re.compile("^feature$")))
        expect(card).to_have_count(1)
        card.get_by_role("button", name="分支比较", exact=True).click()
        base_select = page.locator('#review-form select[name="base"]')
        expect(base_select.locator('option[value="main"]')).to_have_count(1)
        base_select.select_option("main")
        with page.expect_response(lambda response: urlsplit(response.url).path == "/api/worktrees/review") as pending_review:
            page.locator("#review-form").get_by_role("button", name="查看改动", exact=True).click()
        require(pending_review.value.status == 200, "工作区改动审阅请求失败")
        row = page.locator(".review-file").filter(
            has=page.locator("code", has_text=re.compile("^" + re.escape(review_file) + "$")))
        expect(row).to_have_count(1)
        row.get_by_role("button", name="查看差异", exact=True).click()
        expect(page.locator("#review-diff h4")).to_have_text(review_file)
        expect(page.locator("#review-diff pre")).to_contain_text("+" + review_context)
        checks.append("worktree-file-diff")
        expect(page.locator(".review-file")).to_have_count(len(fixture_files))
        for fixture in fixture_files:
            path = fixture["path"]
            row = page.locator(".review-file").filter(
                has=page.locator("code", has_text=re.compile("^" + re.escape(path) + "$")))
            expect(row).to_have_count(1)
            row.get_by_role("button", name="查看差异", exact=True).click()
            expect(page.locator("#review-diff h4")).to_have_text(path)
            expect(page.locator("#review-diff pre")).to_be_visible()
            validate_file_patch(page.locator("#review-diff pre").text_content(), fixture)
            checks.append("worktree-file-diff:" + path)

        response = submit_comparison(page, "main")
        result = validate_result(page, response)
        download_reports(page, result, review_text, "initial")

        failed = submit_comparison(page, invalid_base)
        require(failed.status == 400, f"不存在的基准返回 HTTP {failed.status}")
        require(failed.json().get("error") == expected_error, "失败响应缺少实际中文错误")
        expect(page.locator("#branch-diff-result .message.error")).to_have_text(expected_error)
        require(page.locator("#branch-diff-note").count() == 0, "失败后残留旧备注")
        stale_downloads = len(events["downloads"])
        for selector in ("#branch-diff-download", "#branch-diff-markdown"):
            link = page.locator(selector)
            expect(link).to_be_hidden()
            require(link.get_attribute("href") is None, f"{selector} 失败后残留导出地址")
            link.evaluate("link => link.click()")
            page.wait_for_timeout(250)
            require(len(events["downloads"]) == stale_downloads, f"{selector} 失败后仍可下载旧报告")
        checks.append("failed-comparison-disables-both-exports")

        restored = validate_result(page, submit_comparison(page, "main"))
        fresh_note = "恢复比较后的新备注：" + review_file + "\n" + review_context
        download_reports(page, restored, fresh_note, "restored")
        page.wait_for_timeout(250)
        expected_http = [event for event in events["http_errors"] if event["status"] == 400 and event["url"] == failed.url]
        unexpected_http = [event for event in events["http_errors"] if event not in expected_http]
        for event in events["console_errors"]:
            if (event["location"].get("url") == failed.url
                    and re.fullmatch(r"Failed to load resource: the server responded with a status of 400(?: \(Bad Request\))?", event["text"])):
                expected_console.append(event)
        unexpected_console = [event for event in events["console_errors"] if event not in expected_console]
        require(len(expected_http) == 1, f"预期一次 HTTP 400，实际 {expected_http}")
        require(len(expected_console) <= 1, f"预期资源错误重复出现 {expected_console}")
        require(not unexpected_http, f"出现非预期 HTTP 错误 {unexpected_http}")
        require(not unexpected_console, f"出现非预期控制台错误 {unexpected_console}")
        require(not events["page_errors"], f"出现 JavaScript 异常 {events['page_errors']}")
        require(not events["request_failed"], f"出现浏览器请求失败 {events['request_failed']}")
        require(len(events["downloads"]) == 4, f"下载总次数异常 {events['downloads']}")
    except BaseException:
        failure = traceback.format_exc()
        try:
            page.screenshot(path=str(artifacts / "failure.png"), full_page=True)
            (artifacts / "failure.html").write_text(page.content(), encoding="utf-8")
        except Exception as diagnostic_error:
            failure += "\n保存页面诊断失败 " + str(diagnostic_error)
    finally:
        summary = {"quote_path": quote_path, "fixture_files": fixture_files,
                   "checks": checks, "events": events, "expected_http_400": expected_http,
                   "expected_console_resource_error": expected_console, "failure": failure}
        (artifacts / "browser-events.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")
        context.tracing.stop(path=str(artifacts / "browser-trace.zip"))
        context.close()
        browser.close()
    if failure:
        print(failure, file=sys.stderr)
        sys.exit(1)
    print("浏览器校验通过（" + quote_path + "）：六个文件的中英文空格路径、混合引号与同首行重命名逐文件差异、两次 Markdown 和补丁下载、错误后导出清理与恢复；预期 HTTP 400 = "
          + str(len(expected_http)) + "，预期 Chromium 资源错误 = " + str(len(expected_console))
          + "，非预期 console/pageerror/HTTP 5xx = 0。")
`
