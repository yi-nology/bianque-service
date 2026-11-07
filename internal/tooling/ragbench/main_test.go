package ragbench

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/oagentkit/runtime/procx"
)

// 子进程约定：标记「本次进程是被测的 --help 子进程」并带上要传的参数。
const (
	usageSubprocEnv = "BQ_RAGBENCH_USAGE_SUBPROC"
	usageArgsEnv    = "BQ_RAGBENCH_USAGE_ARGS"
)

// expectedUsage 是参数面的完整快照（flag 名 + 类型 + 用法文案 + 缺省值）。
//
// 快照取自搬迁前的 cmd/bq-ragbench（`--help` 原文），不是从搬迁后的实现反推——
// 机械改造最易犯的错正是 flag 名/缺省值悄悄漂移，而 FlagSet 化之后 flag 名直接
// 决定命令行兼容性（族门面分发也靠它）。
var expectedUsage = []string{
	"  -concurrency int",
	"索引并发（生产 Rescan 同款） (default 2)",
	"  -embed-dim int",
	"向量维度 (default 512)",
	"  -embed-model string",
	"embedding 模型名 (default \"bge-small-zh-v1.5\")",
	"  -embed-url string",
	"embedding OpenAI 兼容根 (default \"http://127.0.0.1:18990/v1\")",
	"  -inspect-collection string",
	"只读检查指定集合行数后退出",
	"  -kb string",
	"知识库根目录 (default \"knowledge\")",
	"  -keep",
	"保留 bench Milvus 集合与工作目录",
	"  -llm-key-env string",
	"LLM API key 环境变量名 (default \"OPENAI_API_KEY\")",
	"  -llm-model string",
	"LLM 模型名",
	"  -llm-url string",
	"LLM OpenAI 兼容根（改写问句生成；空=跳过改写族）",
	"  -milvus-addr string",
	"Milvus gRPC 地址 (default \"127.0.0.1:19530\")",
	"  -out string",
	"报告 markdown 输出文件（缺省仅 stdout）",
	"  -para-n int",
	"LLM 改写查询数 (default 100)",
	"  -probe-n int",
	"标题探针查询数 (default 300)",
	"  -sample int",
	"采样文件数上限（0=全量；确定性 stride 采样）",
	"  -skip-index",
	"跳过索引阶段（复用既有 bench 集合，须 -keep 之前跑过）",
	"  -topk int",
	"检索 topK (default 5)",
	"  -work string",
	"工作目录（沙盘语料/改写缓存/明细 JSON） (default \"/tmp/ragbench\")",
}

// TestFlagSurface 钉住参数面：--help 的 usage 全文必须与搬迁前逐字一致。
//
// 用子进程跑真实 flag 解析——Main 内部是 flag.ExitOnError，-h 会在 flag 包里
// 直接 os.Exit(0)，同进程内跑会带崩测试二进制。
func TestFlagSurface(t *testing.T) {
	if os.Getenv(usageSubprocEnv) == "1" {
		os.Exit(Main(strings.Fields(os.Getenv(usageArgsEnv))))
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("取测试二进制路径: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestFlagSurface$")
	cmd.Env = procx.ChildEnv([]string{usageSubprocEnv + "=1", usageArgsEnv + "=--help"})
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("跑 --help 子进程: %v\nstderr:\n%s", err, stderr.String())
	}
	got := stderr.String()
	for _, want := range expectedUsage {
		if !strings.Contains(got, want) {
			t.Errorf("usage 缺 %q，实际:\n%s", want, got)
		}
	}
}

// TestGroupFromTitle 钉住组键语义（评测的组级命中判定建立在这上面）。
func TestGroupFromTitle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"案例 0908-2apd：对主机做一次安全审计", "对主机做一次安全审计"},
		{"案例 x：  磁盘满  ", "磁盘满"},
		{"没有冒号的标题", "没有冒号的标题"},
		{"案例 y：", "案例 y："},
	}
	for _, c := range cases {
		if got := groupFromTitle(c.in); got != c.want {
			t.Errorf("groupFromTitle(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

// TestStrideSample 钉住确定性等距采样（保序、样本数上限）。
func TestStrideSample(t *testing.T) {
	docs := make([]doc, 10)
	for i := range docs {
		docs[i] = doc{rel: string(rune('a' + i))}
	}
	out := strideSample(docs, 5)
	if len(out) != 5 {
		t.Fatalf("采样数 = %d，期望 5", len(out))
	}
	for i := 1; i < len(out); i++ {
		if out[i-1].rel >= out[i].rel {
			t.Errorf("采样未保序: %q 在 %q 之后", out[i-1].rel, out[i].rel)
		}
	}
	if same := strideSample(docs, 20); len(same) != len(docs) {
		t.Errorf("n 大于样本数时应原样返回，实际 %d", len(same))
	}
}

// legacyScore 复刻改造前的**手搓判分**，仅用于等价性反向验证。
//
// 为什么留一份旧实现：这份报告是「向量面开闸/去留」的决策依据 ⇒ 换判分实现
// （改走上游 agent-memory/evaluation）**不得让报告里的数字变样**。断言必须来自
// 独立路径（旧算式 vs 新算式），而不是拿新实现自己生成期望值——那是判据自指，
// 绿得毫无意义。
func legacyScore(target string, groups []string) (hit1, hitK bool, mrr float64) {
	rank := 0
	for i, g := range groups {
		if g == target {
			rank = i + 1
			break
		}
	}
	if rank > 0 {
		hitK = true
		mrr = 1.0 / float64(rank)
		if rank == 1 {
			hit1 = true
		}
	}
	return
}

// TestScoreGroupMatchesLegacyMetrics 判分改造的等价性反向验证。
//
// 覆盖到手的边界：首位命中 / 中位命中 / 未命中 / 空返回 / 重复命中 / 未映射文件
// （组为空串）/ 目标组为空串。
func TestScoreGroupMatchesLegacyMetrics(t *testing.T) {
	cases := []struct {
		name   string
		target string
		groups []string
	}{
		{"首位命中", "g1", []string{"g1", "g2"}},
		{"中位命中", "g1", []string{"g2", "g3", "g1"}},
		{"未命中", "g1", []string{"g2", "g3"}},
		{"空返回", "g1", nil},
		{"重复命中（上游按首次计）", "g1", []string{"g1", "g1"}},
		{"未映射文件组为空串", "g1", []string{"", "g1"}},
		{"目标组为空串", "", []string{"", "g2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := qcase{Family: "title", Query: "q", Target: tc.target}
			hit1, hitK, mrr, _, rank := scoreGroup(q, tc.groups, 5)
			l1, lK, lmrr := legacyScore(tc.target, tc.groups)
			if hit1 != l1 {
				t.Fatalf("hit@1 不一致：新=%v 旧=%v（groups=%v）", hit1, l1, tc.groups)
			}
			if hitK != lK {
				t.Fatalf("hit@k 不一致：新=%v 旧=%v（groups=%v）", hitK, lK, tc.groups)
			}
			if math.Abs(mrr-lmrr) > 1e-9 {
				t.Fatalf("MRR 不一致：新=%v 旧=%v（groups=%v）", mrr, lmrr, tc.groups)
			}
			// 命中位也要一致：旧算式直接给出，新算式由 MRR 反解（不另算一遍口径）。
			wantRank := 0
			if lmrr > 0 {
				wantRank = int(math.Round(1 / lmrr))
			}
			if rank != wantRank {
				t.Fatalf("命中位不一致：新=%d 旧=%d（groups=%v）", rank, wantRank, tc.groups)
			}
		})
	}
}

// TestQualityHeaderFollowsTopK 报告表头的 hit@k 必须跟随实际 topK。
//
// 写死「hit@5」是**说谎**：指标实际是「前 k 内命中」，而 -topk 改了 k 之后标签
// 仍称 5 ⇒ 读报告的人会把不同口径的数字并排比。
func TestQualityHeaderFollowsTopK(t *testing.T) {
	h := qualityHeader(7)
	if !strings.Contains(h, "hit@7") {
		t.Fatalf("表头未跟随 topK：%q", h)
	}
	if strings.Contains(h, "hit@5") {
		t.Fatalf("表头仍写死 hit@5：%q", h)
	}
}
