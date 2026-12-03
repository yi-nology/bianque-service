//go:build !embedded_console

package main

import "io/fs"

// 默认构建不嵌控制台产物（web/dist 未必存在，保证 go build ./... 零前置）：/console 回退单文件初版页。
func webDist() fs.FS { return nil }
