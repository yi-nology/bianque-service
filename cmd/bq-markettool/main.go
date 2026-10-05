// bq-markettool 独立薄壳（批次一百四十二，G8 包化）：实现主体在 internal/markettool，
// 与主二进制子命令 `bianque markettool …` 共用同一入口（部署机无 Go 工具链时用
// 随分发的扁鹊二进制即可）。本壳仅为存量 `go run ./cmd/bq-markettool` 用法保留。
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/markettool"
)

func main() {
	os.Exit(markettool.Main(os.Args[1:]))
}
