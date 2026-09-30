// bq-markettool 扁鹊内容资产工具集：OpenOcta 三注册表镜像归化（harvest/convert）、
// bianque-hub 上游仓导入（install）、内嵌 seed 单向同步（seed-sync）、A2A 导入。
//
// OpenOcta 归化线设计契约见 docs/superpowers/specs/2026-09-18-openocta-market-compat-design.md
// （v2）：铁律 = mirror 是唯一事实源、curation 是唯一人工层、experts/ 生成包是纯构建产物
// （禁手改，手改在下次 convert 重生成时丢失；要改内容请改 curation/patches 或适配器）。
//
// hub 线（bianque-hub，2026-09-30）：上游仓是包内容唯一编辑点——install 把上游包装进
// 运行实例（API 模式原子安装/升级/core 接管）；seed-sync 把上游包同步进内嵌 seed
// （新机引导快照，剥 provenance；直接改 seed 会在下次同步被覆盖）。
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
	case "seed-sync":
		err = cmdSeedSync(os.Args[2:])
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
  bq-markettool seed-sync   -hub HUB_DIR [-repo .] [-packs os-basics] [--apply]
  bq-markettool conf-merge  -conf FILE -fragment FILE   （退役中，仅供存量站点）

子命令:
  harvest     全量拉取三类资源到本地镜像（index.json + zip/详情缓存；重跑覆盖式刷新；单条失败 note-and-continue）
  convert     mirror+curation → 扁鹊原生领域包 + 员工 MCP 包声明 definition + 归化报告
  a2a-import  远端 A2A agent card → 扁鹊专家包（专家调度设计 2026-09-24 阶段三）
  install     git 仓库/本地目录 → 安装或升级领域包（--api 走插件市场 API 原子安装，
              已存在自动转升级，core 包遇带 provenance 的 bundle=社区接管；--dest 直接落盘）
  seed-sync   bianque-hub → 内嵌 seed 单向同步（hub 是唯一编辑点；剥 provenance、
              整目录替换防缝合；缺省 dry-run，--apply 执行）
  conf-merge  （退役中）把旧版 MCP conf 片段幂等并入目标 conf 的 mcp.servers
`)
}
