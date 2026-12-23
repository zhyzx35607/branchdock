package sync_readiness

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type Command struct {
	Label   string `json:"label"`
	Command string `json:"command"`
}

type Status struct {
	Current    string    `json:"current"`
	Target     string    `json:"target"`
	CurrentRef string    `json:"current_ref"`
	TargetRef  string    `json:"target_ref"`
	Ahead      int       `json:"ahead"`
	Behind     int       `json:"behind"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason"`
	Message    string    `json:"message"`
	Commands   []Command `json:"commands"`
}

func Inspect(repoPath, current, target string) (Status, error) {
	status := Status{Current: current, Target: target, Status: "uncomparable", Commands: []Command{}}
	if strings.TrimSpace(repoPath) == "" {
		return status, errors.New("仓库路径不能为空")
	}
	if _, err := run(repoPath, "rev-parse", "--git-dir"); err != nil {
		return status, fmt.Errorf("无法打开 Git 仓库：%w", err)
	}
	if current != "" && current != "HEAD" {
		if err := validateRef(repoPath, current, false); err != nil {
			return status, err
		}
	}
	if target != "" {
		if err := validateRef(repoPath, target, true); err != nil {
			return status, err
		}
	}
	prefix := "git -C " + shellQuote(repoPath) + " "
	status.Commands = append(status.Commands, Command{Label: "查看当前工作区与分支", Command: prefix + "status --short --branch"})
	headOutput, headErr := run(repoPath, "symbolic-ref", "--quiet", "HEAD")
	headRef := strings.TrimSpace(string(headOutput))
	if current == "" || current == "HEAD" {
		if headErr != nil {
			status.Current = "HEAD"
			status.Commands = append(status.Commands, Command{Label: "查看本地分支，选择分支后重新检查", Command: prefix + "branch -vv"})
			return unavailable(status, "detached_head", "当前处于游离 HEAD，无法确定待更新分支；请选择本地分支后重新检查。"), nil
		}
		status.CurrentRef = headRef
		status.Current = strings.TrimPrefix(headRef, "refs/heads/")
	} else {
		status.Current = strings.TrimPrefix(current, "refs/heads/")
		status.CurrentRef = "refs/heads/" + status.Current
	}
	currentOID, err := commitOID(repoPath, status.CurrentRef)
	if err != nil {
		reason := "missing_current"
		message := "找不到待检查的本地分支引用，请运行 git branch -vv 核对分支。"
		if status.CurrentRef == headRef {
			reason = "unborn_branch"
			message = "当前分支尚无可读取的提交，无法比较同步状态；请先检查分支提交历史。"
		}
		status.Commands = append(status.Commands, Command{Label: "核对本地分支", Command: prefix + "branch -vv"})
		return unavailable(status, reason, message), nil
	}
	if target == "" {
		upstreamOutput, upstreamErr := run(repoPath, "for-each-ref", "--format=%(upstream)", status.CurrentRef)
		if upstreamErr != nil {
			return unavailable(status, "comparison_failed", "无法读取上游配置，请检查仓库与分支设置后重试。"), nil
		}
		target = strings.TrimSpace(string(upstreamOutput))
		if target == "" {
			status.Commands = append(status.Commands, Command{Label: "检查分支上游设置", Command: prefix + "branch -vv"})
			return unavailable(status, "no_upstream", "未指定目标分支，且该分支没有配置上游；请选择本地分支或远程跟踪引用作为目标。"), nil
		}
		status.Target = strings.TrimPrefix(strings.TrimPrefix(target, "refs/heads/"), "refs/remotes/")
	}
	status.TargetRef = target
	remote := ""
	switch {
	case strings.HasPrefix(target, "refs/heads/"):
	case strings.HasPrefix(target, "refs/remotes/"):
		remote = strings.TrimPrefix(target, "refs/remotes/")
	default:
		status.TargetRef = "refs/heads/" + target
		if _, localErr := commitOID(repoPath, status.TargetRef); localErr != nil && strings.Contains(target, "/") {
			remote = target
		}
	}
	if remote != "" {
		remoteOutput, remoteErr := run(repoPath, "remote")
		if remoteErr != nil {
			return unavailable(status, "comparison_failed", "无法读取远程配置，请检查仓库配置后重试。"), nil
		}
		remoteName := ""
		for _, configured := range strings.Split(strings.TrimSpace(string(remoteOutput)), "\n") {
			if configured != "" && strings.HasPrefix(remote, configured+"/") && len(configured) > len(remoteName) {
				remoteName = configured
			}
		}
		if remoteName == "" && !strings.HasPrefix(target, "refs/remotes/") {
			if _, remoteRefErr := commitOID(repoPath, "refs/remotes/"+remote); remoteRefErr != nil {
				remote = ""
			}
		}
		if remote != "" {
			status.TargetRef = "refs/remotes/" + remote
			if remoteName == "" {
				remoteName, _, _ = strings.Cut(remote, "/")
				status.Commands = append(status.Commands,
					Command{Label: "检查远程配置", Command: prefix + "remote -v"},
					Command{Label: "确认远程地址并配置远程后，再手动获取引用", Command: prefix + "fetch --prune -- " + shellQuote(remoteName)},
				)
				return unavailable(status, "missing_remote", fmt.Sprintf("未配置目标引用对应的远程 %q；请先核对远程地址并配置，再手动 fetch。本检查未联网。", remoteName)), nil
			}
			remote = remoteName
		}
	}
	targetOID, err := commitOID(repoPath, status.TargetRef)
	if err != nil {
		status.Commands = append(status.Commands,
			Command{Label: "检查本地与远程跟踪分支", Command: prefix + "branch --all --verbose"},
			Command{Label: "检查远程配置", Command: prefix + "remote -v"},
		)
		if remote != "" {
			status.Commands = append(status.Commands, Command{Label: "手动获取目标远程引用后重新检查", Command: prefix + "fetch --prune -- " + shellQuote(remote)})
		}
		return unavailable(status, "missing_target", "本地没有可读取的目标提交引用；请核对目标分支，远程跟踪引用可能尚未获取或已经失效。本检查未执行 fetch。"), nil
	}
	mergeBase, err := run(repoPath, "merge-base", currentOID, targetOID)
	if err != nil || strings.TrimSpace(string(mergeBase)) == "" {
		var exitError *exec.ExitError
		if err == nil || (errors.As(err, &exitError) && exitError.ExitCode() == 1) {
			return unavailable(status, "unrelated_histories", "本地提交图中没有共同祖先，无法可靠比较；请检查目标分支及本地历史是否完整，不要直接合并无关历史。"), nil
		}
		return unavailable(status, "comparison_failed", "读取共同祖先失败，无法可靠判断同步状态；请检查仓库对象与提交历史。"), nil
	}
	countsOutput, err := run(repoPath, "rev-list", "--left-right", "--count", currentOID+"..."+targetOID)
	counts := strings.Fields(string(countsOutput))
	if err != nil || len(counts) != 2 {
		return unavailable(status, "comparison_failed", "读取领先与落后提交数失败，无法可靠判断同步状态。"), nil
	}
	ahead, aheadErr := strconv.Atoi(counts[0])
	behind, behindErr := strconv.Atoi(counts[1])
	if aheadErr != nil || behindErr != nil || ahead < 0 || behind < 0 {
		return unavailable(status, "comparison_failed", "Git 返回了无效的提交计数，无法可靠判断同步状态。"), nil
	}
	status.Ahead, status.Behind = ahead, behind
	switch {
	case ahead > 0 && behind > 0:
		status.Status = "diverged"
		status.Message = "当前分支与目标均有独有提交，历史已分叉；合并可能产生冲突，请先人工审阅并妥善保存工作区改动。"
		status.Commands = append(status.Commands, Command{Label: "查看双方独有提交", Command: prefix + "log --oneline --left-right " + shellQuote(status.CurrentRef+"..."+status.TargetRef) + " --"})
	case behind > 0:
		status.Status = "behind"
		status.Message = "当前分支落后于目标，可以在确认工作区状态后尝试仅快进合并。"
	case ahead > 0:
		status.Status = "ahead"
		status.Message = "当前分支领先于目标，无需从该目标更新本分支；请先审阅本分支独有提交。"
		status.Commands = append(status.Commands, Command{Label: "查看本分支独有提交", Command: prefix + "log --oneline " + shellQuote(status.TargetRef+".."+status.CurrentRef) + " --"})
	default:
		status.Status = "synced"
		status.Message = "当前分支与目标引用在本地提交图中一致，无需更新。"
	}
	if behind > 0 {
		bareOutput, bareErr := run(repoPath, "rev-parse", "--is-bare-repository")
		if headErr == nil && headRef == status.CurrentRef && bareErr == nil && strings.TrimSpace(string(bareOutput)) == "false" {
			merge := "merge -- "
			label := "人工审阅并保存工作区后，手动合并目标（可能冲突）"
			if ahead == 0 {
				merge = "merge --ff-only -- "
				label = "确认并保存工作区改动后，手动快进合并"
			}
			status.Commands = append(status.Commands, Command{Label: label, Command: prefix + merge + shellQuote(status.TargetRef)})
		} else {
			status.Message += " 此路径未检出待更新分支；请在检出该分支的工作区重新检查，此处不提供直接合并命令。"
		}
	}
	status.Message += " 仅基于本地引用快照，未执行 fetch，不代表实时远端状态。"
	return status, nil
}

func unavailable(status Status, reason, message string) Status {
	status.Status = "uncomparable"
	status.Reason = reason
	status.Message = message
	return status
}

func validateRef(repoPath, name string, allowRemote bool) error {
	ref := name
	if strings.HasPrefix(ref, "refs/") {
		if !strings.HasPrefix(ref, "refs/heads/") && !(allowRemote && strings.HasPrefix(ref, "refs/remotes/")) {
			return fmt.Errorf("不支持的分支引用 %q：仅允许本地分支%s", name, remoteHint(allowRemote))
		}
	} else {
		ref = "refs/heads/" + ref
	}
	if _, err := run(repoPath, "check-ref-format", ref); err != nil {
		return fmt.Errorf("分支参数 %q 不是合法的分支名称", name)
	}
	return nil
}

func remoteHint(allowRemote bool) string {
	if allowRemote {
		return "或远程跟踪引用"
	}
	return ""
}

func commitOID(repoPath, ref string) (string, error) {
	output, err := run(repoPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(output))
	if oid == "" {
		return "", errors.New("引用没有可读取的提交")
	}
	return oid, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func run(repoPath string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"--no-optional-locks", "-C", repoPath}, args...)
	command := exec.Command("git", commandArgs...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("Git 查询失败：%s：%w", strings.TrimSpace(stderr.String()), err)
	}
	return output, nil
}
