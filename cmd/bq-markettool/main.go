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
//	go run ./cmd/bq-markettool a2a-import [-url https://agent.example] [-out experts] [-pack a2a-federation]
//	（conf-merge 已退役：convert 直接产 <pack>/mcp/<server>.yaml definition 段）
//	（a2a-import：远端 A2A agent card → 扁鹊专家包，专家调度设计 2026-09-24 阶段三）
//
// harvest 把三类资源全量拉成本地镜像（index.json + zip/详情缓存）；convert 依 curation 增强
// 层把镜像批量归化为扁鹊原生领域包（含员工 MCP 包声明 definition 与市场 MCP 归化报告）；
// conf-merge（退役中，仅供存量站点）把旧版 MCP conf 片段幂等并入运行环境 conf。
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
	case "a2a-import":
		err = cmdA2AImport(os.Args[2:])
	case "install":
		err = cmdInstall(os.Args[2:])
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
  bq-markettool harvest     [-scope devops|all] [-mirror market/mirror] [-base-url URL] [-delay-ms 60]
  bq-markettool convert     [-mirror DIR] [-curation DIR] [-experts DIR] [-out DIR] [-pack NAME] [-gen DIR] [-force]
  bq-markettool a2a-import  [-url URL] [-out experts] [-pack a2a-federation]
  bq-markettool install     -url GIT或本地路径 [-pack NAME] [-ref TAG] (--api HOST [--token|--user/--pass] | --dest EXPERTS_DIR)
  bq-markettool conf-merge  -conf FILE -fragment FILE   （退役中，仅供存量站点）

子命令:
  harvest     全量拉取三类资源到本地镜像（index.json + zip/详情缓存；重跑覆盖式刷新；单条失败 note-and-continue）
  convert     mirror+curation → 扁鹊原生领域包 + 员工 MCP 包声明 definition + 归化报告
  a2a-import  远端 A2A agent card → 扁鹊专家包（专家调度设计 2026-09-24 阶段三）
  install     git 仓库/本地目录 → 安装或升级领域包（--api 走插件市场 API 原子安装，
              已存在自动转升级，core 包遇带 provenance 的 bundle=社区接管；--dest 直接落盘）
  conf-merge  （退役中）把旧版 MCP conf 片段幂等并入目标 conf 的 mcp.servers
`)
}
