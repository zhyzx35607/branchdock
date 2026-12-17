package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type worktreeOverview struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Dirty   bool   `json:"dirty"`
	Main    bool   `json:"main"`
	Current bool   `json:"current"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "worktree overview smoke test failed:", err)
		os.Exit(1)
	}
	fmt.Println("Worktree overview smoke test passed.")
}

func run() error {
	moduleRoot, err := repositoryRoot()
	if err != nil {
		return err
	}
	temporaryRoot, err := os.MkdirTemp("", "branchdock-worktree-overview-")
	if err != nil {
		return fmt.Errorf("create temporary directory: %w", err)
	}
	defer os.RemoveAll(temporaryRoot)

	home := filepath.Join(temporaryRoot, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return fmt.Errorf("create temporary home directory: %w", err)
	}
	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("create isolated Git config: %w", err)
	}
	commandEnv := isolatedEnvironment(home, globalConfig)

	repositoryName := "fixture repo"
	if runtime.GOOS != "windows" {
		repositoryName += " #1?"
	}
	repository := filepath.Join(temporaryRoot, repositoryName)
	expected, err := createFixture(repository, commandEnv)
	if err != nil {
		return err
	}

	cliOutput, err := commandOutput(moduleRoot, commandEnv, "go", "run", "./cmd/branchdock", "worktree", "list", "--root", repository)
	if err != nil {
		return fmt.Errorf("run worktree list CLI: %w", err)
	}
	if err := verifyCLIOutput(string(cliOutput), expected); err != nil {
		return err
	}

	binary := filepath.Join(temporaryRoot, "branchdock")
	if output, err := commandOutput(moduleRoot, commandEnv, "go", "build", "-o", binary, "./cmd/branchdock"); err != nil {
		return fmt.Errorf("build web server executable: %w\n%s", err, output)
	}
	if err := verifyWebServer(binary, repository, commandEnv, expected); err != nil {
		return err
	}
	return nil
}

func repositoryRoot() (string, error) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("locate smoke script source")
	}
	root, err := filepath.Abs(filepath.Join(filepath.Dir(sourceFile), ".."))
	if err != nil {
		return "", fmt.Errorf("locate repository root: %w", err)
	}
	return root, nil
}

func isolatedEnvironment(home, globalConfig string) []string {
	keys := map[string]string{
		"HOME":                home,
		"GIT_CONFIG_GLOBAL":   globalConfig,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_AUTHOR_NAME":     "Branchdock Smoke Test",
		"GIT_AUTHOR_EMAIL":    "branchdock-smoke@example.invalid",
		"GIT_COMMITTER_NAME":  "Branchdock Smoke Test",
		"GIT_COMMITTER_EMAIL": "branchdock-smoke@example.invalid",
	}
	environment := make([]string, 0, len(os.Environ())+len(keys))
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if _, overridden := keys[key]; ok && overridden {
			continue
		}
		environment = append(environment, entry)
	}
	for key, value := range keys {
		environment = append(environment, key+"="+value)
	}
	return environment
}

func createFixture(repository string, environment []string) ([]worktreeOverview, error) {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return nil, fmt.Errorf("create fixture repository directory: %w", err)
	}
	if output, err := commandOutput("", environment, "git", "init", "--quiet", "--initial-branch=main", repository); err != nil {
		return nil, fmt.Errorf("initialize fixture repository: %w\n%s", err, output)
	}
	for _, args := range [][]string{
		{"config", "user.name", "Branchdock Smoke Test"},
		{"config", "user.email", "branchdock-smoke@example.invalid"},
	} {
		if output, err := gitOutput(repository, environment, args...); err != nil {
			return nil, fmt.Errorf("configure fixture repository: %w\n%s", err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(repository, "base.txt"), []byte("worktree overview fixture\n"), 0o644); err != nil {
		return nil, fmt.Errorf("write fixture commit file: %w", err)
	}
	for _, args := range [][]string{
		{"add", "base.txt"},
		{"commit", "--quiet", "-m", "创建工作区概览冒烟测试基础提交"},
	} {
		if output, err := gitOutput(repository, environment, args...); err != nil {
			return nil, fmt.Errorf("create fixture commit: %w\n%s", err, output)
		}
	}

	cleanPath := filepath.Join(filepath.Dir(repository), "linked clean")
	dirtyPath := filepath.Join(filepath.Dir(repository), "linked dirty")
	for _, args := range [][]string{
		{"worktree", "add", "--quiet", "-b", "feature/clean", cleanPath},
		{"worktree", "add", "--quiet", "-b", "feature/dirty", dirtyPath},
	} {
		if output, err := gitOutput(repository, environment, args...); err != nil {
			return nil, fmt.Errorf("create linked fixture worktree: %w\n%s", err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(dirtyPath, "untracked.txt"), []byte("dirty\n"), 0o644); err != nil {
		return nil, fmt.Errorf("make linked worktree dirty: %w", err)
	}

	return []worktreeOverview{
		{Path: repository, Branch: "main", Main: true, Current: true},
		{Path: cleanPath, Branch: "feature/clean"},
		{Path: dirtyPath, Branch: "feature/dirty", Dirty: true},
	}, nil
}

func gitOutput(repository string, environment []string, args ...string) ([]byte, error) {
	gitArgs := append([]string{"-C", repository}, args...)
	return commandOutput("", environment, "git", gitArgs...)
}

func commandOutput(directory string, environment []string, name string, args ...string) ([]byte, error) {
	command := exec.Command(name, args...)
	command.Dir = directory
	command.Env = environment
	output, err := command.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return output, nil
}

func verifyCLIOutput(output string, expected []worktreeOverview) error {
	lines := strings.Split(output, "\n")
	for _, item := range expected {
		status := "无"
		if item.Dirty {
			status = "有"
		}
		found := false
		mainMarkersFound := false
		for _, line := range lines {
			if strings.Contains(line, item.Path) && strings.Contains(line, item.Branch) && strings.Contains(line, status) {
				found = true
				mainMarkersFound = strings.Contains(line, "主工作区") && strings.Contains(line, "当前工作区")
				if !item.Main || mainMarkersFound {
					break
				}
			}
		}
		if !found {
			return fmt.Errorf("worktree list output omitted expected %s entry with status %q:\n%s", item.Branch, status, output)
		}
		if item.Main && !mainMarkersFound {
			return fmt.Errorf("main worktree row omitted main/current markers:\n%s", output)
		}
	}
	return nil
}

func verifyWebServer(binary, repository string, environment []string, expected []worktreeOverview) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("reserve loopback port: %w", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return fmt.Errorf("release loopback port: %w", err)
	}

	var stdout, stderr bytes.Buffer
	server := exec.Command(binary, "web", "--root", repository, "--addr", address)
	server.Env = environment
	server.Stdout = &stdout
	server.Stderr = &stderr
	if err := server.Start(); err != nil {
		return fmt.Errorf("start web server: %w", err)
	}
	defer func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	}()

	baseURL := "http://" + address
	client := &http.Client{Timeout: 2 * time.Second}
	if err := waitForServer(client, baseURL, 10*time.Second); err != nil {
		return fmt.Errorf("wait for web server: %w\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	page, status, err := getURL(client, baseURL+"/")
	if err != nil {
		return fmt.Errorf("get web page: %w", err)
	}
	pageHTML := string(page)
	if status != http.StatusOK || !strings.Contains(pageHTML, "Branchdock 工作区搜索") {
		return fmt.Errorf("web page returned status %d or missing expected title", status)
	}
	for _, fragment := range []string{
		`<section class="result worktree-overview"`,
		`<table>`,
		`<tbody id="worktree-overview-rows">`,
		"主工作区",
		"当前工作区",
		"仓库中没有可用工作区。",
		`emptyCell.colSpan = 5;`,
		"打开工作区",
		`fetch('/api/worktrees/open'`,
		`method: 'POST'`,
		`JSON.stringify({path: worktree.path})`,
		"复制路径",
		`navigator.clipboard.writeText(worktree.path)`,
	} {
		if !strings.Contains(pageHTML, fragment) {
			return fmt.Errorf("web page omitted worktree overview fragment %q", fragment)
		}
	}

	body, status, err := getURL(client, baseURL+"/api/worktree-overview")
	if err != nil {
		return fmt.Errorf("get worktree overview API: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("worktree overview API returned HTTP %d: %s", status, body)
	}
	var actual []worktreeOverview
	if err := json.Unmarshal(body, &actual); err != nil {
		return fmt.Errorf("decode worktree overview API response: %w\n%s", err, body)
	}
	if len(actual) != len(expected) {
		return fmt.Errorf("worktree overview API returned %d entries, want %d: %s", len(actual), len(expected), body)
	}
	byPath := make(map[string]worktreeOverview, len(actual))
	for _, item := range actual {
		byPath[item.Path] = item
	}
	for _, want := range expected {
		got, ok := byPath[want.Path]
		if !ok {
			return fmt.Errorf("worktree overview API omitted path %q: %s", want.Path, body)
		}
		if got.Branch != want.Branch || got.Dirty != want.Dirty || got.Main != want.Main || got.Current != want.Current {
			return fmt.Errorf("worktree overview API entry for %q = %+v, want %+v", want.Path, got, want)
		}
	}

	request, err := http.NewRequest(http.MethodGet, baseURL+"/api/worktrees/open", nil)
	if err != nil {
		return fmt.Errorf("create open endpoint request: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("check open endpoint route: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed || response.Header.Get("Allow") != http.MethodPost {
		body, _ := io.ReadAll(response.Body)
		return fmt.Errorf("open endpoint returned HTTP %d with Allow %q, want 405 and POST: %s", response.StatusCode, response.Header.Get("Allow"), body)
	}
	return nil
}

func waitForServer(client *http.Client, baseURL string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		response, err := client.Get(baseURL + "/")
		if err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				return fmt.Errorf("server readiness request returned HTTP %d", response.StatusCode)
			}
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("timed out waiting for HTTP response")
}

func getURL(client *http.Client, url string) ([]byte, int, error) {
	response, err := client.Get(url)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, response.StatusCode, err
	}
	return body, response.StatusCode, nil
}
