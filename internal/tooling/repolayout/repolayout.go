// Package repolayout 仓内「CLI 入口 / 后台循环文件」的位置解析（布局单源）。
//
// 背景：2026-11 批次 680 的并行重构把仓根 package main 迁到 cmd/bianque/（main.go、
// background.go、run*.go 随迁）。门禁与夹具此前把 `main.go` / `background.go` 写死在
// 仓根 ⇒ 布局一变，guard-check / leader-check 全红（且测试假红最难判：报错是
// “open .../main.go: no such file”，看起来像门禁坏了而不是布局变了）。
//
// 本包只做一件事：按**候选序**定位这些文件（旧布局优先，新布局兜底），让门禁、夹具
// 与未来任何布局调整只改这一处。
package repolayout

import (
	"os"
	"path/filepath"

	ekiterrors "github.com/oekit/pkg/errors"
)

// MainGo 定位 CLI 入口（一级子命令注册处）。候选序：仓根 main.go → cmd/bianque/main.go。
func MainGo(root string) (string, error) {
	return choose(root, "main.go", filepath.Join("cmd", "bianque", "main.go"))
}

// BackgroundGo 定位后台循环文件（leader 作用域声明处）。
// 候选序：仓根 background.go → cmd/bianque/background.go。
func BackgroundGo(root string) (string, error) {
	return choose(root, "background.go", filepath.Join("cmd", "bianque", "background.go"))
}

// choose 按候选序返回第一个存在的文件路径（目录不算命中）。
func choose(root string, candidates ...string) (string, error) {
	for _, rel := range candidates {
		p := filepath.Join(root, rel)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", ekiterrors.Newf("在 %s 下找不到入口文件（尝试过：%v）", root, candidates)
}
