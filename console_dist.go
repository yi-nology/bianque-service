//go:build embedded_console

package main

import (
	"embed"
	"io/fs"
)

// web/dist 由 `make console-build` 产出；-tags embedded_console 时嵌入二进制（真机单文件交付）。
//
//go:embed all:web/dist
var webDistFS embed.FS

func webDist() fs.FS {
	sub, err := fs.Sub(webDistFS, "web/dist")
	if err != nil {
		return nil
	}
	return sub
}
