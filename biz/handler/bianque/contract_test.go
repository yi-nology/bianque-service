// Package handlers_test 契约一致性测试：idl/bianque.thrift 声明的全部路由必须与
// 生成 router 实际注册的运行时路由完全一致——hz update 漏跑、router 接线被误删
// （含 SSE / Markdown 直出两个体直写端点）在此被拦截（Phase② Hz-4 延续）。
// 路由本身由 hz 从 IDL 生成，漂移面收敛为「IDL ↔ 生成产物」。
// 注：method 统一小写（与 IDL api.get/api.post 捕获值一致）。
package bianque_test

import (
	"bufio"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server"

	router "git.enjoye.top/enjoydream/bianque/biz/router/bianque"
)

// parseIDLRoutes 解析 idl/bianque.thrift 的 service 方法注解，
// 返回 method+path 归一集合（method 小写）。
// 识别 (api.get|post|put|delete="/...")——delete 自 a0eb019（队列条目/目标撤销）起出现，
// 此前正则只认 get|post，把已注册的 DELETE 路由误报成孤儿。
func parseIDLRoutes(t *testing.T) map[string]bool {
	t.Helper()
	const idlPath = "../../../idl/bianque.thrift"
	f, err := os.Open(idlPath)
	if err != nil {
		t.Skipf("IDL 不存在（%v），跳过契约一致性检查", err)
	}
	defer func() { _ = f.Close() }()

	routes := map[string]bool{}
	scanner := bufio.NewScanner(f)
	re := regexp.MustCompile(`\(api\.(get|post|put|delete)="(/[^"]+)"\)`)
	for scanner.Scan() {
		if m := re.FindStringSubmatch(strings.TrimSpace(scanner.Text())); m != nil {
			routes[strings.ToLower(m[1])+" "+m[2]] = true
		}
	}
	return routes
}

// handWrittenRoutes **手写路由例外清单**（批次四百二十一）。
//
// ⭐ 为什么需要它：某些路由的**真实实现是手写的**（SSE 流、文件下载等无法用 thrift
// view 表达的形态），若同时在 IDL 里声明，`hz update` 会生成一份**同名空壳**
// ⇒ 与手写实现函数重名冲突 ⇒ 整个 biz 包编译不过。
// ⇒ 这类路由**不在 IDL 声明**，改在此登记（契约门禁仍然要求它「已注册」，
// 只是不要求「契约声明」——**漂移检查不减，只是换了个登记处**）。
//
// ⚠️ 纪律：清单要**短且每条有理由**——它是「契约外的例外」，不是「不想被检查的地方」。
// 新增条目时必须写清「为何不能进 IDL」。
var handWrittenRoutes = map[string]string{
	"get /api/v1/overview/activity": "总览实时活动流：SSE 逐条推送（帧是活动记录不是总览视图）⇒ IDL 无法表达；实现见 overview_extra.go",
}

// TestContractRoutesRegistered IDL 契约与生成 router 运行时注册路由双向一致
// （多、少、改任何一侧都算漂移并报错）。
func TestContractRoutesRegistered(t *testing.T) {
	idl := parseIDLRoutes(t)
	if len(idl) == 0 {
		t.Fatal("IDL 解析到 0 条路由，解析逻辑或 IDL 格式异常")
	}

	h := server.New()
	router.Register(h)
	registered := map[string]bool{}
	for _, r := range h.Routes() {
		registered[strings.ToLower(r.Method)+" "+r.Path] = true
	}

	missing := []string{} // 契约声明但未注册
	orphan := []string{}  // 已注册但契约缺失
	for r := range registered {
		if !idl[r] {
			// 手写路由例外：不要求 IDL 声明（见 handWrittenRoutes 的注释）。
			if _, ok := handWrittenRoutes[r]; ok {
				continue
			}
			orphan = append(orphan, r)
		}
	}
	for r := range idl {
		if !registered[r] {
			missing = append(missing, r)
		}
	}
	if len(orphan) > 0 || len(missing) > 0 {
		sort.Strings(orphan)
		sort.Strings(missing)
		t.Errorf("契约漂移：已注册但契约缺失 %v；契约声明但未注册 %v", orphan, missing)
	}
}

// TestHandWrittenRoutesRegistered 手写路由例外清单里的每一条都**必须真在注册表里**，
// 且生成 router 源码里必须有标准化保护注释标记（批次四百三十八 + 批B5 双校验）。
//
// ⭐ 为什么必须有这条：例外清单此前只**豁免**「已注册但契约缺失」的孤儿报错——
// 它**不要求**例外路由真的在注册表里 ⇒ `hz update` 把手写路由行删掉时（生成器
// 只认 IDL 声明 ⇒ 生成文件里的手写路由行**必被删**），契约门禁**一声不吭**。
// 实弹：本批跑 `make idl-gen` 时 `/api/v1/overview/activity` 被静默删除，而门禁全绿
// ⇒ 例外清单退化成「永远不报警的活规则」。
//
// ⇒ 本条把例外清单变成**双向**：既豁免契约缺失，又**强制它在场**。
//
// 批B5 追加第二重校验：路由注册在运行时内存里，救援者 grep 二进制无从下手——
// 源码文本里必须有标准标记行 `// DO NOT DELETE: HANDWRITTEN_ROUTE <method> <path>`，
// hz 重写后补回路由的人 grep 该标记即可直达现场。路由存在 + 标记在场，缺一即红。
func TestHandWrittenRoutesRegistered(t *testing.T) {
	h := server.New()
	router.Register(h)
	registered := map[string]bool{}
	for _, r := range h.Routes() {
		registered[strings.ToLower(r.Method)+" "+r.Path] = true
	}
	missing := []string{}
	for r := range handWrittenRoutes {
		if !registered[r] {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Errorf("手写路由未注册：%v（`hz update` 只认 IDL 声明 ⇒ 会删掉生成文件里的"+
			"手写路由行；必须手工补回 biz/router/bianque/bianque.go。补不回就把它移出"+
			"例外清单并改走 IDL 声明）", missing)
	}

	// 保护注释标记在场校验（批B5）：对例外清单逐条断言 router 源码含
	// `// DO NOT DELETE: HANDWRITTEN_ROUTE <method> <path>` 标准标记行。
	const routerPath = "../../router/bianque/bianque.go"
	src, err := os.ReadFile(routerPath)
	if err != nil {
		t.Fatalf("router 源文件不可读（%v）——保护注释标记无从校验", err)
	}
	markMissing := []string{}
	for r := range handWrittenRoutes {
		marker := "// DO NOT DELETE: HANDWRITTEN_ROUTE " + r
		if !strings.Contains(string(src), marker) {
			markMissing = append(markMissing, marker)
		}
	}
	if len(markMissing) > 0 {
		sort.Strings(markMissing)
		t.Errorf("手写路由保护注释标记缺失：%v（在 biz/router/bianque/bianque.go 对应"+
			"路由行上方补标准标记 `// DO NOT DELETE: HANDWRITTEN_ROUTE <method> <path>`"+
			"——hz 重写吞路由后救援者靠它 grep 直达现场）", markMissing)
	}
}
