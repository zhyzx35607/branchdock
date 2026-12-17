package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestE2EWorktreeLifecycle(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repository with spaces")
	worktreePath := filepath.Join(temp, "feature workspace with spaces")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "init", "-b", "main")
	git(t, repoPath, "config", "user.name", "Branchdock Test")
	git(t, repoPath, "config", "user.email", "branchdock-test")
	if err := os.WriteFile(filepath.Join(repoPath, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "add", "base.txt")
	git(t, repoPath, "commit", "-m", "初始化仓库")

	cli := filepath.Join(temp, "branchdock")
	build := exec.Command("go", "build", "-o", cli, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 CLI 失败：%v\n%s", err, output)
	}
	create := exec.Command(cli, "create", "--repo", repoPath, "--branch", "feature/e2e", "--base", "main", "--path", worktreePath)
	if output, err := create.CombinedOutput(); err != nil {
		t.Fatalf("CLI 创建工作区失败：%v\n%s", err, output)
	} else if !strings.Contains(string(output), worktreePath) || !strings.Contains(string(output), "关联分支：feature/e2e") || !strings.Contains(string(output), "cd ") {
		t.Fatalf("CLI 未输出目录、关联分支及切换命令：%s", output)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "base.txt"), []byte("base\nfeature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "feature.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, worktreePath, "add", "base.txt", "feature.txt")
	git(t, worktreePath, "commit", "-m", "添加功能变更")
	listCommand := exec.Command(cli, "list", "--repo", repoPath)
	listOutput, err := listCommand.CombinedOutput()
	if err != nil {
		t.Fatalf("CLI 列出工作区失败：%v\n%s", err, listOutput)
	}
	output := string(listOutput)
	for _, expected := range []string{"主工作区", "feature/e2e", "比较目标", "领先提交数", "文件数", "新增行", "删除行", "摘要说明"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("CLI 工作区列表缺少 %q：%s", expected, output)
		}
	}
	mainRow, mainBranchIndex := worktreeListRow(output, "main")
	if mainBranchIndex < 0 || len(mainRow) <= mainBranchIndex+8 || mainRow[mainBranchIndex+3] != "—" || mainRow[mainBranchIndex+5] != "—" || mainRow[mainBranchIndex+8] == "—" || mainRow[mainBranchIndex+8] == "摘要暂不可用" {
		t.Fatalf("CLI 主工作区摘要未正确显示干净状态：%v\n%s", mainRow, output)
	}
	featureRow, featureBranchIndex := worktreeListRow(output, "feature/e2e")
	if featureBranchIndex < 0 || len(featureRow) <= featureBranchIndex+8 {
		t.Fatalf("CLI 列表缺少 feature/e2e 工作区行：%v\n%s", featureRow, output)
	}
	if got := strings.Join(featureRow[featureBranchIndex+1:featureBranchIndex+9], " "); got != "main 0 1 0 2 3 0 —" {
		t.Fatalf("CLI feature 工作区摘要 = %q，想要目标/未提交/领先/落后/文件/+行/-行/说明：%s", got, output)
	}

	server := newWorktreeAPI(t, repoPath)
	defer server.Close()
	apiWorktreePath := filepath.Join(temp, "web-created workspace")
	apiCreateBody, _ := json.Marshal(map[string]any{"branch": "feature/web-e2e", "base": "main", "path": apiWorktreePath, "new_branch": true})
	apiCreateStatus, apiCreateResult := apiResponse(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees", apiCreateBody)
	var createdWorktree struct {
		Path   string `json:"path"`
		Branch string `json:"branch"`
	}
	if apiCreateStatus != http.StatusCreated || json.Unmarshal(apiCreateResult, &createdWorktree) != nil || createdWorktree.Path != apiWorktreePath || createdWorktree.Branch != "feature/web-e2e" {
		t.Fatalf("网页创建接口未返回工作区路径和关联分支：状态 %d，响应 %s", apiCreateStatus, apiCreateResult)
	}
	if got := strings.TrimSpace(git(t, apiWorktreePath, "branch", "--show-current")); got != "feature/web-e2e" {
		t.Fatalf("网页创建的工作区未关联目标分支：%s", got)
	}
	if got := strings.TrimSpace(git(t, repoPath, "branch", "--show-current")); got != "main" {
		t.Fatalf("网页创建工作区改变了原工作区分支：%s", got)
	}
	if got := strings.TrimSpace(git(t, repoPath, "rev-parse", "HEAD")); got != strings.TrimSpace(git(t, repoPath, "rev-parse", "main")) {
		t.Fatalf("网页创建工作区改变了原工作区 HEAD：%s", got)
	}
	list := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees", nil)
	if !strings.Contains(string(list), worktreePath) || !strings.Contains(string(list), "feature/e2e") || !strings.Contains(string(list), apiWorktreePath) || !strings.Contains(string(list), "feature/web-e2e") {
		t.Fatalf("工作区列表未包含新工作区：%s", list)
	}
	apiRemoveBody, _ := json.Marshal(map[string]any{"path": apiWorktreePath, "confirmed": true})
	apiRemoveStatus, apiRemoveResult := apiResponse(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees/remove", apiRemoveBody)
	if apiRemoveStatus >= 400 {
		t.Fatalf("清理网页创建的工作区失败：状态 %d，响应 %s", apiRemoveStatus, apiRemoveResult)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "notes.txt"), []byte("本地修改\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	query := url.Values{"path": {worktreePath}}
	status := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/status?"+query.Encode(), nil)
	if !strings.Contains(string(status), "notes.txt") {
		t.Fatalf("状态接口未显示未跟踪文件：%s", status)
	}
	diffQuery := url.Values{"path": {worktreePath}, "file": {"notes.txt"}}
	textDiff := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/diff?"+diffQuery.Encode(), nil)
	if !strings.Contains(string(textDiff), "本地修改") {
		t.Fatalf("文本差异接口未显示文件内容：%s", textDiff)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "blob.bin"), []byte{0, 1, 0xff, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	diffQuery.Set("file", "blob.bin")
	binaryDiff := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/diff?"+diffQuery.Encode(), nil)
	var diff struct {
		Binary bool `json:"binary"`
	}
	if err := json.Unmarshal(binaryDiff, &diff); err != nil || !diff.Binary {
		t.Fatalf("二进制差异未标记为 binary：%s (解析错误：%v)", binaryDiff, err)
	}
	removeBody, _ := json.Marshal(map[string]any{"path": worktreePath, "confirmed": true})
	removeResponse, err := server.Client().Post(server.URL+"/api/worktrees/remove", "application/json", bytes.NewReader(removeBody))
	if err != nil {
		t.Fatal(err)
	}
	removeResponse.Body.Close()
	if removeResponse.StatusCode < 400 {
		t.Fatalf("脏工作区移除应被拒绝，状态码为 %d", removeResponse.StatusCode)
	}
	if err := os.Remove(filepath.Join(worktreePath, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(worktreePath, "blob.bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, worktreePath, "add", "feature.txt")
	git(t, worktreePath, "commit", "-m", "新增功能文件")
	comparisonQuery := url.Values{"path": {worktreePath}, "target": {"main"}}
	comparison := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/compare?"+comparisonQuery.Encode(), nil)
	if !strings.Contains(string(comparison), "新增功能文件") || !strings.Contains(string(comparison), "feature.txt") {
		t.Fatalf("分支比较未显示提交及文件差异：%s", comparison)
	}
	removeResponse, err = server.Client().Post(server.URL+"/api/worktrees/remove", "application/json", bytes.NewReader(removeBody))
	if err != nil {
		t.Fatal(err)
	}
	removeResponse.Body.Close()
	if removeResponse.StatusCode >= 400 {
		t.Fatalf("确认后移除干净工作区失败，状态码为 %d", removeResponse.StatusCode)
	}
	if got := git(t, repoPath, "worktree", "list", "--porcelain"); !strings.Contains(got, "worktree "+repoPath) || strings.Contains(got, "worktree "+worktreePath) {
		t.Fatalf("移除后工作区目录状态不正确：%s", got)
	}
	if got := git(t, repoPath, "branch", "--list", "feature/e2e"); strings.TrimSpace(got) != "feature/e2e" {
		t.Fatalf("移除目录时不应删除分支，实际分支列表：%s", got)
	}

	git(t, repoPath, "branch", "existing", "main")
	existingPath := filepath.Join(temp, "existing branch workspace")
	existing := exec.Command(cli, "create", "--repo", repoPath, "--branch", "existing", "--base", "main", "--existing", "--path", existingPath)
	if output, err := existing.CombinedOutput(); err != nil {
		t.Fatalf("CLI 使用已有分支创建工作区失败：%v\n%s", err, output)
	}
	if !strings.Contains(git(t, repoPath, "worktree", "list", "--porcelain"), existingPath) {
		t.Fatal("已有分支工作区未创建在包含空格的目录中")
	}
	git(t, repoPath, "worktree", "remove", existingPath)
	if !strings.Contains(git(t, repoPath, "worktree", "list", "--porcelain"), "worktree "+repoPath) {
		t.Fatal("移除关联工作区后主工作区应仍然保留")
	}
}

func TestListWorktreeChangeSummaryUsesUnavailableMessage(t *testing.T) {
	worktree := gitrepo.Worktree{SummaryStatus: "unavailable", SummaryMessage: "无法读取差异"}
	ahead, files, insertions, deletions, message := listWorktreeChangeSummary(worktree)
	if ahead != "—" || files != "—" || insertions != "—" || deletions != "—" || message != "无法读取差异" {
		t.Fatalf("unavailable summary = %q/%q/%q/%q/%q, want message and no misleading zero counts", ahead, files, insertions, deletions, message)
	}
}

func worktreeListRow(output, branch string) ([]string, int) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		for index, field := range fields {
			if field == branch {
				return fields, index
			}
		}
	}
	return nil, -1
}

func TestE2ECommitPick(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "提交挑选仓库")
	sourcePath := filepath.Join(temp, "来源工作区")
	targetPath := filepath.Join(temp, "目标工作区")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "init", "-b", "main")
	git(t, repoPath, "config", "user.name", "Branchdock Test")
	git(t, repoPath, "config", "user.email", "branchdock-test")
	if err := os.WriteFile(filepath.Join(repoPath, "冲突.txt"), []byte("共同起点\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "add", "冲突.txt")
	git(t, repoPath, "commit", "-m", "初始化挑选测试仓库")
	git(t, repoPath, "worktree", "add", "-b", "feature/source", sourcePath, "main")
	git(t, repoPath, "worktree", "add", "-b", "feature/target", targetPath, "main")

	writeCommit := func(name, content, message string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(sourcePath, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, sourcePath, "add", name)
		git(t, sourcePath, "commit", "-m", message)
		return strings.TrimSpace(git(t, sourcePath, "rev-parse", "HEAD"))
	}
	cliCommit := writeCommit("cli.txt", "来自命令行\n", "新增命令行挑选文件")
	webCommit := writeCommit("web.txt", "来自网页\n", "新增网页挑选文件")
	conflictCommit := writeCommit("冲突.txt", "来源分支内容\n", "更新冲突文件")

	cli := filepath.Join(temp, "branchdock")
	build := exec.Command("go", "build", "-o", cli, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 CLI 失败：%v\n%s", err, output)
	}
	applyCLI := exec.Command(cli, "pick", "apply", "--path", targetPath, "--branch", "feature/source", "--commit", cliCommit)
	if output, err := applyCLI.CombinedOutput(); err != nil {
		t.Fatalf("CLI 挑选提交失败：%v\n%s", err, output)
	}
	if !strings.Contains(git(t, targetPath, "log", "-1", "--format=%s"), "新增命令行挑选文件") {
		t.Fatal("CLI 未将来源提交应用到目标工作区")
	}
	if content, err := os.ReadFile(filepath.Join(targetPath, "cli.txt")); err != nil || string(content) != "来自命令行\n" {
		t.Fatalf("CLI 挑选后的文件内容错误：%q (err=%v)", content, err)
	}

	server := newWorktreeAPI(t, repoPath)
	defer server.Close()
	page := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/", nil)
	if !strings.Contains(string(page), "挑选提交") {
		t.Fatal("网页未显示挑选提交入口")
	}
	branches := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/pick/branches?path="+url.QueryEscape(targetPath), nil)
	if !strings.Contains(string(branches), "feature/source") {
		t.Fatalf("网页分支列表缺少来源分支：%s", branches)
	}
	query := url.Values{"path": {targetPath}, "branch": {"feature/source"}}
	commits := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/pick/commits?"+query.Encode(), nil)
	var commitList []struct {
		Hash    string `json:"hash"`
		Subject string `json:"subject"`
		Author  string `json:"author"`
		Date    string `json:"date"`
		Files   []struct {
			Path   string `json:"path"`
			Status string `json:"status"`
		} `json:"files"`
	}
	if err := json.Unmarshal(commits, &commitList); err != nil {
		t.Fatalf("无法解析网页提交列表：%v\n%s", err, commits)
	}
	var foundWebCommit bool
	for _, commit := range commitList {
		if commit.Hash == webCommit && commit.Subject == "新增网页挑选文件" && commit.Author != "" && commit.Date != "" && len(commit.Files) == 1 && commit.Files[0].Path == "web.txt" {
			foundWebCommit = true
		}
	}
	if !foundWebCommit {
		t.Fatalf("提交列表未包含完整的网页提交详情：%s", commits)
	}
	applyBody, _ := json.Marshal(map[string]string{"path": targetPath, "branch": "feature/source", "hash": webCommit})
	var applyResult struct {
		Applied bool `json:"applied"`
	}
	webResult := apiRequest(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees/pick/apply", applyBody)
	if err := json.Unmarshal(webResult, &applyResult); err != nil || !applyResult.Applied {
		t.Fatalf("网页挑选未报告成功：%s (解析错误：%v)", webResult, err)
	}
	if !strings.Contains(git(t, targetPath, "log", "-1", "--format=%s"), "新增网页挑选文件") {
		t.Fatal("网页未将提交应用到目标工作区")
	}
	if content, err := os.ReadFile(filepath.Join(targetPath, "web.txt")); err != nil || string(content) != "来自网页\n" {
		t.Fatalf("网页挑选后的文件内容错误：%q (err=%v)", content, err)
	}

	if err := os.WriteFile(filepath.Join(targetPath, "冲突.txt"), []byte("目标分支内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, targetPath, "add", "冲突.txt")
	git(t, targetPath, "commit", "-m", "更新目标冲突文件")
	targetConflictHead := strings.TrimSpace(git(t, targetPath, "rev-parse", "HEAD"))
	conflictBody, _ := json.Marshal(map[string]string{"path": targetPath, "branch": "feature/source", "hash": conflictCommit})
	status, conflictJSON := apiResponse(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees/pick/apply", conflictBody)
	var conflictResult struct {
		Conflict      bool     `json:"conflict"`
		ConflictFiles []string `json:"conflict_files"`
	}
	if status != http.StatusConflict || json.Unmarshal(conflictJSON, &conflictResult) != nil || !conflictResult.Conflict || !strings.Contains(strings.Join(conflictResult.ConflictFiles, " "), "冲突.txt") {
		t.Fatalf("网页未展示真实冲突文件：状态 %d，响应 %s", status, conflictJSON)
	}
	if got := git(t, targetPath, "ls-files", "-u", "--", "冲突.txt"); got == "" {
		t.Fatal("Git 索引中未留下冲突文件的未合并条目")
	}
	blockedCLI := exec.Command(cli, "pick", "apply", "--path", targetPath, "--branch", "feature/source", "--commit", cliCommit)
	blockedOutput, err := blockedCLI.CombinedOutput()
	if err == nil || !strings.Contains(string(blockedOutput), "未完成") {
		t.Fatalf("已有冲突操作时应明确提示先完成当前操作：err=%v，输出=%s", err, blockedOutput)
	}
	if err := os.WriteFile(filepath.Join(targetPath, "冲突.txt"), []byte("手工解决后的内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, targetPath, "add", "冲突.txt")
	continueBody, _ := json.Marshal(map[string]string{"path": targetPath})
	continued := apiRequest(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees/pick/continue", continueBody)
	var continueResult struct {
		Applied bool `json:"applied"`
	}
	if err := json.Unmarshal(continued, &continueResult); err != nil || !continueResult.Applied {
		t.Fatalf("冲突解决后继续失败：%s (解析错误：%v)", continued, err)
	}
	if content, err := os.ReadFile(filepath.Join(targetPath, "冲突.txt")); err != nil || string(content) != "手工解决后的内容\n" {
		t.Fatalf("继续后的冲突文件内容错误：%q (err=%v)", content, err)
	}
	if status := git(t, targetPath, "status", "--porcelain"); status != "" {
		t.Fatalf("继续完成后 Git 状态应干净：%s", status)
	}

	git(t, targetPath, "reset", "--hard", targetConflictHead)
	applyConflictCLI := exec.Command(cli, "pick", "apply", "--path", targetPath, "--branch", "feature/source", "--commit", conflictCommit)
	conflictOutput, err := applyConflictCLI.CombinedOutput()
	if err == nil || !strings.Contains(string(conflictOutput), "冲突.txt") {
		t.Fatalf("CLI 冲突时应报告文件且返回失败：err=%v，输出=%s", err, conflictOutput)
	}
	abortCLI := exec.Command(cli, "pick", "abort", "--path", targetPath)
	if output, err := abortCLI.CombinedOutput(); err != nil {
		t.Fatalf("CLI 放弃冲突操作失败：%v\n%s", err, output)
	}
	if head := strings.TrimSpace(git(t, targetPath, "rev-parse", "HEAD")); head != targetConflictHead {
		t.Fatalf("放弃后 HEAD 未恢复：得到 %s，预期 %s", head, targetConflictHead)
	}
	if content, err := os.ReadFile(filepath.Join(targetPath, "冲突.txt")); err != nil || string(content) != "目标分支内容\n" {
		t.Fatalf("放弃后文件未恢复：%q (err=%v)", content, err)
	}
	if status := git(t, targetPath, "status", "--porcelain"); status != "" {
		t.Fatalf("放弃后 Git 状态应干净：%s", status)
	}
}

func newWorktreeAPI(t *testing.T, repoPath string) *httptest.Server {
	t.Helper()
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(web.New(repo))
}

func apiRequest(t *testing.T, client *http.Client, method, endpoint string, body []byte) []byte {
	t.Helper()
	status, result := apiResponse(t, client, method, endpoint, body)
	if status >= 400 {
		t.Fatalf("%s %s 返回状态 %d：%s", method, endpoint, status, result)
	}
	return result
}

func apiResponse(t *testing.T, client *http.Client, method, endpoint string, body []byte) (int, []byte) {
	t.Helper()
	var requestBody *bytes.Reader
	if body != nil {
		requestBody = bytes.NewReader(body)
	} else {
		requestBody = bytes.NewReader(nil)
	}
	request, err := http.NewRequest(method, endpoint, requestBody)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var result bytes.Buffer
	if _, err := result.ReadFrom(response.Body); err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, result.Bytes()
}

func git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败：%v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
