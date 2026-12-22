package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
	"github.com/zhyzx35607/branchdock/internal/webui"
)

const (
	reviewPath       = "review.txt"
	reviewContent    = "目标分支的审阅内容\n"
	baseContent      = "共享基线内容\n"
	trackedDirty     = "工作树未提交的修改\n"
	stagedDirty      = "暂存区未提交的修改\n"
	untrackedContent = "未跟踪文件内容\n"
	commitSubject    = "新增审阅文件"
)

type fixture struct {
	name        string
	repository  string
	base        string
	target      string
	baseSHA     string
	targetSHA   string
	expectedURL string
}

type branchDiffResponse struct {
	branch_diff.Result
	CompareURL   string `json:"compare_url"`
	CompareError string `json:"compare_error"`
}

type repositorySnapshot map[string]string

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Branchdock Compare 链接冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("Branchdock Compare 链接冒烟测试通过：CLI、legacy Web、WebUI 和只读仓库快照均已验证。")
}

func run() error {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("获取仓库目录：%w", err)
	}
	temporaryRoot, err := os.MkdirTemp("", "branchdock-compare-link-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(temporaryRoot)

	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("创建隔离 Git 配置：%w", err)
	}
	setIsolatedGitEnvironment(globalConfig)

	binaryPath := filepath.Join(temporaryRoot, "branchdock")
	if err := buildCLI(workingDirectory, binaryPath); err != nil {
		return err
	}

	fixtures := []struct {
		name        string
		base        string
		target      string
		remote      string
		expectedURL string
	}{
		{
			name:        "SSH 远程",
			base:        "main",
			target:      "feature",
			remote:      "git@github.com:octocat/branchdock-ssh-smoke.git",
			expectedURL: "https://github.com/octocat/branchdock-ssh-smoke/compare/main...feature",
		},
		{
			name:        "HTTPS 远程",
			base:        "main",
			target:      "feature",
			remote:      "https://github.com/example-owner/branchdock-https-smoke.git",
			expectedURL: "https://github.com/example-owner/branchdock-https-smoke/compare/main...feature",
		},
		{
			name:        "斜杠分支",
			base:        "release/1.x",
			target:      "feature/login",
			remote:      "git@github.com:octocat/branchdock-slash-smoke.git",
			expectedURL: "https://github.com/octocat/branchdock-slash-smoke/compare/release%2F1.x...feature%2Flogin",
		},
		{
			name:   "无远程仓库",
			base:   "main",
			target: "feature/login",
		},
	}

	for index, definition := range fixtures {
		repository := filepath.Join(temporaryRoot, fmt.Sprintf("repository-%d", index+1))
		created, err := createFixture(definition.name, repository, definition.base, definition.target, definition.remote, definition.expectedURL)
		if err != nil {
			return err
		}
		if err := exerciseFixture(binaryPath, created, index == 0); err != nil {
			return err
		}
		fmt.Printf("场景 %s：通过\n", created.name)
	}
	return nil
}

func setIsolatedGitEnvironment(globalConfig string) {
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if ok && strings.HasPrefix(key, "GIT_") {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.Setenv("GIT_CONFIG_GLOBAL", globalConfig)
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_TERMINAL_PROMPT", "0")
	_ = os.Setenv("LC_ALL", "C")
}

func buildCLI(workingDirectory, binaryPath string) error {
	command := exec.Command("go", "build", "-o", binaryPath, ".")
	command.Dir = workingDirectory
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("构建根 CLI 失败：%w\n%s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func createFixture(name, repository, base, target, remote, expectedURL string) (fixture, error) {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return fixture{}, fmt.Errorf("创建 %s 仓库目录：%w", name, err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=" + base},
		{"config", "user.name", "Branchdock Compare Smoke"},
		{"config", "user.email", "branchdock-compare-smoke@example.invalid"},
		{"config", "commit.gpgsign", "false"},
		{"config", "tag.gpgsign", "false"},
		{"config", "core.hooksPath", "/dev/null"},
	} {
		if _, err := gitOutput(repository, args...); err != nil {
			return fixture{}, fmt.Errorf("初始化 %s 仓库：%w", name, err)
		}
	}

	if err := writeFixtureFile(repository, "tracked.txt", baseContent); err != nil {
		return fixture{}, err
	}
	if err := writeFixtureFile(repository, "staged.txt", baseContent); err != nil {
		return fixture{}, err
	}
	if _, err := gitOutput(repository, "add", "tracked.txt", "staged.txt"); err != nil {
		return fixture{}, fmt.Errorf("暂存 %s 基线文件：%w", name, err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", "建立分支比较基线"); err != nil {
		return fixture{}, fmt.Errorf("提交 %s 基线：%w", name, err)
	}
	baseSHA, err := gitOutput(repository, "rev-parse", "HEAD")
	if err != nil {
		return fixture{}, fmt.Errorf("读取 %s 基线提交：%w", name, err)
	}

	if _, err := gitOutput(repository, "switch", "--quiet", "-c", target); err != nil {
		return fixture{}, fmt.Errorf("创建 %s 目标分支：%w", name, err)
	}
	if err := writeFixtureFile(repository, reviewPath, reviewContent); err != nil {
		return fixture{}, err
	}
	if _, err := gitOutput(repository, "add", reviewPath); err != nil {
		return fixture{}, fmt.Errorf("暂存 %s 目标文件：%w", name, err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", commitSubject); err != nil {
		return fixture{}, fmt.Errorf("提交 %s 目标文件：%w", name, err)
	}
	targetSHA, err := gitOutput(repository, "rev-parse", "HEAD")
	if err != nil {
		return fixture{}, fmt.Errorf("读取 %s 目标提交：%w", name, err)
	}
	if _, err := gitOutput(repository, "switch", "--quiet", base); err != nil {
		return fixture{}, fmt.Errorf("切回 %s 基准分支：%w", name, err)
	}
	if err := writeFixtureFile(repository, "tracked.txt", trackedDirty); err != nil {
		return fixture{}, err
	}
	if err := writeFixtureFile(repository, "staged.txt", stagedDirty); err != nil {
		return fixture{}, err
	}
	if _, err := gitOutput(repository, "add", "staged.txt"); err != nil {
		return fixture{}, fmt.Errorf("创建 %s 暂存改动：%w", name, err)
	}
	if err := writeFixtureFile(repository, "untracked.txt", untrackedContent); err != nil {
		return fixture{}, err
	}
	if remote != "" {
		if _, err := gitOutput(repository, "remote", "add", "origin", remote); err != nil {
			return fixture{}, fmt.Errorf("设置 %s 远程仓库：%w", name, err)
		}
	}
	return fixture{
		name:        name,
		repository:  repository,
		base:        base,
		target:      target,
		baseSHA:     strings.TrimSpace(string(baseSHA)),
		targetSHA:   strings.TrimSpace(string(targetSHA)),
		expectedURL: expectedURL,
	}, nil
}

func writeFixtureFile(repository, relativePath, content string) error {
	path := filepath.Join(repository, filepath.FromSlash(relativePath))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入临时文件 %s：%w", relativePath, err)
	}
	return nil
}

func exerciseFixture(binaryPath string, fixture fixture, exactCLIAndLegacy bool) error {
	if err := checkUnchanged(fixture.repository, "CLI 分支差异", func() error {
		output, err := runCLI(binaryPath, fixture.repository, "--base", fixture.base, "--target", fixture.target, "--file", reviewPath)
		if err != nil {
			return err
		}
		return validateCLIOutput(output, fixture, false)
	}); err != nil {
		return fmt.Errorf("场景 %s：%w", fixture.name, err)
	}

	legacyBaseURL, stopLegacy, err := startLegacyServer(fixture.repository)
	if err != nil {
		return fmt.Errorf("场景 %s：启动 legacy Web：%w", fixture.name, err)
	}
	if err := checkUnchanged(fixture.repository, "legacy Web 分支差异", func() error {
		query := url.Values{}
		query.Set("path", fixture.repository)
		query.Set("base", fixture.base)
		query.Set("target", fixture.target)
		response, err := requestBranchDiff(legacyBaseURL + "/api/worktrees/branch-diff?" + query.Encode())
		if err != nil {
			return err
		}
		return validateAPIResponse(response, fixture, false)
	}); err != nil {
		_ = stopLegacy()
		return fmt.Errorf("场景 %s：%w", fixture.name, err)
	}
	if exactCLIAndLegacy {
		if err := checkUnchanged(fixture.repository, "legacy Web 精确端点", func() error {
			query := url.Values{}
			query.Set("path", fixture.repository)
			query.Set("range", fixture.baseSHA+".."+fixture.targetSHA)
			response, err := requestBranchDiff(legacyBaseURL + "/api/worktrees/branch-diff?" + query.Encode())
			if err != nil {
				return err
			}
			if err := validateAPIResponse(response, fixture, true); err != nil {
				return err
			}
			if response.CompareURL != "" {
				return fmt.Errorf("精确端点响应包含 Compare URL：%q", response.CompareURL)
			}
			return nil
		}); err != nil {
			_ = stopLegacy()
			return fmt.Errorf("场景 %s：%w", fixture.name, err)
		}
	}
	if err := stopLegacy(); err != nil {
		return fmt.Errorf("场景 %s：停止 legacy Web：%w", fixture.name, err)
	}

	webUIBaseURL, stopWebUI, err := startWebUIServer(fixture.repository)
	if err != nil {
		return fmt.Errorf("场景 %s：启动 WebUI：%w", fixture.name, err)
	}
	if err := checkUnchanged(fixture.repository, "WebUI 分支差异", func() error {
		query := url.Values{}
		query.Set("base", fixture.base)
		query.Set("target", fixture.target)
		response, err := requestBranchDiff(webUIBaseURL + "/api/worktrees/branch-diff?" + query.Encode())
		if err != nil {
			return err
		}
		return validateAPIResponse(response, fixture, false)
	}); err != nil {
		_ = stopWebUI()
		return fmt.Errorf("场景 %s：%w", fixture.name, err)
	}
	if err := stopWebUI(); err != nil {
		return fmt.Errorf("场景 %s：停止 WebUI：%w", fixture.name, err)
	}

	if exactCLIAndLegacy {
		if err := checkUnchanged(fixture.repository, "CLI 精确端点", func() error {
			output, err := runCLI(binaryPath, fixture.repository, "--base-ref", fixture.baseSHA, "--target-ref", fixture.targetSHA, "--file", reviewPath)
			if err != nil {
				return err
			}
			return validateCLIOutput(output, fixture, true)
		}); err != nil {
			return fmt.Errorf("场景 %s：%w", fixture.name, err)
		}
	}
	return nil
}

func runCLI(binaryPath, repository string, arguments ...string) (string, error) {
	args := append([]string{"branch-diff", "--repo", repository}, arguments...)
	command := exec.Command(binaryPath, args...)
	command.Dir = repository
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	output := stdout.String() + stderr.String()
	if err != nil {
		return output, fmt.Errorf("CLI 命令失败：%w\n%s", err, strings.TrimSpace(output))
	}
	return output, nil
}

func validateCLIOutput(output string, fixture fixture, exact bool) error {
	if !strings.Contains(output, reviewPath) || !strings.Contains(output, strings.TrimSpace(reviewContent)) {
		return fmt.Errorf("CLI 输出缺少目标文件或内容：%s", output)
	}
	if strings.Contains(output, trackedDirty) || strings.Contains(output, stagedDirty) || strings.Contains(output, untrackedContent) {
		return fmt.Errorf("CLI 输出包含工作树或暂存区改动：%s", output)
	}
	if exact {
		if !strings.Contains(output, "精确端点比较："+fixture.baseSHA+".."+fixture.targetSHA) {
			return fmt.Errorf("CLI 精确模式缺少端点范围：%s", output)
		}
		if strings.Contains(output, "https://github.com/") {
			return fmt.Errorf("CLI 精确模式包含 Compare URL：%s", output)
		}
		return nil
	}
	if !strings.Contains(output, "比较范围："+fixture.base+"..."+fixture.target) {
		return fmt.Errorf("CLI 输出缺少比较范围：%s", output)
	}
	if fixture.expectedURL == "" {
		if !strings.Contains(output, "仓库未配置远程仓库，无法生成 GitHub Compare 链接") {
			return fmt.Errorf("CLI 输出缺少无远程提示：%s", output)
		}
	} else if !strings.Contains(output, fixture.expectedURL) {
		return fmt.Errorf("CLI 输出缺少 Compare URL %q：%s", fixture.expectedURL, output)
	}
	return nil
}

func requestBranchDiff(endpoint string) (branchDiffResponse, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get(endpoint)
	if err != nil {
		return branchDiffResponse{}, fmt.Errorf("请求 %s：%w", endpoint, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return branchDiffResponse{}, fmt.Errorf("读取 %s 响应：%w", endpoint, err)
	}
	if response.StatusCode != http.StatusOK {
		return branchDiffResponse{}, fmt.Errorf("请求 %s 返回 HTTP %d：%s", endpoint, response.StatusCode, strings.TrimSpace(string(body)))
	}
	var result branchDiffResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return branchDiffResponse{}, fmt.Errorf("解析 %s 响应：%w\n%s", endpoint, err, strings.TrimSpace(string(body)))
	}
	return result, nil
}

func validateAPIResponse(response branchDiffResponse, fixture fixture, exact bool) error {
	if response.Base != fixture.base && !exact {
		return fmt.Errorf("API 基准端点为 %q，期望 %q", response.Base, fixture.base)
	}
	if response.Target != fixture.target && !exact {
		return fmt.Errorf("API 目标端点为 %q，期望 %q", response.Target, fixture.target)
	}
	if exact {
		if response.Base != fixture.baseSHA || response.Target != fixture.targetSHA {
			return fmt.Errorf("API 精确端点为 %q..%q，期望 %q..%q", response.Base, response.Target, fixture.baseSHA, fixture.targetSHA)
		}
		if response.ComparisonMode != branch_diff.ComparisonModeExactEndpoints {
			return fmt.Errorf("API 精确模式为 %q", response.ComparisonMode)
		}
		if response.ComparisonRange != fixture.baseSHA+".."+fixture.targetSHA {
			return fmt.Errorf("API 精确范围为 %q", response.ComparisonRange)
		}
	} else {
		if response.ComparisonMode != branch_diff.ComparisonModeThreeDot || response.ComparisonRange != fixture.base+"..."+fixture.target {
			return fmt.Errorf("API 三点范围为 %q、%q", response.ComparisonMode, response.ComparisonRange)
		}
	}
	if !response.ReadOnly || response.UncommittedChangesIncluded {
		return fmt.Errorf("API 读写元数据不正确：read_only=%t uncommitted_changes_included=%t", response.ReadOnly, response.UncommittedChangesIncluded)
	}
	if len(response.Files) != 1 || response.Files[0].Path != reviewPath {
		return fmt.Errorf("API 文件清单不正确：%+v", response.Files)
	}
	if !strings.Contains(response.Patch, reviewContent) {
		return fmt.Errorf("API 补丁缺少目标内容：%q", response.Patch)
	}
	if strings.Contains(response.Patch, trackedDirty) || strings.Contains(response.Patch, stagedDirty) || strings.Contains(response.Patch, untrackedContent) {
		return fmt.Errorf("API 补丁包含工作树或暂存区改动：%q", response.Patch)
	}
	if exact {
		if response.Commits != 0 || len(response.TargetCommits) != 0 || len(response.BaseCommits) != 0 {
			return fmt.Errorf("API 精确模式包含提交列表：commits=%d target=%+v base=%+v", response.Commits, response.TargetCommits, response.BaseCommits)
		}
		return nil
	}
	if response.Commits != 1 || len(response.TargetCommits) != 1 || response.TargetCommits[0].Subject != commitSubject {
		return fmt.Errorf("API 提交列表不正确：commits=%d target=%+v", response.Commits, response.TargetCommits)
	}
	if fixture.expectedURL == "" {
		if response.CompareURL != "" || response.CompareError != "仓库未配置远程仓库，无法生成 GitHub Compare 链接" {
			return fmt.Errorf("API 无远程响应不正确：url=%q error=%q", response.CompareURL, response.CompareError)
		}
	} else if response.CompareURL != fixture.expectedURL || response.CompareError != "" {
		return fmt.Errorf("API Compare 响应不正确：url=%q error=%q，期望 %q", response.CompareURL, response.CompareError, fixture.expectedURL)
	}
	return nil
}

func startLegacyServer(repository string) (string, func() error, error) {
	repo, err := gitrepo.Open(repository)
	if err != nil {
		return "", nil, err
	}
	server := &http.Server{Handler: web.New(repo)}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	stop := func() error {
		closeErr := server.Close()
		serveErr := <-serveDone
		if closeErr != nil {
			return closeErr
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) && !errors.Is(serveErr, net.ErrClosed) {
			return serveErr
		}
		return nil
	}
	return "http://" + listener.Addr().String(), stop, nil
}

func startWebUIServer(repository string) (string, func() error, error) {
	server, err := webui.New(repository)
	if err != nil {
		return "", nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	stop := func() error {
		closeErr := listener.Close()
		serveErr := <-serveDone
		if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			return closeErr
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) && !errors.Is(serveErr, net.ErrClosed) {
			return serveErr
		}
		return nil
	}
	return "http://" + listener.Addr().String(), stop, nil
}

func checkUnchanged(repository, operation string, action func() error) error {
	before, err := snapshotRepository(repository)
	if err != nil {
		return fmt.Errorf("%s 前读取仓库快照：%w", operation, err)
	}
	actionErr := action()
	after, snapshotErr := snapshotRepository(repository)
	if snapshotErr != nil {
		return fmt.Errorf("%s 后读取仓库快照：%w", operation, snapshotErr)
	}
	if differences := snapshotDifferences(before, after); len(differences) > 0 {
		return fmt.Errorf("%s 改变了仓库状态：%s", operation, strings.Join(differences, ", "))
	}
	if actionErr != nil {
		return fmt.Errorf("%s：%w", operation, actionErr)
	}
	return nil
}

func snapshotRepository(repository string) (repositorySnapshot, error) {
	snapshot := repositorySnapshot{}
	head, err := gitOutput(repository, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("读取 HEAD：%w", err)
	}
	snapshot["HEAD symbolic ref"] = string(head)
	headCommit, err := gitOutput(repository, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("读取 HEAD 提交：%w", err)
	}
	snapshot["HEAD commit"] = string(headCommit)
	refs, err := gitOutput(repository, "for-each-ref", "--format=%(refname)=%(objectname)")
	if err != nil {
		return nil, fmt.Errorf("读取 refs：%w", err)
	}
	refLines := strings.Split(strings.TrimSuffix(string(refs), "\n"), "\n")
	sort.Strings(refLines)
	snapshot["refs"] = strings.Join(refLines, "\n")
	status, err := gitOutput(repository, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return nil, fmt.Errorf("读取状态：%w", err)
	}
	snapshot["status"] = string(status)
	unstaged, err := gitOutput(repository, "diff", "--binary")
	if err != nil {
		return nil, fmt.Errorf("读取未暂存差异：%w", err)
	}
	snapshot["unstaged diff"] = digest(unstaged)
	staged, err := gitOutput(repository, "diff", "--cached", "--binary")
	if err != nil {
		return nil, fmt.Errorf("读取暂存差异：%w", err)
	}
	snapshot["staged diff"] = digest(staged)

	gitDirectory, err := gitOutput(repository, "rev-parse", "--git-dir")
	if err != nil {
		return nil, fmt.Errorf("读取 Git 目录：%w", err)
	}
	gitDirectoryPath := strings.TrimSpace(string(gitDirectory))
	if !filepath.IsAbs(gitDirectoryPath) {
		gitDirectoryPath = filepath.Join(repository, gitDirectoryPath)
	}
	for _, name := range []string{"HEAD", "index", "config"} {
		content, err := os.ReadFile(filepath.Join(gitDirectoryPath, name))
		if err != nil {
			return nil, fmt.Errorf("读取 .git/%s：%w", name, err)
		}
		snapshot["raw .git/"+name] = digest(content)
	}

	err = filepath.WalkDir(repository, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(repository, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		if relative == ".git" || strings.HasPrefix(relative, ".git"+string(filepath.Separator)) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		key := "working tree/" + filepath.ToSlash(relative)
		if entry.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			snapshot[key] = fmt.Sprintf("symlink mode=%#o target=%s", info.Mode().Perm(), target)
			return nil
		}
		if info.IsDir() {
			snapshot[key] = fmt.Sprintf("directory mode=%#o", info.Mode().Perm())
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snapshot[key] = fmt.Sprintf("file mode=%#o bytes=%d sha256=%s", info.Mode().Perm(), len(content), digest(content))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("读取工作树：%w", err)
	}
	return snapshot, nil
}

func snapshotDifferences(before, after repositorySnapshot) []string {
	keys := make(map[string]struct{}, len(before)+len(after))
	for key := range before {
		keys[key] = struct{}{}
	}
	for key := range after {
		keys[key] = struct{}{}
	}
	differences := make([]string, 0)
	for key := range keys {
		if before[key] != after[key] {
			differences = append(differences, key)
		}
	}
	sort.Strings(differences)
	return differences
}

func digest(content []byte) string {
	hash := sha256.Sum256(content)
	return hex.EncodeToString(hash[:])
}

func gitOutput(repository string, arguments ...string) ([]byte, error) {
	args := append([]string{"--no-optional-locks", "-C", repository}, arguments...)
	command := exec.Command("git", args...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return nil, errors.New(message)
		}
		return nil, err
	}
	return output, nil
}
