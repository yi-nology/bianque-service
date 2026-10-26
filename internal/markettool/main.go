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
	case "list":
		err = cmdList(args[1:])
	case "update":
		err = cmdUpdate(args[1:])
	case "pack-expert":
		err = cmdPackExpert(args[1:])
	case "uninstall":
		err = cmdUninstall(args[1:])
	case "enable":
		err = cmdEnable(args[1:])
	case "disable":
		err = cmdDisable(args[1:])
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

零配置装包（最常用形态）：
  bianque markettool install os-basics
  —— --url 缺省=官方 hub 仓；--api/--dest 皆缺省时自动探测本机 http://127.0.0.1:8900；
  —— 凭据可走环境变量常设，不落命令行历史。

用法:
  bq-markettool install     [PACK] [-ref TAG] [--expert DIR|--expert-all] [--upload|--force] [--allow-missing-deps|--allow-destructive-tools] [--api HOST [--token|--user/--pass] | --dest EXPERTS_DIR]
  bq-markettool experts     [PACK] [-ref TAG]                              （列包内专家+闭包摘要，装机前发现面）
  bq-markettool search      [-ref TAG] [关键词...]                        （检索 hub 包：缺省官方 hub 索引面）
  bq-markettool info        PACK [-ref TAG]                               （单包详情：构成/专家闭包/凭证前提）
  bq-markettool outdated    [(-api HOST | -dest EXPERTS_DIR)] [-ref TAG]  （已装包 vs hub 版本对照；缺省自动探测本机实例）
  bq-markettool list        [(-api HOST | -dest EXPERTS_DIR)]             （已装包速览：版本/启停/专家/血缘/漂移）
  bq-markettool update      [--api HOST] [--dry-run] [--allow-missing-deps|--allow-destructive-tools]（把落后整包逐个探测升级；缺省自动探测本机实例）
  bq-markettool index-gen   -hub HUB_DIR                                  （生成 hub/index.json 索引，hub 侧提交+validator 对账）
  bq-markettool pack-expert -pack NAME -expert DIR --out ZIP（出迷你包 zip，控制台上传路径；--url 缺省官方 hub）
  bq-markettool uninstall   NAME... [--api HOST [--token|--user/--pass] | --dest EXPERTS_DIR]（卸载：目录入 _trash 可找回；core 拒）
  bq-markettool enable      NAME... [--api HOST …] / bq-markettool disable NAME... [--api HOST …]（包级启停，仅 API 模式）
  bq-markettool seed-sync   [-hub HUB_DIR] [-repo .] [-packs os-basics] [--apply]（--hub 缺省=当前目录/同级 bianque-hub 自动识别）
  bq-markettool a2a-import  [-url URL] [-out experts] [-pack a2a-federation]
  （-url 一律可选：缺省 https://github.com/yi-nology/bianque-hub，BQMT_HUB_URL 或本地路径可覆盖）
  （检索/对照面 search|info|experts|outdated|list 支持 --json：脚本与智能体消费，root 带 schema 版本）

环境变量兜底（仅对应 flag 未给出时生效）：
  BQMT_HUB_URL 缺省包来源 | BQMT_HUB_DIR 缺省 hub 目录（seed-sync 维护者面） | BQMT_API 缺省实例地址
  BQMT_TOKEN / BQMT_USER+BQMT_PASS API 凭据

子命令:
  install     安装或升级领域包：--api 走插件市场 API 原子安装（已存在自动转升级，
              core 包遇带 provenance 的 bundle=社区接管）；--dest 直接落盘
              （已存在加 --force 覆盖，旧版移入 _trash/）；包名可位置参；
              --expert/--expert-all 逐专家独立安装，与整包安装互斥；
              装包闸（缺依赖/变更面授权）缺省即拒——--allow-missing-deps/
              --allow-destructive-tools 显式放行；expected_fingerprint 客户端
              现算恒传（装上的=本地解析过的那个包）
  search/info hub 包检索与详情（索引面；hub 仓根 index.json 由 index-gen 维护）
  outdated    已装 vs hub 远端版本对照（整包按名对；迷你包按血缘对源包版本）
  list        已装包速览（登记面：启停/目录漂移/血缘 staleness；落盘面：现读目录）
  update      落后整包批量升级（对标 npm update）
  uninstall   卸载包/迷你包（--api 走登记面可找回入 _trash；--dest 清落盘目录；
              core 包治理铁律拒卸）
  enable/     包级启停（禁用=加载期整包跳过；启停态记在登记面，仅 --api 模式）
  disable
  seed-sync   bianque-hub → 内嵌 seed 单向同步（hub 是唯一编辑点；剥 provenance、
              整目录替换防缝合；缺省 dry-run，--apply 执行）
`)
}
