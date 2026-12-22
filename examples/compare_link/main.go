package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/zhyzx35607/branchdock/internal/compare_link"
)

func main() {
	repository := flag.String("repo", ".", "Git 仓库目录")
	base := flag.String("base", "main", "比较基准分支")
	target := flag.String("target", "feature/login", "待比较目标分支")
	flag.Parse()

	compareURL, err := compare_link.CompareURL(*repository, *base, *target)
	if err != nil {
		fmt.Fprintln(os.Stderr, "生成 GitHub Compare 链接失败：", err)
		os.Exit(1)
	}
	fmt.Println(compareURL)
}
