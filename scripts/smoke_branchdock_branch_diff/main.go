package main

import (
	"fmt"
	"os"
	"os/exec"
)

func main() {
	command := exec.Command("sh", "scripts/smoke_branch_compare.sh")
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "分支差异真实 CLI 冒烟测试失败：%v\n", err)
		os.Exit(1)
	}
}
