// bq-markettool 扁鹊内容资产工具集：hub 桥（seed-sync/install）与 A2A 适配器等；
// bianque-hub 上游仓导入（install）、内嵌 seed 单向同步（seed-sync）、A2A 导入。
//
// OpenOcta 归化线设计契约见 docs/superpowers/specs/2026-09-18-openocta-market-compat-design.md
// （v2）：铁律 = mirror 是唯一事实源、curation 是唯一人工层、experts/ 生成包是纯构建产物
// （禁手改，手改在下次 convert 重生成时丢失；要改内容请改 curation/patches 或适配器）。
//
// hub 线（bianque-hub，2026-09-30）：上游仓是包内容唯一编辑点——install 把上游包装进
// 运行实例（API 模式原子安装/升级/core 接管）；seed-sync 把上游包同步进内嵌 seed
// （新机引导快照，剥 provenance；直接改 seed 会在下次同步被覆盖）。
package markettool

import (
	"fmt"
	"os"
)

// Main 工具集入口（批次一百四十二，G8）：主二进制子命令 `bianque markettool …` 与
// 独立薄壳 cmd/bq-markettool 共用——返回进程退出码（0 成功/1 失败/2 用法错误）。
// 包化动机：215/容器部署机没有 Go 工具链，工具随扁鹊二进制分发后配合 --upload
// 通道（一百四十）实现「零工具链、零拷文件」装包。
func Main(args []string) int {
	if len(args) < 1 {
		usage()
		return 2
	}
	var err error
	switch args[0] {
	case "conf-merge":
		err = cmdConfMerge(args[1:])
	case "a2a-import":
		err = cmdA2AImport(args[1:])
	case "install":
		err = cmdInstall(args[1:])
	case "experts":
		err = cmdExperts(args[1:])
	case "index-gen":
		err = cmdIndexGen(args[1:])
	case "search":
		err = cmdSearch(args[1:])
	case "info":
		err = cmdInfo(args[1:])
	case "outdated":
		err = cmdOutdated(args[1:])
	case "update":
		err = cmdUpdate(args[1:])
	case "pack-expert":
		err = cmdPackExpert(args[1:])
	case "seed-sync":
		err = cmdSeedSync(args[1:])
	default:
		usage()
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		return 1
	}
	return 0
}

func usage() {
	fmt.Fprint(os.Stderr, `bq-markettool — 扁鹊内容资产工具集（hub 桥：导入/同步/检索）
随扁鹊二进制分发：bianque markettool <子命令> …（等价于独立壳 bq-markettool）

用法:
  bq-markettool install     -url GIT或本地路径 [-pack NAME] [-ref TAG] [--expert DIR|--expert-all] [--upload] (--api HOST [--token|--user/--pass] | --dest EXPERTS_DIR)
  bq-markettool experts     -url GIT或本地路径 [-pack NAME] [-ref TAG]   （列包内专家+闭包摘要，装机前发现面）
  bq-markettool search      -url GIT或本地路径 [-ref TAG] [关键词...]     （检索 hub 包：有索引用索引，缺则现场扫描）
  bq-markettool info        -url GIT或本地路径 -pack NAME [-ref TAG]      （单包详情：构成/专家闭包/凭证前提）
  bq-markettool outdated    -url GIT或本地路径 (-api HOST | -dest EXPERTS_DIR)（已装包 vs hub 版本对照）
  bq-markettool update      -url GIT或本地路径 -api HOST [--dry-run]      （把落后整包逐个探测升级；迷你包在位互斥跳过）
  bq-markettool index-gen   -hub HUB_DIR                                 （生成 hub/index.json 索引，hub 侧提交+validator 对账）
  bq-markettool pack-expert -url GIT或本地路径 -pack NAME -expert DIR --out ZIP（出迷你包 zip，控制台上传路径）
  bq-markettool seed-sync   -hub HUB_DIR [-repo .] [-packs os-basics] [--apply]
  bq-markettool a2a-import  [-url URL] [-out experts] [-pack a2a-federation]
  bq-markettool conf-merge  -conf FILE -fragment FILE   （退役中，仅供存量站点）

子命令:
  install     git 仓库/本地目录 → 安装或升级领域包（--api 走插件市场 API 原子安装，
              已存在自动转升级，core 包遇带 provenance 的 bundle=社区接管；--dest 直接落盘；
              --expert/--expert-all 逐专家独立安装，与整包安装互斥）
  search/info hub 包检索与详情（索引面；hub 仓根 index.json 由 index-gen 维护）
  outdated    已装 vs hub 远端版本对照（整包按名对；迷你包按血缘对源包版本）
  seed-sync   bianque-hub → 内嵌 seed 单向同步（hub 是唯一编辑点；剥 provenance、
              整目录替换防缝合；缺省 dry-run，--apply 执行）
  conf-merge  （退役中）把旧版 MCP conf 片段幂等并入目标 conf 的 mcp.servers
`)
}
