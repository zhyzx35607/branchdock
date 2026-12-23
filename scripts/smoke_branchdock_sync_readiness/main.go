package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/sync_readiness"
	"github.com/zhyzx35607/branchdock/internal/web"
	"github.com/zhyzx35607/branchdock/internal/webui"
)

type scenario struct {
	Name       string `json:"name"`
	Current    string `json:"current"`
	Base       string `json:"base"`
	Status     string `json:"status"`
	Ahead      int    `json:"ahead"`
	Behind     int    `json:"behind"`
	Reason     string `json:"reason"`
	MissingRef string `json:"missing_ref"`
}

type reviewJSON struct {
	Base  string                `json:"base"`
	Head  string                `json:"head"`
	Scope string                `json:"scope"`
	Sync  sync_readiness.Status `json:"sync"`
	Files []json.RawMessage     `json:"files"`
}

type repositorySnapshot struct {
	branch, head, refs, status, indexEntries, metadata, files string
}

type runningServer struct {
	name     string
	url      string
	listener net.Listener
	done     chan error
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Branchdock 同步就绪端到端冒烟测试失败：%v\n", err)
		os.Exit(1)
	}
	fmt.Println("Branchdock 同步就绪端到端冒烟测试通过：双 CLI、双网页、五种状态、陈旧远程引用、缺失引用、真实剪贴板及只读仓库快照均已验证。")
}

func run() error {
	repositoryRoot, err := findRepositoryRoot()
	if err != nil {
		return err
	}
	taskTemporaryRoot := os.TempDir()
	temporaryRoot, err := os.MkdirTemp(taskTemporaryRoot, "branchdock-sync-readiness-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporaryRoot)
	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return err
	}
	environment := isolatedGitEnvironment(globalConfig, taskTemporaryRoot)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			_ = os.Unsetenv(key)
		}
	}
	for _, entry := range environment {
		key, value, _ := strings.Cut(entry, "=")
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	browserEnvironment := append([]string(nil), environment...)
	profileDirectory, err := os.MkdirTemp("/tmp", "bdp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profileDirectory)
	browserEnvironment = append(browserEnvironment, "PLAYWRIGHT_PROFILE_DIR="+profileDirectory)
	binaries := make([]string, 0, 2)
	for _, target := range []struct{ name, path string }{{"branchdock-root", "."}, {"branchdock-cmd", "./cmd/branchdock"}} {
		binary := filepath.Join(temporaryRoot, target.name)
		command := exec.Command("go", "build", "-o", binary, target.path)
		command.Dir, command.Env = repositoryRoot, environment
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("构建 %s：%w\n%s", target.path, err, output)
		}
		binaries = append(binaries, binary)
	}
	repository := filepath.Join(temporaryRoot, "中文 repository's with spaces")
	if err := createFixture(repository, temporaryRoot, environment); err != nil {
		return err
	}
	browserScript := filepath.Join(temporaryRoot, "sync_readiness_browser.py")
	if err := os.WriteFile(browserScript, []byte(browserSource), 0o600); err != nil {
		return err
	}
	servers, err := startServers(repository)
	if err != nil {
		return err
	}
	defer func() {
		for _, server := range servers {
			_ = server.listener.Close()
			<-server.done
		}
	}()
	scenarios := []scenario{
		{Name: "已同步", Current: "main", Base: "ahead-base", Status: "synced"},
		{Name: "领先", Current: "ahead-target", Base: "ahead-base", Status: "ahead", Ahead: 2},
		{Name: "落后", Current: "behind-target", Base: "behind-base", Status: "behind", Behind: 2},
		{Name: "分叉", Current: "diverged-target", Base: "diverged-base", Status: "diverged", Ahead: 2, Behind: 1},
		{Name: "陈旧远程跟踪引用", Current: "main", Base: "refs/remotes/origin/main", Status: "synced"},
		{Name: "缺少本地引用", Current: "main", Base: "missing-target", Status: "uncomparable", Reason: "missing_target", MissingRef: "refs/heads/missing-target"},
		{Name: "缺少远程跟踪引用", Current: "main", Base: "refs/remotes/origin/missing-target", Status: "uncomparable", Reason: "missing_target", MissingRef: "refs/remotes/origin/missing-target"},
		{Name: "未配置远程", Current: "main", Base: "refs/remotes/missing-remote/main", Status: "uncomparable", Reason: "missing_remote", MissingRef: "refs/remotes/missing-remote/main"},
	}
	for _, current := range scenarios {
		if _, err := gitOutput(repository, environment, "switch", "--quiet", current.Current); err != nil {
			return err
		}
		var expected reviewJSON
		for _, binary := range binaries {
			actual, err := exerciseCLI(binary, repository, environment, current)
			if err != nil {
				return fmt.Errorf("%s / %s：%w", current.Name, filepath.Base(binary), err)
			}
			if expected.Scope != "" && !reflect.DeepEqual(expected, actual) {
				return fmt.Errorf("%s：两个正式 CLI 入口输出不同", current.Name)
			}
			expected = actual
		}
		for _, server := range servers {
			if err := exerciseBrowser(browserScript, temporaryRoot, repository, environment, browserEnvironment, server, current, expected); err != nil {
				return fmt.Errorf("%s / %s：%w", current.Name, server.name, err)
			}
		}
		fmt.Printf("%s：双 CLI JSON/中文文本与双网页真实复制及只读快照通过\n", current.Name)
	}
	return nil
}

func findRepositoryRoot() (string, error) {
	directory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory, nil
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", errors.New("找不到 Go 模块根目录")
		}
		directory = parent
	}
}

func isolatedGitEnvironment(globalConfig, temporaryRoot string) []string {
	environment := make([]string, 0, len(os.Environ())+5)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") || key == "TMPDIR" || key == "LC_ALL" {
			continue
		}
		environment = append(environment, entry)
	}
	return append(environment, "GIT_CONFIG_GLOBAL="+globalConfig, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "TMPDIR="+temporaryRoot)
}

func createFixture(repository, temporaryRoot string, environment []string) error {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return err
	}
	for _, args := range [][]string{{"init", "--quiet", "--initial-branch=main"}, {"config", "user.name", "Branchdock Sync Smoke"}, {"config", "user.email", "sync-smoke@example.invalid"}, {"config", "commit.gpgsign", "false"}, {"config", "core.hooksPath", "/dev/null"}} {
		if _, err := gitOutput(repository, environment, args...); err != nil {
			return err
		}
	}
	for _, name := range []string{"root.txt", "tracked.txt", "staged.txt"} {
		if err := writeCommit(repository, environment, name, "clean\n", "建立共同基线 "+name); err != nil {
			return err
		}
	}
	for _, branch := range []struct {
		name    string
		commits int
	}{{"ahead-base", 0}, {"ahead-target", 2}, {"behind-target", 0}, {"behind-base", 2}, {"diverged-base", 1}, {"diverged-target", 2}} {
		if _, err := gitOutput(repository, environment, "switch", "--quiet", "-c", branch.name, "main"); err != nil {
			return err
		}
		for count := 1; count <= branch.commits; count++ {
			name := fmt.Sprintf("%s-%d.txt", branch.name, count)
			if err := writeCommit(repository, environment, name, name+"\n", "中文同步提交 "+name); err != nil {
				return err
			}
		}
	}
	if _, err := gitOutput(repository, environment, "switch", "--quiet", "main"); err != nil {
		return err
	}
	remote := filepath.Join(temporaryRoot, "origin.git")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		return err
	}
	if _, err := gitOutput(remote, environment, "init", "--bare", "--quiet", "--initial-branch=main"); err != nil {
		return err
	}
	for _, args := range [][]string{{"remote", "add", "origin", remote}, {"push", "--quiet", "--set-upstream", "origin", "main"}, {"branch", "--set-upstream-to=origin/main", "behind-target"}} {
		if _, err := gitOutput(repository, environment, args...); err != nil {
			return err
		}
	}
	advancer := filepath.Join(temporaryRoot, "remote-advancer")
	if _, err := gitOutput(temporaryRoot, environment, "clone", "--quiet", remote, advancer); err != nil {
		return err
	}
	for _, args := range [][]string{{"config", "user.name", "Remote Advancer"}, {"config", "user.email", "remote@example.invalid"}, {"config", "commit.gpgsign", "false"}, {"config", "core.hooksPath", "/dev/null"}} {
		if _, err := gitOutput(advancer, environment, args...); err != nil {
			return err
		}
	}
	if err := writeCommit(advancer, environment, "remote-only.txt", "主仓库尚未获取的远程提交\n", "推进真实远程但不 fetch"); err != nil {
		return err
	}
	if _, err := gitOutput(advancer, environment, "push", "--quiet", "origin", "main"); err != nil {
		return err
	}
	localOID, err := gitOutput(repository, environment, "rev-parse", "refs/remotes/origin/main")
	if err != nil {
		return err
	}
	remoteOID, err := gitOutput(remote, environment, "rev-parse", "refs/heads/main")
	if err != nil {
		return err
	}
	if localOID == remoteOID {
		return errors.New("陈旧远程 fixture 未真正推进远程")
	}
	for _, file := range []struct{ name, data string }{{"tracked.txt", "dirty but unstaged\n"}, {"staged.txt", "dirty and staged\n"}, {"untracked.txt", "untracked\n"}} {
		if err := os.WriteFile(filepath.Join(repository, file.name), []byte(file.data), 0o644); err != nil {
			return err
		}
	}
	_, err = gitOutput(repository, environment, "add", "--", "staged.txt")
	return err
}

func writeCommit(repository string, environment []string, name, data, subject string) error {
	if err := os.WriteFile(filepath.Join(repository, name), []byte(data), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"add", "--", name}, {"commit", "--quiet", "-m", subject}} {
		if _, err := gitOutput(repository, environment, args...); err != nil {
			return err
		}
	}
	return nil
}

func exerciseCLI(binary, repository string, environment []string, current scenario) (reviewJSON, error) {
	var result reviewJSON
	for _, jsonMode := range []bool{true, false} {
		before, err := snapshotRepository(repository, environment)
		if err != nil {
			return result, err
		}
		args := []string{"branch-review", "--repo", repository, "--base", current.Base}
		if jsonMode {
			args = append(args, "--json")
		}
		command := exec.Command(binary, args...)
		command.Dir, command.Env = repository, environment
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		runErr := command.Run()
		if runErr != nil {
			runErr = fmt.Errorf("正式 branch-review 失败：%w\n%s\n%s", runErr, stdout.String(), stderr.String())
		} else if stderr.Len() != 0 {
			runErr = fmt.Errorf("成功命令仍输出 stderr：%s", stderr.String())
		} else if jsonMode {
			runErr = json.Unmarshal(stdout.Bytes(), &result)
			if runErr == nil {
				runErr = validateReview(repository, environment, current, result)
			}
		} else {
			for _, expected := range []string{"同步状态：", "（" + current.Status + "）", result.Sync.Message, "未执行 fetch", "不修改仓库"} {
				if !strings.Contains(stdout.String(), expected) {
					runErr = fmt.Errorf("中文文本缺少 %q：\n%s", expected, stdout.String())
					break
				}
			}
			if current.Status != "uncomparable" && !strings.Contains(stdout.String(), fmt.Sprintf("%d / %d 个提交", current.Ahead, current.Behind)) {
				runErr = errors.Join(runErr, errors.New("中文文本领先/落后数量不正确"))
			}
			for _, suggestion := range result.Sync.Commands {
				if !strings.Contains(stdout.String(), suggestion.Command) {
					runErr = errors.Join(runErr, fmt.Errorf("中文文本缺少独立命令 %q", suggestion.Command))
				}
			}
		}
		if err := errors.Join(runErr, assertUnchanged(repository, environment, before)); err != nil {
			return result, err
		}
	}
	return result, nil
}

func validateReview(repository string, environment []string, current scenario, result reviewJSON) error {
	status := result.Sync
	if result.Base != current.Base || result.Head != current.Current || result.Scope != "committed" {
		return fmt.Errorf("审阅方向或默认 scope 错误：%+v", result)
	}
	if status.Current != current.Current || status.Target != current.Base || status.CurrentRef != "refs/heads/"+current.Current || status.Status != current.Status || status.Ahead != current.Ahead || status.Behind != current.Behind || status.Reason != current.Reason {
		return fmt.Errorf("同步状态与真实提交图不一致：%+v，期望 %+v", status, current)
	}
	targetRef := current.Base
	if !strings.HasPrefix(targetRef, "refs/") {
		targetRef = "refs/heads/" + targetRef
	}
	if status.TargetRef != targetRef || status.Message == "" || len(status.Commands) == 0 {
		return fmt.Errorf("同步目标、解释或建议命令缺失：%+v", status)
	}
	if current.Status == "uncomparable" && len(result.Files) != 0 {
		return errors.New("无法比较时不应伪造可靠文件差异")
	}
	if current.Status != "uncomparable" && (!strings.Contains(status.Message, "未执行 fetch") || !strings.Contains(status.Message, "远端")) {
		return errors.New("同步说明未提示本地快照与非实时远端状态")
	}
	if current.Status == "diverged" && !strings.Contains(status.Message, "冲突") {
		return errors.New("分叉状态缺少冲突警告")
	}
	if !strings.Contains(status.Commands[0].Command, "status --short --branch") {
		return errors.New("首条建议不是工作区只读检查")
	}
	hasMerge := false
	for _, suggestion := range status.Commands {
		if suggestion.Label == "" || !strings.HasPrefix(suggestion.Command, "git -C "+shellQuote(repository)+" ") || strings.ContainsAny(suggestion.Command, "\r\n") {
			return fmt.Errorf("独立命令标签、路径 quoting 或命令边界错误：%+v", suggestion)
		}
		hasMerge = hasMerge || strings.Contains(suggestion.Command, " merge ")
		command := exec.Command("sh", "-n", "-c", suggestion.Command)
		command.Env = environment
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("仅语法检查建议命令失败（未执行建议）：%w\n%s", err, output)
		}
	}
	if hasMerge != (current.Behind > 0) {
		return errors.New("合并建议与同步方向不一致")
	}
	if current.Status == "behind" {
		found := false
		for _, suggestion := range status.Commands {
			found = found || strings.Contains(suggestion.Command, "merge --ff-only -- "+shellQuote(targetRef))
		}
		if !found {
			return errors.New("落后状态缺少仅快进、正确目标的合并建议")
		}
	}
	return nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func startServers(repository string) ([]runningServer, error) {
	repo, err := gitrepo.Open(repository)
	if err != nil {
		return nil, err
	}
	secondary, err := webui.New(repository)
	if err != nil {
		return nil, err
	}
	servers := make([]runningServer, 0, 2)
	for _, frontend := range []struct {
		name  string
		serve func(net.Listener) error
	}{{"root-web", func(listener net.Listener) error { return http.Serve(listener, web.New(repo)) }}, {"cmd-webui", secondary.Serve}} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			for _, server := range servers {
				_ = server.listener.Close()
				<-server.done
			}
			return nil, err
		}
		done := make(chan error, 1)
		go func(serve func(net.Listener) error) { done <- serve(listener) }(frontend.serve)
		servers = append(servers, runningServer{name: frontend.name, url: "http://" + listener.Addr().String(), listener: listener, done: done})
	}
	return servers, nil
}

func exerciseBrowser(script, temporaryRoot, repository string, environment, browserEnvironment []string, server runningServer, current scenario, expected reviewJSON) error {
	if current.MissingRef != "" {
		if _, err := gitOutput(repository, environment, "update-ref", current.MissingRef, "HEAD"); err != nil {
			return err
		}
	}
	before, err := snapshotRepository(repository, environment)
	if err != nil {
		return err
	}
	configuration, err := json.Marshal(struct {
		URL      string     `json:"url"`
		Frontend string     `json:"frontend"`
		Scenario scenario   `json:"scenario"`
		Expected reviewJSON `json:"expected"`
	}{server.url, server.name, current, expected})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "python3", script, string(configuration))
	command.Dir, command.Env = temporaryRoot, browserEnvironment
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	reader := bufio.NewReader(stdout)
	ready, readErr := reader.ReadString('\n')
	initialErr := assertUnchanged(repository, environment, before)
	if readErr != nil || strings.TrimSpace(ready) != "READY" || initialErr != nil {
		cancel()
		_ = command.Wait()
		return errors.Join(fmt.Errorf("浏览器初次审阅未准备好：%q，%v\n%s", ready, readErr, stderr.String()), initialErr)
	}
	if current.MissingRef != "" {
		if _, err := gitOutput(repository, environment, "update-ref", "-d", current.MissingRef); err != nil {
			cancel()
			_ = command.Wait()
			return err
		}
	}
	before, err = snapshotRepository(repository, environment)
	if err != nil {
		cancel()
		_ = command.Wait()
		return err
	}
	_, writeErr := io.WriteString(stdin, "continue\n")
	_ = stdin.Close()
	output, outputErr := io.ReadAll(reader)
	waitErr := command.Wait()
	if waitErr != nil {
		waitErr = fmt.Errorf("真实浏览器失败：%w\n%s%s", waitErr, output, stderr.String())
	}
	return errors.Join(writeErr, outputErr, waitErr, assertUnchanged(repository, environment, before))
}

func gitOutput(repository string, environment []string, args ...string) (string, error) {
	command := exec.Command("git", append([]string{"--no-optional-locks"}, args...)...)
	command.Dir, command.Env = repository, environment
	output, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s：%w\n%s", strings.Join(args, " "), err, output)
	}
	return string(output), nil
}

func snapshotRepository(repository string, environment []string) (repositorySnapshot, error) {
	result := repositorySnapshot{}
	for _, field := range []struct {
		value *string
		args  []string
	}{{&result.branch, []string{"symbolic-ref", "--quiet", "HEAD"}}, {&result.head, []string{"rev-parse", "HEAD"}}, {&result.refs, []string{"for-each-ref", "--format=%(refname) %(objectname) %(symref)"}}, {&result.status, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}}, {&result.indexEntries, []string{"ls-files", "--stage", "-z"}}} {
		output, err := gitOutput(repository, environment, field.args...)
		if err != nil {
			return result, err
		}
		*field.value = output
	}
	var err error
	result.metadata, err = snapshotTree(filepath.Join(repository, ".git"), "objects")
	if err != nil {
		return result, err
	}
	result.files, err = snapshotTree(repository, ".git")
	return result, err
}

func snapshotTree(root, skipped string) (string, error) {
	entries := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(root, path)
		if err != nil || relative == "." {
			return err
		}
		if relative == skipped {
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
		if entry.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			entries = append(entries, fmt.Sprintf("symlink\t%s\t%#o\t%s", relative, info.Mode(), target))
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("快照中存在意外特殊文件 %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		entries = append(entries, fmt.Sprintf("file\t%s\t%#o\t%x", filepath.ToSlash(relative), info.Mode(), sha256.Sum256(data)))
		return nil
	})
	sort.Strings(entries)
	return strings.Join(entries, "\n"), err
}

func assertUnchanged(repository string, environment []string, before repositorySnapshot) error {
	after, err := snapshotRepository(repository, environment)
	if err != nil {
		return err
	}
	changed := make([]string, 0)
	for _, field := range []struct{ name, before, after string }{{"当前分支", before.branch, after.branch}, {"HEAD", before.head, after.head}, {"全部 refs", before.refs, after.refs}, {"status", before.status, after.status}, {"index entries", before.indexEntries, after.indexEntries}, {"Git 元数据/原始 index", before.metadata, after.metadata}, {"工作树内容/权限/符号链接", before.files, after.files}} {
		if field.before != field.after {
			changed = append(changed, field.name)
		}
	}
	if len(changed) != 0 {
		return fmt.Errorf("只读操作改写仓库：%s", strings.Join(changed, "、"))
	}
	return nil
}

const browserSource = `import glob
import json
import os
import sys
import time
from urllib.parse import parse_qs, urlparse
from playwright.sync_api import sync_playwright

configuration = json.loads(sys.argv[1])
scenario = configuration['scenario']
expected = configuration['expected']['sync']
errors = []
reviews = []
sync_readiness_responses = []
branch_diffs = []
labels = {'synced': '已同步', 'ahead': '领先', 'behind': '落后', 'diverged': '已分叉', 'uncomparable': '无法比较'}
executable = os.environ.get('PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH', '')
if not executable:
    candidates = sorted(glob.glob(os.path.expanduser('~/.cache/ms-playwright/chromium-*/chrome-linux64/chrome')))
    if candidates:
        executable = candidates[-1]

with sync_playwright() as playwright:
    launch_options = {'headless': True, 'args': ['--no-sandbox', '--disable-dev-shm-usage']}
    profile_directory = os.environ.get('PLAYWRIGHT_PROFILE_DIR', '')
    if executable:
        launch_options['executable_path'] = executable
    if profile_directory:
        context = playwright.chromium.launch_persistent_context(profile_directory, permissions=['clipboard-read', 'clipboard-write'], viewport={'width': 1440, 'height': 1100}, **launch_options)
        browser = None
    else:
        browser = playwright.chromium.launch(**launch_options)
        context = browser.new_context(permissions=['clipboard-read', 'clipboard-write'], viewport={'width': 1440, 'height': 1100})
    page = context.new_page()
    page.set_default_timeout(20000)
    page.on('pageerror', lambda error: errors.append('pageerror: ' + str(error)))
    page.on('console', lambda message: errors.append('console: ' + message.text) if message.type == 'error' else None)
    page.on('requestfailed', lambda request: errors.append('requestfailed: ' + request.url + ' ' + str(request.failure)))

    def received(response):
        if response.status >= 500:
            errors.append('HTTP ' + str(response.status) + ': ' + response.url)
        path = urlparse(response.url).path
        if path == '/api/worktrees/review':
            reviews.append(response)
        elif path == '/api/worktrees/sync-readiness':
            sync_readiness_responses.append(response)
        elif path == '/api/worktrees/branch-diff':
            branch_diffs.append(response)

    page.on('response', received)
    page.goto(configuration['url'], wait_until='networkidle')
    if configuration['frontend'] == 'root-web':
        page.locator('button[data-action="compare"]').first.click()
        form = page.locator('#review-form, #branch-review-form').first
        form.wait_for(state='visible')
        base = form.locator('select[name="base"]')
        page.wait_for_function("element => element.options.length > 1", arg=base.element_handle())
        deadline = time.monotonic() + 20
        while not reviews and time.monotonic() < deadline:
            page.wait_for_timeout(50)
        assert reviews, '网页没有真正请求 branch-review API'
        page.wait_for_load_state('networkidle')
        options = base.locator('option').evaluate_all('(elements) => elements.map(element => element.value)')
        assert scenario['base'] in options, '真实审阅目标选项缺失: ' + repr(options)
    else:
        form = page.locator('#branch-diff-form')
        form.wait_for(state='visible')
        base = form.locator('select[name="base"]')
        target = form.locator('select[name="target"]')
        page.wait_for_function("element => element.options.length > 1", arg=base.element_handle())
        page.wait_for_function("element => element.options.length > 1", arg=target.element_handle())
        base_options = base.locator('option').evaluate_all('(elements) => elements.map(element => element.value)')
        target_options = target.locator('option').evaluate_all('(elements) => elements.map(element => element.value)')
        assert scenario['base'] in base_options, '真实分支比较目标选项缺失: ' + repr(base_options)
        assert scenario['current'] in target_options, '真实当前分支选项缺失: ' + repr(target_options)

        def requested_sync(response):
            parsed = urlparse(response.url)
            query = parse_qs(parsed.query, keep_blank_values=True)
            return parsed.path == '/api/worktrees/sync-readiness' and query.get('base', [''])[0] == scenario['base'] and query.get('target', [''])[0] == scenario['current']

        def requested_diff(response):
            parsed = urlparse(response.url)
            query = parse_qs(parsed.query, keep_blank_values=True)
            return parsed.path == '/api/worktrees/branch-diff' and query.get('base', [''])[0] == scenario['base'] and query.get('target', [''])[0] == scenario['current']

        def wait_for_response(responses, previous, predicate, message):
            deadline = time.monotonic() + 20
            while time.monotonic() < deadline:
                for response in responses[previous:]:
                    if predicate(response):
                        return response
                page.wait_for_timeout(50)
            raise AssertionError(message)

        base.evaluate('(element, value) => { element.value = value; }', scenario['base'])
        target.evaluate('(element, value) => { element.value = value; }', scenario['current'])
        previous_sync = len(sync_readiness_responses)
        page.evaluate("document.querySelector('#branch-diff-form').dispatchEvent(new Event('change', {bubbles: true}))")
        initial_sync = wait_for_response(sync_readiness_responses, previous_sync, requested_sync, '网页没有真正请求 sync-readiness API')
        assert initial_sync.status == 200, '初始同步状态 API 未成功: ' + str(initial_sync.status)
        page.wait_for_load_state('networkidle')
    print('READY', flush=True)
    assert sys.stdin.readline().strip() == 'continue', '缺少 Go 只读快照握手'

    if configuration['frontend'] == 'root-web':
        def requested_target(response):
            parsed = urlparse(response.url)
            query = parse_qs(parsed.query, keep_blank_values=True)
            return parsed.path == '/api/worktrees/review' and query.get('base', [''])[0] == scenario['base']

        base.select_option(scenario['base'])
        scope = form.locator('input[name="scope"][value="committed"]')
        if scope.count():
            scope.check()
        with page.expect_response(requested_target) as response_info:
            form.locator('button[type="submit"]').click()
        response = response_info.value
        assert response.status == 200, '审阅 API 未成功: ' + str(response.status)
        result = response.json()
        assert result.get('scope') == 'committed', '网页没有请求已提交审阅'
        assert result.get('sync') == expected, '网页 branch-review.sync 不同于双 CLI: ' + repr(result)
        if scenario['status'] == 'uncomparable':
            assert not result.get('files'), '缺引用时伪造了可靠差异'
        panel = page.locator('#review-sync-readiness [data-sync-readiness], #branch-review-sync-readiness [data-sync-readiness]').first
    else:
        compare_button = form.locator('button[type="submit"]')
        remote_base = scenario['base'].startswith('refs/remotes/')
        compare_enabled = compare_button.is_enabled()
        previous_diff = len(branch_diffs)
        if remote_base or scenario['status'] == 'uncomparable' or not compare_enabled:
            previous_sync = len(sync_readiness_responses)
            page.evaluate("document.querySelector('#branch-diff-form').dispatchEvent(new Event('change', {bubbles: true}))")
            sync_response = wait_for_response(sync_readiness_responses, previous_sync, requested_sync, '网页没有重新请求 sync-readiness API')
            assert sync_response.status == 200, '同步状态 API 未成功: ' + str(sync_response.status)
            sync_result = sync_response.json()
            assert sync_result == expected, '网页 sync-readiness 不同于双 CLI: ' + repr(sync_result)
            page.wait_for_timeout(250)
            assert len(branch_diffs) == previous_diff, '同步状态-only 分支比较仍请求了 branch-diff API'
        else:
            previous_sync = len(sync_readiness_responses)
            form.locator('button[type="submit"]').click()
            sync_response = wait_for_response(sync_readiness_responses, previous_sync, requested_sync, '网页没有重新请求 sync-readiness API')
            diff_response = wait_for_response(branch_diffs, previous_diff, requested_diff, '网页没有真正请求 branch-diff API')
            assert sync_response.status == 200, '同步状态 API 未成功: ' + str(sync_response.status)
            sync_result = sync_response.json()
            assert sync_result == expected, '网页 sync-readiness 不同于双 CLI: ' + repr(sync_result)
            assert diff_response.status == 200, '分支比较 API 未成功: ' + str(diff_response.status)
            result = diff_response.json()
            assert result.get('sync') == expected, '网页 branch-diff.sync 不同于双 CLI: ' + repr(result)
        panel = page.locator('#branch-sync-readiness [data-sync-readiness]').first
    page.wait_for_load_state('networkidle')
    panel.wait_for(state='visible')
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        panel_text = panel.inner_text()
        if (expected['message'] in panel_text and scenario['current'] in panel_text and scenario['base'] in panel_text):
            break
        page.wait_for_timeout(50)
    text = panel.inner_text()
    assert labels[scenario['status']] in text, '缺少正确中文状态: ' + text
    assert expected['message'] in text, '缺少对应原因/本地快照说明: ' + text
    assert scenario['current'] in text and scenario['base'] in text, '页面方向错误: ' + text
    assert '不会' in text and ('fetch' in text or '获取' in text), '页面未解释只读边界'
    if scenario['status'] != 'uncomparable':
        assert '当前领先 ' + str(scenario['ahead']) in text, '领先数量不正确: ' + text
        assert '当前落后 ' + str(scenario['behind']) in text, '落后数量不正确: ' + text
    details = panel.locator('[data-sync-commands]')
    if not details.evaluate('(element) => element.open'):
        details.locator('summary').click()
    rows = panel.locator('[data-sync-command]')
    assert rows.count() == len(expected['commands']), '建议命令条数不匹配'
    for index, command in enumerate(expected['commands']):
        row = rows.nth(index)
        assert row.locator('pre').text_content() == command['command'], '建议命令字节/quoting 不匹配'
        row_text = row.inner_text()
        assert command['label'] in row_text, '独立命令缺少解释'
        page.evaluate("navigator.clipboard.writeText('clipboard sentinel')")
        row.locator('button[data-sync-copy-command]').click()
        deadline = time.monotonic() + 5
        copied = ''
        copy_status = ''
        while time.monotonic() < deadline:
            copied = page.evaluate('navigator.clipboard.readText()')
            copy_status = panel.locator('[data-sync-copy-status]').inner_text()
            if copied == command['command'] and '未执行' in copy_status:
                break
            page.wait_for_timeout(25)
        assert copied == command['command'], '真实剪贴板内容与单条命令不一致: ' + repr(copied)
        assert '未执行' in copy_status, '复制后未明确说明命令未执行'
    bulk = panel.locator('button[data-sync-copy]')
    if bulk.count():
        bulk.click()
        expected_bulk = '\n'.join(command['command'] for command in expected['commands'])
        page.wait_for_function('expected => navigator.clipboard.readText().then(text => text === expected)', arg=expected_bulk)
    page.wait_for_load_state('networkidle')
    assert not errors, '\n'.join(errors)
    if configuration['frontend'] == 'root-web':
        assert len(reviews) >= 2, '未通过真实控件重新请求审阅'
    context.close()
    if browser:
        browser.close()
    print('PASS: ' + configuration['frontend'] + ' / ' + scenario['name'], flush=True)
`
