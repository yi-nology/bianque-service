package markettool

// discover.go 装包便捷层（易用性批次）：把「装一个官方 hub 包到本机扁鹊」从
// 五个必填参数收敛到零个——
//   - 来源缺省：--url 不传 → 官方 hub 仓（BQMT_HUB_URL 可覆盖），与 README 口径一致；
//   - 目标缺省：--api/--dest 都不传 → 探测本机缺省实例（BQMT_API 可改地址），
//     探到即走 API 模式，探不到给出两种模式的完整指路而非裸「二选一」；
//   - 凭据缺省：--token/--user/--pass 不传 → BQMT_TOKEN/BQMT_USER/BQMT_PASS 兜底
//     （CI/脚本里不把手令写进命令行历史）；
//   - 包名位置参：install/info/experts 支持 `install os-basics` 短形态。
// 环境变量一律 BQMT_ 前缀：BQ_* 已被平台运行时占用（internal/conf、tools/），
// 工具侧独立命名空间避免误继承宿主配置。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
)

// defaultHubURL 官方 hub 仓（bianque-hub）；--url 缺省与错误指路都以此为口径。
const defaultHubURL = "https://github.com/yi-nology/bianque-hub"

// defaultAPIBase 本机扁鹊缺省实例（etc/config*.yaml 缺省端口 8900）。
const defaultAPIBase = "http://127.0.0.1:8900"

// 环境变量兜底面（仅当对应 flag 未显式给出时生效）。
const (
	envHubURL = "BQMT_HUB_URL"
	envHubDir = "BQMT_HUB_DIR" // seed-sync 维护者面：hub 本地目录（与 URL 面区分——同步吃目录不吃克隆）
	envAPI    = "BQMT_API"
	envToken  = "BQMT_TOKEN"
	envUser   = "BQMT_USER"
	envPass   = "BQMT_PASS"
)

// jsonSchema --json 输出的契约版本：字段增补不改义、破坏性改动才升位——
// agent/脚本消费方据此判形。
const jsonSchema = 1

// resolveHubURL 包来源三级决策：--url flag > BQMT_HUB_URL > 官方 hub 缺省。
// 返回 usedDefault（供调用方打「用了缺省来源」提示，免得用户以为装了本地包）。
func resolveHubURL(flagVal string) (url string, usedDefault bool) {
	if flagVal != "" {
		return flagVal, false
	}
	if v := strings.TrimSpace(os.Getenv(envHubURL)); v != "" {
		return v, false
	}
	return defaultHubURL, true
}

// normalizeAPIBase 基址规范化：去尾斜杠，无 scheme 补 http://（幂等）。
// 收敛此前散在 apiInstall/apiAdminList/cmdUpdate 等处的同款三行。
func normalizeAPIBase(base string) string {
	base = strings.TrimRight(base, "/")
	if base != "" && !strings.Contains(base, "://") {
		base = "http://" + base
	}
	return base
}

// resolveCreds 凭据 flag > env 兜底（token/user/pass 独立回退，允许混搭）。
func resolveCreds(token, user, pass string) (string, string, string) {
	if token == "" {
		token = os.Getenv(envToken)
	}
	if user == "" {
		user = os.Getenv(envUser)
	}
	if pass == "" {
		pass = os.Getenv(envPass)
	}
	return token, user, pass
}

// splitPositionalNames 取前导位置参串（flag.Parse 遇非 flag 即停，前导名必须先摘）；
// 尾随位置参由调用方在 Parse 后用 fs.Args() 兜住（`install --api X os-basics` 形态）。
// 单名命令（install/info/experts）取 names[0] 并拒绝多值；uninstall/enable/disable 吃全串。
func splitPositionalNames(args []string) (names []string, rest []string) {
	i := 0
	for i < len(args) && args[i] != "" && !strings.HasPrefix(args[i], "-") {
		names = append(names, args[i])
		i++
	}
	return names, args[i:]
}

// singlePositional 单名命令的前导+尾随位置参合并收口：返回唯一名（无则空）；多值即错。
func singlePositional(names []string, trailing []string) (string, error) {
	all := append(append([]string{}, names...), trailing...)
	switch len(all) {
	case 0:
		return "", nil
	case 1:
		return all[0], nil
	default:
		return "", ekiterrors.Newf("多余参数：%s（包名给一个即可）", strings.Join(all, " "))
	}
}

// mergePackName 位置参与 --pack 合并：只有一方用一方；两方冲突即错。
func mergePackName(flagVal, lead string) (string, error) {
	if flagVal != "" && lead != "" && flagVal != lead {
		return "", ekiterrors.Newf("位置参 %q 与 --pack %q 不一致（择一即可）", lead, flagVal)
	}
	if flagVal != "" {
		return flagVal, nil
	}
	return lead, nil
}

// target 安装/对照目标（二选一已解析完的形态）。
type target struct {
	API     string // 非空=API 模式（已 normalize 的实例基址）
	Dest    string // 非空=落盘模式
	Auto    bool   // API 基址是自动发现的（提示用）
	FromEnv bool   // API 基址来自 BQMT_API
}

// probeInstance 自动发现探针注入点：实弹=apiProbe；测试覆盖成假探针——
// 否则开发机上 8900 有真实例时，缺省路径测试会对活实例发起真实装载。
var probeInstance = apiProbe

// resolveTarget 目标模式决策：--api/--dest 显式 → 各自模式（同给报错）；
// 只给 BQMT_API → 视作显式 --api；都不给 → 探测 defaultAPIBase。
// what 用于错误文案（安装目标/本地对照面/升级目标实例）。
func resolveTarget(apiFlag, destFlag string, what string) (target, error) {
	if apiFlag != "" && destFlag != "" {
		return target{}, ekiterrors.New("--api 与 --dest 二选一（API 模式走登记面，落盘模式直写 experts 目录）")
	}
	if apiFlag != "" {
		return target{API: normalizeAPIBase(apiFlag)}, nil
	}
	if destFlag != "" {
		return target{Dest: destFlag}, nil // 显式 flag 优先 env：shell 常驻 BQMT_API 不该劫持显式 --dest
	}
	if env := strings.TrimSpace(os.Getenv(envAPI)); env != "" {
		return target{API: normalizeAPIBase(env), FromEnv: true}, nil
	}
	if probeInstance(defaultAPIBase) {
		return target{API: defaultAPIBase, Auto: true}, nil
	}
	return target{}, ekiterrors.Newf(
		"未指定%s：本机 %s（缺省端口）未发现扁鹊实例。二选一：\n"+
			"  a) API 模式（推荐，登记面/原子升级/插件页可管）：--api %s [--user admin --pass <口令> | --token <JWT>]"+
			"（服务没起先起服务；非缺省端口用 --api 指到实际地址，或 BQMT_API 常设）\n"+
			"  b) 落盘模式（无服务场景）：--dest /path/to/experts（落盘后重启或控制台「重载」生效，不登记 bq_plugin）",
		what, defaultAPIBase, defaultAPIBase)
}

// apiProbe 探测 base 是否是一个可应答的扁鹊实例：GET 登记面，任何 HTTP 应答
// 都证明服务在线，但只有 200/401/403 认作「扁鹊」（404 等=端口上跑着别的东西，
// 不能拿着别人的端口当扁鹊装）。超时从短——发现面不等死网络。
func apiProbe(base string) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(normalizeAPIBase(base) + "/api/v1/plugins/admin")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	switch resp.StatusCode {
	case http.StatusOK, http.StatusUnauthorized, http.StatusForbidden:
		return true
	}
	return false
}

// apiDialHint 把连不上实例的裸 net 错误翻成行动指引（起服务/改端口/落盘模式）。
func apiDialHint(base string, err error) error {
	return fmt.Errorf("无法连接扁鹊实例 %s：%w\n（服务是否在跑？端口是否一致？也可 BQMT_API 常设实例地址；无服务场景用 --dest 落盘模式）",
		normalizeAPIBase(base), err)
}

// announceTarget 打印目标解析结果（自动发现/env 兜底要说一声，装错地方比装不成更糟）。
func (t target) announce() {
	switch {
	case t.API != "" && t.Auto:
		fmt.Printf("自动发现本机扁鹊实例：%s（API 模式；要改目标用 --api/--dest）\n", t.API)
	case t.API != "" && t.FromEnv:
		fmt.Printf("目标实例（%s=%s）：%s\n", envAPI, os.Getenv(envAPI), t.API)
	}
}

// resolveHubDir seed-sync 的 hub 目录定位：flag > BQMT_HUB_DIR > 当前目录（含 packs/）
// > 同级 ../bianque-hub（扁鹊仓与 hub 仓并排的维护者布局）。--repo 缺省仍是当前目录
// （= 扁鹊仓根），在 hub 仓里误跑时 seed 目录校验会硬拦，不会把内容同步进 hub。
func resolveHubDir(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	if v := strings.TrimSpace(os.Getenv(envHubDir)); v != "" {
		return v, nil
	}
	cwd, err := os.Getwd()
	if err == nil {
		if fileExists(filepath.Join(cwd, "packs")) {
			// 识别提示走 stderr：seed-sync 将来若出 --json 面，stdout 不被人类提示污染。
			fmt.Fprintf(os.Stderr, "未指定 --hub：按当前目录识别 hub=%s\n", cwd)
			return ".", nil
		}
		sib := filepath.Join(cwd, "..", "bianque-hub")
		if fileExists(filepath.Join(sib, "packs")) {
			fmt.Fprintf(os.Stderr, "未指定 --hub：识别同级 hub=%s\n", sib)
			return sib, nil
		}
	}
	return "", ekiterrors.Newf("未指定 --hub 且无法自动识别 hub 目录（已试当前目录 packs/ 与同级 ../bianque-hub；给 --hub <目录> 或常设 %s）", envHubDir)
}

// emitJSON --json 机器可读面：缩进两格、键名 snake_case 稳定，root 带 schema 版本。
// 消费方=脚本/智能体（扁鹊平台内知识装载/巡检处方同样吃这个面）。
func emitJSON(v any) error {
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}

// notNil nil 切片→空切片：--json 数组字段不该让消费方特判 null。
func notNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
