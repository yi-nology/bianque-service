// bq-markettool OpenOcta 三注册表（skills/mcps/employees）本地镜像与离线归化工具。
//
// 设计契约见 docs/superpowers/specs/2026-09-18-openocta-market-compat-design.md（v2）：
// 铁律 = mirror 是唯一事实源、curation 是唯一人工层、experts/ 生成包是纯构建产物（禁手改，
// 手改在下次 convert 重生成时丢失；要改内容请改 curation/patches 或适配器）。
//
// 用法：
//
//	go run ./cmd/bq-markettool harvest  [-scope devops|all] [-mirror market/mirror] [-base-url https://openocta.com]
//	go run ./cmd/bq-markettool convert [-mirror market/mirror] [-curation market/curation] \
//	    [-experts experts] [-out experts] [-pack oo-devops] [-gen market/gen] [-force]
//	go run ./cmd/bq-markettool conf-merge -conf etc/config-local.yaml -fragment market/gen/mcp-openocta.yaml
//
// harvest 把三类资源全量拉成本地镜像（index.json + zip/详情缓存）；convert 依 curation 增强
// 层把镜像批量归化为扁鹊原生领域包（含员工 MCP 关联片段与市场 MCP 归化报告）；conf-merge
// 把员工关联的 MCP server 条目幂等并入运行环境 conf（已存在的键不覆盖，自动备份原文件）。
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "harvest":
		err = cmdHarvest(os.Args[2:])
	case "convert":
		err = cmdConvert(os.Args[2:])
	case "conf-merge":
		err = cmdConfMerge(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `bq-markettool — OpenOcta 三注册表本地镜像与离线归化

用法:
  bq-markettool harvest   [-scope devops|all] [-mirror market/mirror] [-base-url URL] [-delay-ms 60]
  bq-markettool convert   [-mirror DIR] [-curation DIR] [-experts DIR] [-out DIR] [-pack NAME] [-gen DIR] [-force]
  bq-markettool conf-merge -conf FILE -fragment FILE

子命令:
  harvest     全量拉取三类资源到本地镜像（index.json + zip/详情缓存；重跑覆盖式刷新）
  convert     mirror+curation → 扁鹊原生领域包 + 员工 MCP 片段 + 市场 MCP 归化报告
  conf-merge  把 MCP 片段幂等并入目标 conf 的 mcp.servers（存在键不覆盖，自动备份）
`)
}
