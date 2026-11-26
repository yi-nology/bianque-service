package scheduler

// 事件面成本口径的**跨侧**契约钉（批次四百七十三）。
//
// # 为什么已有那条判据不够
//
// `usage_event_payload_internal_test.go` 把**后端事件 payload** 钉得很死（三态互斥），
// 但它钉的是**后端自己**。前端 `web/src/utils/usage.ts` 读哪几个键，由**前端自己的
// 测试**（web/src/utils/usage.test.ts）用**另一份手抄的 fixture** 守着——两份副本，
// **零交叉校验**。
//
// ⇒ 两侧任一侧改键名，另一侧那份副本**不会响**：
//
//   · 后端把 cost_unpriced 改名 ⇒ 后端测试红（有人会去改它）⇒ 前端**没跟着改**
//     ⇒ 前端读到的恒 undefined ⇒ unpricedCalls 恒 0 ⇒
//       「运维没配该模型单价」被静默读成「已计价但金额为 0」（免费模型）
//     ⇒ **账目缺口在看板上消失**，而指标面还在告警 ⇒ 两面互相打脸；
//   · 前端把 cost_unpriced 改名 ⇒ 前端测试红（有人会去改它）⇒ 后端**没跟着改**
//     ⇒ 同上，反向。
//
// 这与「段位契约钉手抄清单」是**同一族病**：契约断言只在一侧、两侧各抄一份。
// 本仓的账目面此前就栽过同一形态（§8.50：把「聚合脚本没查这个键」当成「没有这个
// 字段」——**没查 ≠ 没有**）。
//
// # 本用例钉三条
//
//  1. **事件类型名跨侧逐字相等**：前端按事件类型分派用的字面量必须与后端常量
//     `eventbus.EventLLMUsage` 相同。前端事件类型带 `(string & {})` 逃生舱
//     （web/src/types/domain.ts）⇒ **打错字不报编译错**，只会静默不认这个事件
//     ⇒ 用量面板恒空、思考流缺轮次，且没有任何门禁会响。
//  2. **成本口径两键两侧都在**：后端真实产出的 payload 必须带 cost_usd 与
//     cost_unpriced（各计价态由**真实发布器**产出），且前端消费面**必须读**这两个键。
//  3. **前端读的成本键不得多于后端产的**：前端读一个后端不产的 cost_* 键
//     ⇒ 恒 undefined ⇒ 静默。
//
// # 判据面都是派生的，没有一处手抄
//
//   后端侧 = **真实发布器**跑三种计价态产出的 payload 键并集（运行期派生，
//     连脱敏管道一起过——运维看见的就是这一面）；
//   前端侧 = **按内容定位**的消费面文件（找定义 costVerdict 的文件），不钉路径
//     ⇒ 改名/搬家不红；**找不到才红**（那时才是"前端没有成本口径消费面了"）。

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// frontendSrcRoot 前端源码根（测试进程工作目录 = 包目录，三级上溯到仓根）。
const frontendSrcRoot = "../../../../bianque-frontend/src"

// costContractKeys 成本口径的两条边界键——「没配价」与「免费」必须能分开。
// 这不是抄后端：它是**契约本身**（后端必须能表达这两态、前端必须能读出这两态）。
var costContractKeys = []string{"cost_usd", "cost_unpriced"}

func TestUsageCostContractCrossSide(t *testing.T) {
	if _, err := os.Stat(frontendSrcRoot); err != nil {
		t.Skip("前端兄弟仓不在位——成本口径契约面由 bianque-frontend 仓承接")
	}
	// ── 后端侧：真实发布器跑三种计价态 ⇒ 产出键并集（运行期派生）──────────────
	pricing := map[string]ModelPricing{
		"paid-model": {InputPerM: 1, OutputPerM: 2},
		"free-model": {InputPerM: 0, OutputPerM: 0},
	}
	emitted := map[string]bool{}
	records := []llm.UsageRecord{
		// ① 已计价 ⇒ 带 cost_usd
		{Agent: "specialists/probe", Model: "paid-model",
			PromptTokens: 1_000_000, CompletionTokens: 1_000_000},
		// ② 未配价 ⇒ 带 cost_unpriced
		{Agent: "specialists/probe", Model: "not-priced-model",
			PromptTokens: 1000, CompletionTokens: 1000},
		// ③ 免费模型（显式配 0 单价）⇒ 两个键都不带
		{Agent: "specialists/probe", Model: "free-model",
			PromptTokens: 1000, CompletionTokens: 1000},
		// ④ 带可选字段的一条（finish_reason / iteration 是条件键，一并覆盖）
		{Agent: "specialists/probe", Model: "paid-model",
			PromptTokens: 1000, CompletionTokens: 1000,
			FinishReason: "stop", Iteration: 2},
	}
	for _, rec := range records {
		for k := range usageEventPayload(t, pricing, rec) {
			emitted[k] = true
		}
	}
	for _, k := range costContractKeys {
		if !emitted[k] {
			t.Fatalf("后端事件 payload 未产出 %s —— 成本口径跨侧不一致：后端改了键名而前端"+
				"（仍读 %s）没跟着改 ⇒ 前端恒读到 undefined ⇒ 「没配价」被读成「免费模型」，"+
				"账目缺口静默消失。两侧必须一起改（改完同步更新本用例的 costContractKeys 声明）",
				k, k)
		}
	}

	// ── 前端侧：按内容定位成本口径消费面 ──────────────────────────────────────
	path, src := frontendCostConsumer(t)

	// ① 事件类型名跨侧逐字相等（前端类型有 (string & {}) 逃生舱 ⇒ 打错字不报编译错）。
	dispatchRe := regexp.MustCompile(`\.type\s*(?:!==|===|==)\s*['"]` +
		regexp.QuoteMeta(eventbus.EventLLMUsage) + `['"]`)
	if !dispatchRe.MatchString(src) {
		t.Fatalf("前端消费面 %s 未按后端事件类型 %q 分派（前端 EventType 带 (string & {}) "+
			"逃生舱 ⇒ 名字对不上不报编译错，只会静默不认这个事件 ⇒ 用量面板恒空）",
			path, eventbus.EventLLMUsage)
	}

	// ② 成本口径两键：前端必须读（后端仍在产出 ⇒ 不读就是恒 undefined）。
	for _, k := range costContractKeys {
		re := regexp.MustCompile(`payload\??\.` + regexp.QuoteMeta(k) + `\b`)
		if !re.MatchString(src) {
			t.Errorf("前端消费面 %s 不再读 %s（后端事件 payload 仍产出该键 ⇒ 恒 undefined ⇒ "+
				"「没配价」会被读成「免费模型」，账目缺口静默消失）", path, k)
		}
	}

	// ③ 前端读的成本键不得多于后端产的（读了不存在的 ⇒ 恒 undefined）。
	readRe := regexp.MustCompile(`payload\??\.(cost_[a-z_]+)\b`)
	read := map[string]bool{}
	for _, m := range readRe.FindAllStringSubmatch(src, -1) {
		read[m[1]] = true
	}
	var extra []string
	for k := range read {
		if !emitted[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	if len(extra) > 0 {
		t.Errorf("前端读了后端不产的成本键（恒 undefined）: %v（后端产出键: %v）",
			extra, sortedSet(emitted))
	}
}

// costVerdictDefRe 前端成本口径消费面的**定义**锚点（导出函数定义处）。
// 用定义而非引用：消费方 import 它、测试也调用它 ⇒ 引用锚点会命中多份真相。
var costVerdictDefRe = regexp.MustCompile(`export\s+function\s+costVerdict\b`)

// frontendCostConsumer 按内容定位前端的成本口径消费面文件。
//
// 锚点 = 定义 costVerdict 的文件（**语义锚点** ⇒ 改名/搬家不红）。
// 找不到 ⇒ 红（前端没有成本口径消费面了 ⇒ 契约无从校验）。
func frontendCostConsumer(t *testing.T) (string, string) {
	t.Helper()
	var hits []string
	var src string
	err := filepath.Walk(frontendSrcRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case "node_modules", "dist", "build", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") {
			return nil
		}
		if strings.HasSuffix(path, ".test.ts") || strings.HasSuffix(path, ".test.tsx") {
			return nil // 测试文件不是消费面（它自带一份手抄 fixture——那正是本用例要补的洞）
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// **定义**锚点（不是引用锚点）：消费方 import 它、测试调用它 ⇒ 引用锚点会命中多份。
		if !costVerdictDefRe.MatchString(string(raw)) {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Join(frontendSrcRoot, "..", ".."), path)
		hits = append(hits, rel)
		src = string(raw)
		return nil
	})
	if err != nil {
		t.Fatalf("遍历前端源码: %v", err)
	}
	switch len(hits) {
	case 0:
		t.Fatalf("前端找不到成本口径消费面（%s 下无 costVerdict 定义）——成本口径四态无人实现，契约破", frontendSrcRoot)
	case 1:
		// 唯一命中：正常。
	default:
		t.Fatalf("前端成本口径消费面不唯一（命中 %d 处：%v）——判据面对多真相，须人工收敛", len(hits), hits)
	}
	return hits[0], src
}

// sortedSet 把集合排序输出（失败信息可读）。
func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
