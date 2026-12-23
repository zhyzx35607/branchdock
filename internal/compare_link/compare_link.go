// Package compare_link builds GitHub Compare links from a local Git
// repository's configured remotes.
package compare_link

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"unicode"
)

const (
	noRemoteMessage  = "仓库未配置远程仓库，无法生成 GitHub Compare 链接"
	notGitHubMessage = "当前远程仓库不是 GitHub，无法生成 Compare 链接"
)

// ErrNoRemote indicates that a repository has no configured Git remotes.
var ErrNoRemote = errors.New(noRemoteMessage)

// ErrNotGitHub indicates that configured remotes do not point to GitHub.
var ErrNotGitHub = errors.New(notGitHubMessage)

// Remote identifies the owner and repository extracted from a GitHub remote.
// URL is a credential-free canonical HTTPS URL.
type Remote struct {
	URL        string `json:"url"`
	Owner      string `json:"owner"`
	Repository string `json:"repository"`
}

// ParseRemote parses an HTTPS, SSH URL, or SCP-style Git remote that points
// to github.com. Credentials and other URL userinfo are intentionally not
// retained in the returned Remote.
func ParseRemote(raw string) (Remote, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Remote{}, errors.New("远程仓库地址为空")
	}

	var host string
	var repositoryPath string
	if scpHost, scpPath, ok := parseSCPRemote(raw); ok {
		host = scpHost
		repositoryPath = scpPath
	} else {
		parsed, err := url.Parse(raw)
		if err != nil {
			return Remote{}, errors.New("远程仓库地址无效")
		}
		if parsed.Scheme == "" || parsed.Host == "" {
			return Remote{}, errors.New("远程仓库地址缺少主机或协议")
		}
		switch parsed.Scheme {
		case "https", "http", "ssh", "git":
		default:
			return Remote{}, errors.New("远程仓库地址协议不受支持")
		}
		host = parsed.Hostname()
		if parsed.RawQuery != "" || parsed.Fragment != "" {
			return Remote{}, errors.New("远程仓库地址不能包含查询参数或片段")
		}
		repositoryPath = parsed.Path
	}

	if !strings.EqualFold(host, "github.com") {
		if host == "" {
			return Remote{}, errors.New("远程仓库地址缺少主机")
		}
		return Remote{}, fmt.Errorf("%w：%s", ErrNotGitHub, host)
	}

	owner, repository, err := splitRepositoryPath(repositoryPath)
	if err != nil {
		return Remote{}, err
	}
	return Remote{
		URL:        "https://github.com/" + owner + "/" + repository,
		Owner:      owner,
		Repository: repository,
	}, nil
}

// CompareURL builds a GitHub Compare URL using a GitHub remote configured in
// repoPath. When origin exists, its fetch URLs are used. Otherwise, the first
// GitHub remote is used. No network access is performed.
func CompareURL(repoPath, base, target string) (string, error) {
	if strings.TrimSpace(repoPath) == "" {
		return "", errors.New("必须指定 Git 仓库目录")
	}
	if err := validateBranch(base); err != nil {
		return "", fmt.Errorf("基础分支无效：%w", err)
	}
	if err := validateBranch(target); err != nil {
		return "", fmt.Errorf("目标分支无效：%w", err)
	}

	remoteNamesOutput, err := runGit(repoPath, "remote")
	if err != nil {
		return "", fmt.Errorf("读取 Git 远程仓库失败：%w", err)
	}
	remoteNames := parseRemoteNames(remoteNamesOutput)
	if len(remoteNames) == 0 {
		return "", ErrNoRemote
	}
	for _, name := range remoteNames {
		if name == "origin" {
			remoteNames = []string{name}
			break
		}
	}

	for _, name := range remoteNames {
		urlsOutput, err := runGit(repoPath, "remote", "get-url", "--all", name)
		if err != nil {
			continue
		}
		for _, raw := range strings.Split(urlsOutput, "\n") {
			remote, parseErr := ParseRemote(raw)
			if parseErr != nil {
				continue
			}
			return build(remote, base, target), nil
		}
	}
	return "", ErrNotGitHub
}

// FileCompareURL builds a GitHub Compare URL anchored to the repository-relative path.
func FileCompareURL(repoPath, base, target, path string) (string, error) {
	compareURL, err := CompareURL(repoPath, base, target)
	if err != nil {
		return "", err
	}
	return FileURL(compareURL, path), nil
}

// FileURL anchors a GitHub Compare URL to one exact repository-relative path.
func FileURL(compareURL, path string) string {
	if compareURL == "" {
		return ""
	}
	return fmt.Sprintf("%s#diff-%x", compareURL, sha256.Sum256([]byte(path)))
}

// FileCommand builds a POSIX shell command for a local diff of one file.
// comparisonRange is the revision argument, such as main...feature or HEAD.
func FileCommand(repoPath, comparisonRange, path, oldPath string) string {
	command := "git -C " + shellQuote(repoPath) + " --literal-pathspecs diff --no-ext-diff --no-textconv -M --end-of-options " + shellQuote(comparisonRange) + " --"
	if oldPath != "" && oldPath != path {
		command += " " + shellQuote(oldPath)
	}
	return command + " " + shellQuote(path)
}

// UntrackedFileCommand builds a POSIX shell command for diffing an untracked file.
// Git exits with status 1 when the file differs from /dev/null.
func UntrackedFileCommand(repoPath, path string) string {
	return "git -C " + shellQuote(repoPath) + " --literal-pathspecs diff --no-index --no-ext-diff --no-textconv -- /dev/null " + shellQuote("./"+path)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

func build(remote Remote, base, target string) string {
	return "https://github.com/" + remote.Owner + "/" + remote.Repository + "/compare/" + url.PathEscape(base) + "..." + url.PathEscape(target)
}

func parseSCPRemote(raw string) (host, path string, ok bool) {
	if strings.Contains(raw, "://") {
		return "", "", false
	}
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return "", "", false
	}
	if slash := strings.IndexByte(raw, '/'); slash >= 0 && slash < colon {
		return "", "", false
	}
	left := raw[:colon]
	path = raw[colon+1:]
	if path == "" || strings.ContainsAny(left, "\r\n\t ") {
		return "", "", false
	}
	if at := strings.LastIndexByte(left, '@'); at >= 0 {
		left = left[at+1:]
	}
	if left == "" || strings.ContainsAny(left, "/?#") {
		return "", "", false
	}
	return left, path, true
}

func splitRepositoryPath(path string) (owner, repository string, err error) {
	path = strings.TrimSuffix(path, "/")
	if strings.HasPrefix(path, "/") {
		path = strings.TrimPrefix(path, "/")
	}
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", errors.New("GitHub 远程仓库地址必须包含 owner 和 repository")
	}
	owner, repository = parts[0], parts[1]
	if strings.HasSuffix(repository, ".git") {
		repository = strings.TrimSuffix(repository, ".git")
	}
	if !validRepositoryPart(owner) || !validRepositoryPart(repository) {
		return "", "", errors.New("GitHub 远程仓库地址包含无效的 owner 或 repository")
	}
	return owner, repository, nil
}

func validRepositoryPart(value string) bool {
	if value == "" || value == "." || value == ".." {
		return false
	}
	for _, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '-' || character == '_' || character == '.' {
			continue
		}
		return false
	}
	return true
}

func validateBranch(branch string) error {
	if branch == "" || strings.TrimSpace(branch) != branch {
		return errors.New("分支名称不能为空且首尾不能包含空白字符")
	}
	for _, character := range branch {
		if unicode.IsSpace(character) || unicode.IsControl(character) {
			return errors.New("分支名称不能包含空白字符或控制字符")
		}
	}
	return nil
}

func parseRemoteNames(output string) []string {
	var names []string
	for _, line := range strings.Split(output, "\n") {
		name := strings.TrimSpace(line)
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func runGit(repoPath string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Dir = repoPath
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return "", errors.New(message)
		}
		return "", err
	}
	return string(output), nil
}
