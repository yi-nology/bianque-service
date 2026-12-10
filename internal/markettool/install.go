// install 从 git 仓库或本地路径安装/升级领域包（bianque-hub 社区仓约定：包目录
// 在仓内 packs/<name>/；本地任意含 pack.yaml 的目录/仓库同样可装）。
//
// 零配置最简形态：`install os-basics`——来源缺省官方 hub，包名吃位置参，目标
// 自动探测本机实例（见 discover.go）。
//
// 两种模式（--api/--dest 皆缺省时自动探测，探到=API 模式）：
//
//	--api http://127.0.0.1:8900  经扁鹊插件市场 API 安装（推荐）：原子校验+失败
//	                             回滚+bq_plugin 登记+热重载；包已存在自动转 upgrade；
//	                             core 包（如内置 os-basics）遇带 provenance.json 的
//	                             bundle 即社区接管（原位替换，旧版入 _trash）
//	--dest /path/to/experts     直接落盘（服务没起时用）：拷入 experts/<name>/，
//	                             重启或控制台「重载」生效；不登记 bq_plugin（插件
//	页不可见、无升级治理——长期用请走 --api）；已存在加 --force 覆盖（旧版入 _trash/）
//
// 专家级子集安装：--expert <目录名>（可重复，须指定包）——按闭包合成
// 迷你包（<pack>.<expert>）走同一安装管线，独立升级/卸载/启停；与整包安装互斥。
//
// 鉴权（--api 模式，admin）：--token <JWT> 或 --user admin --pass <口令>（自动登录换
// token）；flag 缺省回落 BQMT_TOKEN / BQMT_USER+BQMT_PASS。
package markettool

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/fsutil"
	"github.com/oagentkit/runtime/procx"
	"github.com/oekit/pkg/encoding"
	"gopkg.in/yaml.v3"
)

// packAPIVersion 与平台 internal/agents.PackAPIVersion 同步（cmd 不引重包，漂移在
// 平台 reload 校验兜底报错）。
const packAPIVersion = 1

// expertFlags 可重复 --expert（亦容忍逗号分隔）。
type expertFlags []string

func (f *expertFlags) String() string { return strings.Join(*f, ",") }
func (f *expertFlags) Set(v string) error {
	for e := range strings.SplitSeq(v, ",") {
		if e = strings.TrimSpace(e); e != "" {
			*f = append(*f, e)
		}
	}
	return nil
}

func cmdInstall(args []string) error {
	names, rest := splitPositionalNames(args)
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	srcURL := fs.String("url", "", fmt.Sprintf("包来源：git URL 或本地路径；缺省=官方 hub（%s，%s 可持久覆盖）", defaultHubURL, envHubURL))
	pack := fs.String("pack", "", "包名（可等价位置参：install os-basics；仓内多包时才必填）")
	ref := fs.String("ref", "", "git 分支/标签（缺省=远端默认分支）")
	api := fs.String("api", "", fmt.Sprintf("扁鹊实例基址（API 模式，推荐）；--api/--dest 皆缺省时自动探测本机 %s", defaultAPIBase))
	token := fs.String("token", "", "API 模式 Bearer token（缺省回落 "+envToken+"）")
	user := fs.String("user", "", "API 模式登录用户名（admin；缺省回落 "+envUser+"）")
	pass := fs.String("pass", "", "API 模式登录口令（缺省回落 "+envPass+"）")
	dest := fs.String("dest", "", "落盘模式：experts 目录路径（服务没起时用；长期用请走 --api）")
	upload := fs.Bool("upload", false, "API 模式下 zip 打包按值直传（multipart）——远端/容器部署免同机拷文件；--dest 不适用")
	force := fs.Bool("force", false, "落盘模式覆盖已存在的包（旧版移入 <dest>/_trash/ 后重装；仅 --dest 模式）")
	allowMissingDeps := fs.Bool("allow-missing-deps", false, "缺依赖时强制装（平台装包闸核 depends_on 环境前提，缺即拒；勾选=明知装的是半残包）")
	allowDestructive := fs.Bool("allow-destructive-tools", false, "知情同意：包带入变更面（破坏性）工具授权时放行装/升级（平台闸缺省即拒，如 web-ops 的 browser 执行档）")
	consent := consentOpts{allowMissingDeps: *allowMissingDeps, allowDestructiveTools: *allowDestructive}
	var experts expertFlags
	fs.Var(&experts, "expert", "专家目录名（可重复/逗号分隔；须与包名同用）——按闭包合成迷你包逐个独立安装")
	expertAll := fs.Bool("expert-all", false, "包内全部专家各自安装为独立插件（与 --expert 互斥）")
	fs.Parse(rest)

	// 包名：前导位置参/尾随位置参二形态合一（install os-basics … / install --api <地址> os-basics）。
	solo, err := singlePositional(names, fs.Args())
	if err != nil {
		return err
	}
	packName, err := mergePackName(*pack, solo)
	if err != nil {
		return err
	}
	hubURL, usedDefault := resolveHubURL(*srcURL)
	if usedDefault {
		fmt.Printf("未指定 --url：使用官方 hub 缺省来源 %s（%s 可覆盖）\n", hubURL, envHubURL)
	}
	tgt, err := resolveTarget(*api, *dest, "安装目标")
	if err != nil {
		return err
	}
	tgt.announce()
	if *upload && tgt.Dest != "" {
		return ekiterrors.New("--upload 仅 --api 模式适用（落盘模式本机拷贝即可）")
	}
	if *force && tgt.API != "" {
		return ekiterrors.New("--force 仅 --dest 落盘模式适用（API 模式已存在自动转升级，无需 --force）")
	}
	if *expertAll && len(experts) > 0 {
		return ekiterrors.New("--expert-all 与 --expert 互斥（全量与挑选二选一）")
	}
	if (len(experts) > 0 || *expertAll) && packName == "" {
		return ekiterrors.New("--expert/--expert-all 必须与包名同用（专家在包内寻址：install <包名> --expert <目录>）")
	}
	tok, usr, pwd := resolveCreds(*token, *user, *pass)

	bundle, cleanup, err := resolveBundle(hubURL, *ref)
	if err != nil {
		return err
	}
	defer cleanup()
	// 版本落账事实源：HEAD commit（浅克隆/本地 git 仓均可；非 git 目录=空，落账跳过）。
	bundleCommit := gitHead(bundle)

	packDir, err := findPackDir(bundle, packName)
	if err != nil {
		return err
	}
	// computedHash 校验（批次一百，G11 收官）：远端 bundle 根带 skills-lock.json 时逐条
	// 复核包内文件 sha256——防远端被篡改/部分提交的包静默上车。hub 仓不带锁=常态跳过
	//（现行形态，非旧版容忍）。
	if err := verifyLockAt(bundle, packDir); err != nil {
		return err
	}
	name, packVer, ver, err := readPackMeta(packDir)
	if err != nil {
		return err
	}
	// ⭐ 装前把包**复制到临时副本**，在副本上落 provenance 账——**绝不写源目录**。
	//
	// 修复的根因（hub 侧 2026-10-28 记录在案、那边只能「剔除回滚」，markettool 侧
	// 待修）：旧实现直接对 packDir（= **源包目录**）写 provenance.json ⇒
	// `--url <本地目录>` 时**把用户的源仓改了**（base_url 变成本地路径、
	// resolved_commit/ref 被改写）⇒ 装包动作污染了源仓。
	//
	// 修法：复制到临时副本 → 副本上落账 → 全流程用副本（API 模式上传副本、
	// 落盘模式拷副本、迷你包从副本派生）⇒ **源目录零写入**。
	// 锁校验仍针对 hub 原件（verifyLockAt 在此之前，校验的是原件）。
	stagedPack, stagedCleanup, err := stagePackCopy(packDir)
	if err != nil {
		return err
	}
	defer stagedCleanup()
	// 版本落账（批次一百三十九，G3）：装前把 resolved ref/commit 与源包版本写进
	// provenance.json——装完可回答「装的是哪个 commit」，outdated/血缘漂移提示消费
	// 该账。须在 verifyLockAt 之后（锁校验针对 hub 原件，落账是其上的客户端增强）；
	// 派生迷你包经 deriveExpertPack 承接同字段。
	if err := enrichProvenance(stagedPack, hubURL, *ref, bundleCommit, name, packVer); err != nil {
		return err
	}
	if ver != packAPIVersion {
		return ekiterrors.Newf("包 %s api_version=%d 与平台契约 %d 不兼容", name, ver, packAPIVersion)
	}
	if *expertAll {
		sums, err := packExperts(stagedPack)
		if err != nil {
			return err
		}
		if len(sums) == 0 {
			return ekiterrors.Newf("包 %s 内无专家可装", name)
		}
		for _, s := range sums {
			experts = append(experts, s.Dir)
		}
		fmt.Printf("展开 --expert-all：包 %s 共 %d 专家（各自独立插件）\n", name, len(experts))
	}
	// 整包与迷你包互斥（同 slug 撞车，reloadStrict 必败）——双向预检：
	// 装迷你包 → 探整包在位；装整包 → 探同名迷你包在位。拒绝并给出替代路径
	// （专家级启停 / 先卸对侧），不把原子回滚当正常流程用。
	if len(experts) > 0 && tgt.API != "" {
		if _, exists, err := apiProbePackAt(tgt.API, tok, usr, pwd, packName); err != nil {
			return err
		} else if exists {
			return ekiterrors.Newf("整包 %s 已在位：与专家级安装互斥（slug 撞车）。只需某专家请先卸载整包再装，或对已装整包用专家级启停（插件页 toggle）", packName)
		}
	}
	if len(experts) > 0 && tgt.Dest != "" {
		if _, err := os.Stat(filepath.Join(tgt.Dest, packName)); err == nil {
			return ekiterrors.Newf("整包 %s 已在 %s：与专家级安装互斥（slug 撞车）。只需某专家请先移除整包目录再装", packName, tgt.Dest)
		}
	}
	if len(experts) == 0 && tgt.API != "" {
		if minis, err := apiProbePackPrefixAt(tgt.API, tok, usr, pwd, packName+"."); err != nil {
			return err
		} else if len(minis) > 0 {
			return ekiterrors.Newf("该包的专家级迷你包已在位（%s）：与整包安装互斥（slug 撞车）。请先卸载这些迷你包再装整包；若本意是逐专家安装，改用 --expert/--expert-all", strings.Join(minis, ", "))
		}
	}
	if len(experts) == 0 && tgt.Dest != "" {
		if hits, _ := filepath.Glob(filepath.Join(tgt.Dest, packName+".*")); len(hits) > 0 {
			names := make([]string, 0, len(hits))
			for _, h := range hits {
				names = append(names, filepath.Base(h))
			}
			return ekiterrors.Newf("该包的专家级迷你包已在位（%s）：与整包安装互斥（slug 撞车）。请先移除再装整包", strings.Join(names, ", "))
		}
	}
	fmt.Printf("包就绪：%s（%s，来自 %s）\n", name, packDir, hubURL)

	if len(experts) > 0 {
		for _, e := range experts {
			dir, dname, dcleanup, err := deriveExpertPack(stagedPack, e, hubURL)
			if err != nil {
				return err
			}
			fmt.Printf("专家迷你包就绪：%s（自 %s 闭包派生）\n", dname, name)
			if tgt.API != "" {
				if err := apiInstall(tgt.API, tok, usr, pwd, dir, dname, *upload, consent); err != nil {
					dcleanup()
					return ekiterrors.Wrapf(err, "专家 %s 安装失败", e)
				}
			} else {
				if err := destInstall(tgt.Dest, dir, dname, hubURL, *force); err != nil {
					dcleanup()
					return ekiterrors.Wrapf(err, "专家 %s 落盘失败", e)
				}
			}
			dcleanup()
		}
		return nil
	}
	if tgt.API != "" {
		return apiInstall(tgt.API, tok, usr, pwd, stagedPack, name, *upload, consent)
	}
	return destInstall(tgt.Dest, stagedPack, name, hubURL, *force)
}

// resolveBundle 本地路径直接用；URL 走 git 浅克隆到临时目录。
func resolveBundle(url, ref string) (string, func(), error) {
	if _, err := os.Stat(url); err == nil {
		return url, func() {}, nil
	}
	if !strings.Contains(url, "://") && !strings.HasPrefix(url, "git@") {
		return "", nil, ekiterrors.Newf("--url 既不是存在的本地路径也不是 URL：%q", url)
	}
	tmp, err := os.MkdirTemp("", "bq-hub-*")
	if err != nil {
		return "", nil, err
	}
	if err := cloneGit(tmp, url, ref); err != nil {
		os.RemoveAll(tmp)
		return "", nil, err
	}
	return tmp, func() { os.RemoveAll(tmp) }, nil
}

// cloneGit git 浅克隆到 dst（含失败文案与提示）。包级变量：缓存测试矩阵需要
// 「第 N 次 clone」与「clone 失败」的可观测/可注入点（cache_test.go 覆盖后还原），
// 生产路径恒为 cloneGitReal。
var cloneGit = cloneGitReal

func cloneGitReal(dst, url, ref string) error {
	args := []string{"clone", "--depth", "1", "--quiet"}
	if ref != "" {
		args = append(args, "--branch", ref)
	}
	args = append(args, url, dst)
	cmd := exec.Command("git", args...)
	// 白名单环境（批次五百零一）：clone 只需 PATH/HOME/代理/CA + 私仓的
	// SSH_AUTH_SOCK；宿主其余变量（BQ_* 凭证、内部配置）不该进 git 子进程。
	cmd.Env = procx.ChildEnv([]string{"SSH_AUTH_SOCK", "GIT_SSH_COMMAND", "GIT_CONFIG_GLOBAL"})
	if out, err := cmd.CombinedOutput(); err != nil {
		return ekiterrors.Newf("git clone 失败: %v\n%s%s", err, out, cloneErrorHint(url))
	}
	return nil
}

// findPackDir 定位包目录：显式包名找 <bundle>/<pack> 或 <bundle>/packs/<pack>；
// 缺省扫描 packs/ 子目录与顶层，唯一即用、多个则列名让人选。
func findPackDir(bundle, pack string) (string, error) {
	if pack != "" {
		for _, c := range []string{filepath.Join(bundle, pack), filepath.Join(bundle, "packs", pack)} {
			if _, err := os.Stat(filepath.Join(c, "pack.yaml")); err == nil {
				return c, nil
			}
		}
		return "", ekiterrors.Newf("包 %s 未找到（找过 %s/{,%s}%s/pack.yaml）", pack, bundle, string(filepath.Separator), pack)
	}
	var found []string
	if _, err := os.Stat(filepath.Join(bundle, "pack.yaml")); err == nil {
		found = append(found, bundle)
	}
	for _, sub := range []string{bundle, filepath.Join(bundle, "packs")} {
		entries, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				if _, err := os.Stat(filepath.Join(sub, e.Name(), "pack.yaml")); err == nil {
					found = append(found, filepath.Join(sub, e.Name()))
				}
			}
		}
	}
	if len(found) == 0 {
		return "", ekiterrors.Newf("%s 内未找到任何包（缺 pack.yaml）", bundle)
	}
	if len(found) > 1 {
		names := make([]string, 0, len(found))
		for _, f := range found {
			names = append(names, filepath.Base(f))
		}
		return "", ekiterrors.Newf("仓内有多个包，请用 --pack 指定其一：%s", strings.Join(names, ", "))
	}
	return found[0], nil
}

// readPackMeta 轻量读 pack.yaml（名字+契约版本；完整校验在平台 reload）。
func readPackMeta(packDir string) (string, string, int, error) {
	raw, err := os.ReadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return "", "", 0, err
	}
	var m struct {
		Name       string `yaml:"name"`
		Version    string `yaml:"version"`
		APIVersion int    `yaml:"api_version"`
	}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return "", "", 0, ekiterrors.Wrap(err, "pack.yaml 解析")
	}
	if m.Name == "" {
		m.Name = filepath.Base(packDir)
	}
	return m.Name, m.Version, m.APIVersion, nil
}

// consentOpts 装包闸透传（批次四百四十二 depends_on 闸 + 四百四十四知情同意闸的
// 客户端面）。平台在 Install/Upgrade 暂存后、激活前判定，不满足即拒并删暂存：
// 缺依赖 ⇒ allow_missing_deps 才放行（缺依赖装上去的是「专家链断、工具不可用」的
// 半残包，须管理员明示）；变更面（破坏性）工具授权 ⇒ allow_destructive_tools 知情
// 同意才放行。CLI 缺省不传（布尔零值，闸照常拦）——同意是管理员的显式动作，
// 不是工具的缺省。
type consentOpts struct {
	allowMissingDeps      bool
	allowDestructiveTools bool
}

// packFingerprint 客户端现算 pack.yaml sha256 hex（expected_fingerprint 透传值，
// 批次四百三十八）。路径通道服务端读同一文件、按值通道 zip 同一目录，字节恒一致
// ⇒ 等于把「装上的是我本地解析过的那个包」钉进协议：zip 传输损坏/服务端暂存被
// 换在此显形为 400 拒装，而非静默入包。读不到 pack.yaml 返回空=不校验（服务端
// TOFU 语义不变；缺 pack.yaml 本身会在装载矩阵红）。
func packFingerprint(packDir string) string {
	raw, err := os.ReadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return ""
	}
	return encoding.Sha256Hex(raw)
}

// withConsentHint 服务端装包闸拒装文案里说的是 API 字段名，CLI 旗标名多一层
// 前缀差——不翻一层，管理员要二次猜。
func withConsentHint(body []byte) []byte {
	s := string(body)
	var hints []string
	if strings.Contains(s, "allow_destructive_tools") {
		hints = append(hints, "CLI 重跑加 --allow-destructive-tools")
	}
	if strings.Contains(s, "allow_missing_deps") {
		hints = append(hints, "CLI 重跑加 --allow-missing-deps")
	}
	if len(hints) == 0 {
		return body
	}
	return append(body, []byte("\n（bq-markettool："+strings.Join(hints, "；")+"）")...)
}

// apiInstall 经插件市场 API 安装：**探测式决策**（读插件登记面按在位状态直接选
// install/upgrade，不靠错误文案匹配——文案会变，登记面是契约）。core 包升级=
// 带 provenance 的社区接管（服务端闸门）。reload 在服务端同步做，超时放宽。
// upload=true 走 multipart 按值通道（zipDir 打包直传，服务端同一原子管线）；
// 缺省路径通道（POST 本地路径，须与服务器同机）。consent 透传装包闸参数
// （批次四百四十二/四百四十四）；expected_fingerprint 恒传（本地现算，见
// packFingerprint）。
func apiInstall(base, token, user, pass, packDir, name string, upload bool, consent consentOpts) error {
	base = normalizeAPIBase(base)
	if token == "" && user != "" {
		t, err := apiLogin(base, user, pass)
		if err != nil {
			return err
		}
		token = t
	}
	client := &http.Client{Timeout: 120 * time.Second}

	source, exists, err := apiProbePack(client, base, token, name)
	if err != nil {
		return err
	}
	op := "install"
	if exists {
		op = "upgrade"
		if source == "core" {
			fmt.Println("目标为内置 core 包：以带来源标记的社区版接管（旧内置版入 _trash）…")
		} else {
			fmt.Println("包已存在（market），执行升级…")
		}
	}

	url := base + "/api/v1/plugins/install"
	if op == "upgrade" {
		url = fmt.Sprintf("%s/api/v1/plugins/%s/upgrade", base, name)
	}
	fp := packFingerprint(packDir)
	var req *http.Request
	if upload {
		// query 透传（服务端 c.Query 布尔判 == "true" ⇒ false 不传=零值同义；
		// 字段名逐字对齐 IDL plugin.thrift api.json 注记）。
		q := neturl.Values{}
		if fp != "" {
			q.Set("expected_fingerprint", fp)
		}
		if consent.allowMissingDeps {
			q.Set("allow_missing_deps", "true")
		}
		if consent.allowDestructiveTools {
			q.Set("allow_destructive_tools", "true")
		}
		if len(q) > 0 {
			url += "?" + q.Encode()
		}
		body, ct, err := buildUploadBody(packDir, name)
		if err != nil {
			return err
		}
		req, _ = http.NewRequest(http.MethodPost, url, body)
		req.Header.Set("Content-Type", ct)
	} else {
		abs, err := filepath.Abs(packDir)
		if err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{
			"path":                    abs,
			"operator":                "bq-markettool",
			"expected_fingerprint":    fp,
			"allow_missing_deps":      consent.allowMissingDeps,
			"allow_destructive_tools": consent.allowDestructiveTools,
		})
		req, _ = http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return &apiError{status: resp.StatusCode, body: withConsentHint(raw)}
	}
	fmt.Printf("完成：%s\n", compactJSON(raw))
	fmt.Println("插件页可见（市场来源）；后续更新重复执行本命令即可。")
	return nil
}

// buildUploadBody 包目录现场打 zip（zipDir 单层包目录形态，root 名=插件名；目录
// 名无意义——服务端 stagePack 按包内 pack.yaml 寻址定名）并组装 multipart 体。
// 内存 buffer：领域包 zip 远小于服务端 50MB 上限，超限在此先拒。
func buildUploadBody(packDir, name string) (*bytes.Buffer, string, error) {
	tmp, err := os.CreateTemp("", "bq-upload-*.zip")
	if err != nil {
		return nil, "", err
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpName)
	if err := zipDir(packDir, tmpName, name); err != nil {
		return nil, "", ekiterrors.Wrap(err, "打包 zip")
	}
	raw, err := os.ReadFile(tmpName)
	if err != nil {
		return nil, "", err
	}
	if len(raw) > 50<<20 {
		return nil, "", ekiterrors.Newf("包 zip %dMB 超服务端 50MB 上限", len(raw)>>20)
	}
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	fw, err := mw.CreateFormFile("file", name+".zip")
	if err != nil {
		return nil, "", err
	}
	if _, err := fw.Write(raw); err != nil {
		return nil, "", err
	}
	if err := mw.WriteField("operator", "bq-markettool"); err != nil {
		return nil, "", err
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return body, mw.FormDataContentType(), nil
}

// apiProbePack 查插件登记面：返回 (source, 是否在位)。匿名可达（auth-off 部署）
// 与 Bearer 两兼容；401/403 给出凭据提示而非裸状态码。
func apiProbePack(client *http.Client, base, token, name string) (string, bool, error) {
	req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/plugins/admin", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false, apiDialHint(base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", false, ekiterrors.Newf("插件登记面 %d：请提供有效凭据（--token 或 --user/--pass，须 admin；亦可 BQMT_TOKEN/BQMT_USER+BQMT_PASS 常设）", resp.StatusCode)
	}
	if resp.StatusCode/100 != 2 {
		return "", false, &apiError{status: resp.StatusCode, body: raw}
	}
	var out struct {
		Data struct {
			Plugins []struct {
				Name   string `json:"name"`
				Source string `json:"source"`
			} `json:"plugins"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", false, ekiterrors.Wrap(err, "登记面响应解析")
	}
	for _, p := range out.Data.Plugins {
		if p.Name == name {
			return p.Source, true, nil
		}
	}
	return "", false, nil
}

// apiProbePackAt 带 --api/--token/--user/--pass 上下文的单包在位探测
// （登录换 token 语义与 apiInstall 一致；专家级预检用）。
func apiProbePackAt(apiBase, token, user, pass, name string) (string, bool, error) {
	base := normalizeAPIBase(apiBase)
	tok := token
	if tok == "" && user != "" {
		t, err := apiLogin(base, user, pass)
		if err != nil {
			return "", false, err
		}
		tok = t
	}
	return apiProbePack(&http.Client{Timeout: 120 * time.Second}, base, tok, name)
}

// apiProbePackPrefixAt 登记面按前缀列插件名（整包安装的反向互斥预检：
// 该包的 <pack>.<expert> 迷你包是否在位）。
func apiProbePackPrefixAt(apiBase, token, user, pass, prefix string) ([]string, error) {
	base := normalizeAPIBase(apiBase)
	tok := token
	if tok == "" && user != "" {
		t, err := apiLogin(base, user, pass)
		if err != nil {
			return nil, err
		}
		tok = t
	}
	client := &http.Client{Timeout: 120 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/plugins/admin", nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, apiDialHint(base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ekiterrors.Newf("插件登记面 %d：请提供有效凭据（--token 或 --user/--pass，须 admin；亦可 BQMT_TOKEN/BQMT_USER+BQMT_PASS 常设）", resp.StatusCode)
	}
	if resp.StatusCode/100 != 2 {
		return nil, &apiError{status: resp.StatusCode, body: raw}
	}
	var out struct {
		Data struct {
			Plugins []struct {
				Name string `json:"name"`
			} `json:"plugins"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, ekiterrors.Wrap(err, "登记面响应解析")
	}
	var hits []string
	for _, p := range out.Data.Plugins {
		if strings.HasPrefix(p.Name, prefix) {
			hits = append(hits, p.Name)
		}
	}
	return hits, nil
}

type apiError struct {
	status int
	body   []byte
}

func (e *apiError) Error() string {
	return fmt.Sprintf("API %d: %s", e.status, strings.TrimSpace(string(e.body)))
}

func apiLogin(base, user, pass string) (string, error) {
	payload, _ := json.Marshal(map[string]string{"username": user, "password": pass, "client_id": "bq-markettool"})
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Post(base+"/api/v1/auth/login", "application/json", bytes.NewReader(payload))
	if err != nil {
		return "", apiDialHint(base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		hint := ""
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			hint = fmt.Sprintf("（用户名或口令不符；核对 --user/--pass，或改用 --token/%s）", envToken)
		}
		return "", ekiterrors.Newf("登录失败 %d: %s%s", resp.StatusCode, strings.TrimSpace(string(raw)), hint)
	}
	var out struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Data.Token == "" {
		return "", ekiterrors.Newf("登录响应无 token: %s", strings.TrimSpace(string(raw)))
	}
	return out.Data.Token, nil
}

// destInstall 落盘模式：拷入 experts/<name>/，缺 provenance.json 补来源标记。
// force=true 时目标已存在=先移旧版入 <dest>/_trash/ 再重装（落盘模式的升级通道，
// 免手删；_trash 前缀与平台装载面的下划线跳过口径一致，不会被当成包加载）。
func destInstall(dest, packDir, name, srcURL string, force bool) error {
	target := filepath.Join(dest, name)
	if _, err := os.Stat(target); err == nil {
		if !force {
			return ekiterrors.Newf("%s 已存在（API 模式升级请走 --api；落盘覆盖请加 --force，旧版自动移入 %s）", target, filepath.Join(dest, "_trash"))
		}
		trash := filepath.Join(dest, "_trash")
		if err := os.MkdirAll(trash, 0o755); err != nil {
			return err
		}
		stashed := filepath.Join(trash, fmt.Sprintf("%s-%s", name, time.Now().Format("20060102-150405")))
		if err := os.Rename(target, stashed); err != nil {
			return ekiterrors.Wrapf(err, "旧版移入 %s 失败", stashed)
		}
		fmt.Printf("旧版已移入：%s\n", stashed)
	}
	if err := copyTree(packDir, target); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(target, "provenance.json")); err != nil {
		prov, _ := json.MarshalIndent(map[string]string{
			"base_url": srcURL, "pack": name, "generated_at": time.Now().Format("2006-01-02"),
		}, "", "  ")
		if err := os.WriteFile(filepath.Join(target, "provenance.json"), append(prov, '\n'), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("已落盘：%s\n重启服务或控制台「重载」生效；落盘模式不登记 bq_plugin（插件页不可见），长期使用建议 --api 模式。\n", target)
	return nil
}

// enrichProvenance 版本落账：把 base_url/pack/pack_version/resolved_ref/commit 并入
// provenance.json（保留既有字段如 source/derived_from——map 合并不清账）。ref 仅在
// 显式 --ref 时落（缺省分支由 commit 说话）；非 git 来源 commit 为空自然跳过。
func enrichProvenance(packDir, srcURL, ref, commit, packName, packVersion string) error {
	prov := map[string]string{}
	if raw, err := os.ReadFile(filepath.Join(packDir, "provenance.json")); err == nil {
		_ = json.Unmarshal(raw, &prov) // 坏 JSON 不阻塞安装：字段重建覆盖
	}
	prov["base_url"] = srcURL
	prov["pack"] = packName
	if packVersion != "" {
		prov["pack_version"] = packVersion
	}
	// 空 ref/commit 删键不留残值：换分支/换来源重装时旧账会失实。
	if ref != "" {
		prov["resolved_ref"] = ref
	} else {
		delete(prov, "resolved_ref")
	}
	if commit != "" {
		prov["resolved_commit"] = commit
	} else {
		delete(prov, "resolved_commit")
	}
	prov["generated_at"] = time.Now().Format("2006-01-02")
	out, err := json.MarshalIndent(prov, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(packDir, "provenance.json"), append(out, '\n'), 0o644)
}

// cloneErrorHint 克隆失败时的可诊断提示。
//
// ⭐ 「exit status 128」极难自查：最常见的根因是**本机 git 的 URL 改写规则**
// （`url.<x>.insteadOf`）把 HTTPS 悄悄改成了 SSH ⇒ 端口/凭据/网络路径全变。
// 实测（2026-10-28）：本机配了 `url.git@github.com:.insteadOf https://github.com/`，
// 而 ~/.ssh/config 又把 github.com 指到 ssh.github.com:443 ⇒ 443 入口不通 ⇒
// 报「exit status 128 / Connection to 20.205.243.160 port 443 timed out」——
// 没人会从这行字联想到「你的 URL 被改写了」。
//
// ⇒ 失败时把**实际生效的改写规则**摊开，用户一眼能看出自己请求的 URL 去了哪。
func cloneErrorHint(url string) string {
	diag := exec.Command("git", "config", "--get-regexp", `^url\..*\.insteadof$`)
	diag.Env = procx.ChildEnv(nil)
	out, err := diag.Output()
	if err != nil || len(out) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n—— 诊断：本机 git 配置了 URL 改写规则（insteadOf），实际克隆目标已被改写：\n")
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		b.WriteString("   " + line + "\n")
	}
	fmt.Fprintf(&b, "   你请求的 URL：%s\n", url)
	b.WriteString("   想绕过改写：显式用 SSH/直连地址，或临时清空该规则（git -c url.<x>.insteadOf=）。\n")
	return b.String()
}

// stagePackCopy 把包目录复制到临时副本（装前落账用）。
//
// ⭐ 存在的理由：装包动作**不得写源目录**——源可能是用户的源仓（--url <本地目录>）
// 或 hub 克隆；写它就是把「装」变成了「改源」。
func stagePackCopy(packDir string) (string, func(), error) {
	tmp, err := os.MkdirTemp("", "bq-pack-*")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	staged := filepath.Join(tmp, "pack")
	if err := copyTree(packDir, staged); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return staged, cleanup, nil
}

func copyTree(src, dst string) error {
	return fsutil.CopyDir(src, dst, func(name string) bool {
		return name == ".DS_Store" || name == ".git" // macOS/仓库垃圾文件不入包
	})
}

func compactJSON(raw []byte) string {
	var buf bytes.Buffer
	if json.Indent(&buf, raw, "", "  ") == nil {
		return buf.String()
	}
	return string(raw)
}

// verifyLockAt 远端 bundle 的 skills-lock.json 一致性复核（批次一百，G11；CubePlex
// computedHash 借鉴）：锁存在时，凡路径落在包目录内的条目重算 sha256 比对——缺失/
// 不符即拒装（fail 方向安全）。锁由 seed-sync --apply 生成进主仓 seed（批次九十八同
// 格式：{algorithm,files:{rel:{sha256,size}}}）；hub 仓缺省不带锁（bundle 快照形态
// 由 hub 仓自定），无锁即跳过复核——现行 hub 的常态路径，非旧版容忍。
func verifyLockAt(bundle, packDir string) error {
	lockPath := filepath.Join(bundle, "skills-lock.json")
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return nil // hub 仓不带锁=常态；带锁则强制复核
	}
	var lock struct {
		Files map[string]struct {
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"files"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return ekiterrors.Wrap(err, "skills-lock.json 解析失败")
	}
	rel, err := filepath.Rel(bundle, packDir)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	prefix := ""
	if rel != "." {
		prefix = rel + "/"
	}
	checked := 0
	for entry, meta := range lock.Files {
		if prefix != "" && !strings.HasPrefix(entry, prefix) {
			continue // 只核本包范围的条目（多包仓按需安装）
		}
		data, err := os.ReadFile(filepath.Join(bundle, filepath.FromSlash(entry)))
		if err != nil {
			return ekiterrors.Newf("skills-lock 指向的文件缺失: %s", entry)
		}
		if encoding.Sha256Hex(data) != meta.SHA256 {
			return ekiterrors.Newf("skills-lock 漂移: %s（sha256 不符——远端与锁不一致，拒装；确认 hub 侧 seed-sync 刷新后重试）", entry)
		}
		checked++
	}
	if checked > 0 {
		fmt.Printf("skills-lock 校验通过（%d 文件）。\n", checked)
	}
	return nil
}
