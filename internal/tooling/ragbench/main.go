// Package ragbench 是 bq-ragbench 知识检索对拍基准的可导入实现。
//
// bq-ragbench — 知识检索对拍基准（sparse TF-IDF vs dense Milvus vs hybrid RRF）。
// 一次性评估工具：贴生产代码路径（agentkit rag.NewLocal + rag/milvus.NewStore + rag.NewHybrid），
// 两路同语料同覆盖，双查询族（标题探针=词面上界 + LLM 改写症状问句=真实分布），
// 产出 hit@1/hit@5/MRR/时延与索引成本数据，为「向量面开闸/去留」提供决策依据。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool ragbench …）。
package ragbench

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/oagentkit/rag"
	"github.com/oagentkit/rag/milvus"
	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/concurrency/fanout"
	ekitretry "github.com/oekit/concurrency/retry"

	"git.enjoye.top/enjoydream/bianque/internal/memstore"
)

// Main 是命令行入口：解析参数并执行，返回进程退出码（0=成功，1=失败）。
//
// 参数面用独立 FlagSet 而非全局 flag——族门面把多个工具塞进同一个二进制，全局
// flag 集会让同名 flag 互相覆盖（flag redefined panic），且各工具的 flag 语义
// 互不相干。
func Main(args []string) int {
	log.SetFlags(log.Ltime)

	fs := flag.NewFlagSet("ragbench", flag.ExitOnError)
	var (
		kbDir     = fs.String("kb", "knowledge", "知识库根目录")
		workDir   = fs.String("work", "/tmp/ragbench", "工作目录（沙盘语料/改写缓存/明细 JSON）")
		sample    = fs.Int("sample", 0, "采样文件数上限（0=全量；确定性 stride 采样）")
		probeN    = fs.Int("probe-n", 300, "标题探针查询数")
		paraN     = fs.Int("para-n", 100, "LLM 改写查询数")
		topK      = fs.Int("topk", 5, "检索 topK")
		conc      = fs.Int("concurrency", 2, "索引并发（生产 Rescan 同款）")
		skipIndex = fs.Bool("skip-index", false, "跳过索引阶段（复用既有 bench 集合，须 -keep 之前跑过）")
		embedURL  = fs.String("embed-url", "http://127.0.0.1:18990/v1", "embedding OpenAI 兼容根")
		embedMod  = fs.String("embed-model", "bge-small-zh-v1.5", "embedding 模型名")
		embedDim  = fs.Int("embed-dim", 512, "向量维度")
		mvAddr    = fs.String("milvus-addr", "127.0.0.1:19530", "Milvus gRPC 地址")
		inspect   = fs.String("inspect-collection", "", "只读检查指定集合行数后退出")
		llmURL    = fs.String("llm-url", "", "LLM OpenAI 兼容根（改写问句生成；空=跳过改写族）")
		llmMod    = fs.String("llm-model", "", "LLM 模型名")
		llmKeyEnv = fs.String("llm-key-env", "OPENAI_API_KEY", "LLM API key 环境变量名")
		keep      = fs.Bool("keep", false, "保留 bench Milvus 集合与工作目录")
		out       = fs.String("out", "", "报告 markdown 输出文件（缺省仅 stdout）")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ctx := context.Background()

	if *inspect != "" {
		return inspectCollection(ctx, *mvAddr, *inspect)
	}

	start := time.Now()
	if rc := must(os.MkdirAll(*workDir, 0o755)); rc != 0 {
		return rc
	}

	// ── 1. 语料采集与采样 ────────────────────────────────────────────────
	docs := collectCorpus(*kbDir)
	if len(docs) == 0 {
		return fatalf("知识库无 .md 文档: %s", *kbDir)
	}
	if *sample > 0 && len(docs) > *sample {
		docs = strideSample(docs, *sample)
	}
	log.Printf("语料: %d 文档（sample=%d）", len(docs), *sample)

	// 沙盘复制（Local 词料路扫沙盘——两路同语料）；内容留内存供向量路 Index。
	sandKB := filepath.Join(*workDir, "kb")
	if rc := must(os.RemoveAll(sandKB)); rc != 0 {
		return rc
	}
	contents := make(map[string]string, len(docs))
	for _, d := range docs {
		data, err := os.ReadFile(filepath.Join(*kbDir, filepath.FromSlash(d.rel)))
		if err != nil {
			log.Printf("跳过不可读 %s: %v", d.rel, err)
			continue
		}
		dst := filepath.Join(sandKB, filepath.FromSlash(d.rel))
		if rc := must(os.MkdirAll(filepath.Dir(dst), 0o755)); rc != 0 {
			return rc
		}
		if rc := must(os.WriteFile(dst, data, 0o644)); rc != 0 {
			return rc
		}
		contents[d.rel] = string(data)
	}
	log.Printf("沙盘就绪: %s（%d 文件）", sandKB, len(contents))

	// ── 2. 向量路：bench 集合全量索引（贴生产 Rescan 路径）────────────────
	emb := rag.NewOpenAIEmbedder(*embedURL, "bench", *embedMod, *embedDim)
	if _, err := emb.Embed(ctx, []string{"连通性探针"}); err != nil {
		return fatalf("embedding 端点不可用 %s: %v", *embedURL, err)
	}
	collection := fmt.Sprintf("ragbench_%s", strings.ReplaceAll(start.Format("0102_150405"), "_", ""))
	store, err := milvus.NewStore(ctx, milvus.Config{
		Address:    *mvAddr,
		Collection: collection,
	}, emb)
	if err != nil {
		return fatalf("Milvus 连接失败 %s: %v", *mvAddr, err)
	}
	defer func() {
		if cerr := store.Close(ctx); cerr != nil {
			log.Printf("Milvus 连接关闭失败 %s: %v", *mvAddr, cerr)
		}
		if !*keep {
			dropCollection(ctx, *mvAddr, collection)
		}
	}()

	idx := runIndex(ctx, store, contents, *conc, *skipIndex)
	log.Printf("索引完成: ok=%d fail=%d(413超长=%d) 耗时=%s", idx.ok, idx.fail, idx.tooLong, idx.dur.Round(time.Second))
	if idx.ok == 0 {
		return fatalf("向量路零文件索引成功（TEI 413/连接问题），对拍无法进行——先看 %s", *workDir)
	}

	// ── 3. 词料路 TF-IDF（含内存增量统计）────────────────────────────────
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	sparse, err := rag.NewLocal(sandKB)
	if err != nil {
		return fatalf("Local TF-IDF 构建失败: %v", err)
	}
	runtime.ReadMemStats(&after)
	localMemMB := float64(after.TotalAlloc-before.TotalAlloc) / 1024 / 1024
	log.Printf("TF-IDF 索引构建完成（分配增量 %.0f MB）", localMemMB)

	hybrid, herr := rag.NewHybrid(store, sparse)
	if herr != nil {
		return fatalf("混合检索构造失败: %v", herr)
	}
	methods := map[string]rag.KnowledgeService{"sparse": sparse, "dense": store, "hybrid": hybrid}

	// ── 4. 查询集构造（标题探针 + LLM 改写；均从向量路索引成功面采样）──────
	indexOK := make([]doc, 0, len(idx.okFiles))
	for _, d := range docs {
		if idx.okFiles[d.rel] {
			indexOK = append(indexOK, d)
		}
	}
	queries := buildTitleProbes(indexOK, *probeN)
	log.Printf("标题探针: %d 条", len(queries))

	var genFailN int
	var genErrSamples []string
	if *paraN > 0 && *llmURL != "" {
		pq, genFail, genErrs, err := loadOrGenParaphrases(*workDir, indexOK, *paraN, *llmURL, *llmMod, os.Getenv(*llmKeyEnv))
		if err != nil {
			log.Printf("改写族生成失败（跳过该族）: %v", err)
		} else {
			queries = append(queries, pq...)
			log.Printf("改写探针: %d 条（生成失败 %d）", len(pq), genFail)
			genFailN = genFail
			genErrSamples = genErrs
		}
	}

	// ── 5. 评测 ─────────────────────────────────────────────────────────
	// file→组 映射（组级命中判定：召回同组任一案例=等价命中）
	fileGroup := make(map[string]string, len(docs))
	for _, d := range docs {
		fileGroup[d.rel] = d.group
	}
	report := evaluate(ctx, methods, queries, *topK, idx, localMemMB, start, len(docs), len(contents), fileGroup, *workDir, genFailN, genErrSamples)

	fmt.Println(report)
	if *out != "" {
		if rc := must(os.WriteFile(*out, []byte(report), 0o644)); rc != 0 {
			return rc
		}
		log.Printf("报告已写 %s", *out)
	}
	if !*keep {
		_ = os.RemoveAll(sandKB)
	}
	return 0
}

// must 出错即返回退出码 1（不终结进程——可导入包不能自行 os.Exit，退出决策归
// 调用方）。
func must(err error) int {
	if err != nil {
		return fatalf("fatal: %v", err)
	}
	return 0
}

// fatalf 打印错误并返回退出码 1。
//
// 为什么不 os.Exit：可导入包不能自行终结进程——族门面（internal/tooling）还要
// 收尾（如释放资源、汇总退出码），退出决策归调用方。输出与原 log.Fatalf 逐字
// 一致（同为 log 输出到 stderr，同样带时间前缀）。
func fatalf(format string, args ...any) int {
	log.Printf(format, args...)
	return 1
}

// doc 语料文档（rel 为 slash 相对路径，与生产 Metadata["file"] 同形）。
type doc struct {
	rel   string
	title string
	group string // 用户输入文本（标题冒号后）；同输入多案例共享组——flywheel 归档不去重
}

// groupFromTitle 「案例 0908-2apd：对主机做一次安全审计」→「对主机做一次安全审计」。
// 同输入多案例在归档语料是常态（同句反复诊断各归档一份），doc 级命中判定会把
// 兄弟案例误判为 miss——评测以组为单位（召回同组任一案例=等价命中）。
func groupFromTitle(title string) string {
	parts := strings.SplitN(title, "：", 2)
	if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		return strings.TrimSpace(parts[1])
	}
	return title
}

// collectCorpus 遍历知识库收集 .md 文档（rel 排序保证确定性）。
func collectCorpus(root string) []doc {
	var docs []doc
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		t := fileTitle(path, rel)
		docs = append(docs, doc{rel: rel, title: t, group: groupFromTitle(t)})
		return nil
	})
	sort.Slice(docs, func(i, j int) bool { return docs[i].rel < docs[j].rel })
	return docs
}

// fileTitle 提取文档标题：首个 "# " 行 > 首个非空行 > 文件名（截 120 rune）。
func fileTitle(path, rel string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return strings.TrimSuffix(filepath.Base(rel), ".md")
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		t := strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(t, "# "); ok {
			return truncate(strings.TrimSpace(after), 120)
		}
	}
	return truncate(strings.TrimSuffix(filepath.Base(rel), ".md"), 120)
}

// truncate 按 rune 截断（不加省略号）。
//
// 口径单源是 `oagentkit/textx/textutil.TruncRunes`（批次三百八十九）：本仓原先自写
// 一份（`r[:n]`），语义一致但 n<0 会 panic ⇒ 同一语义的副本交给上游。
func truncate(s string, n int) string {
	out, _ := textutil.TruncRunes(s, n)
	return out
}

// strideSample 确定性等距采样（保序）。
func strideSample(docs []doc, n int) []doc {
	step := len(docs) / n
	if step < 1 {
		return docs
	}
	out := make([]doc, 0, n)
	for i := range n {
		out = append(out, docs[i*step])
	}
	return out
}

// idxStats 索引阶段统计（成本量化：全量开闸的耗时/失败面/超长风险面）。
type idxStats struct {
	ok, fail   int
	tooLong    int // TEI 413（>512 token 拒绝）计数的文件（实证口径）
	dur        time.Duration
	okFiles    map[string]bool
	longLine   int // 含 >512 rune 行的文件数（超长风险上界：该行必使所在块超 512 rune≈token）
	errSamples []string
	perFileSum time.Duration
	flushDur   time.Duration // 批末统一 Flush 单列（收益量化：原 per-file Flush 全进 perFileSum）
}

// runIndex 逐文件 IndexQuiet + 批末统一 Flush（v0.14.3 起照抄生产 rescanMilvusIndex：
// per-file Flush ~20s/文件是主导成本，批量收尾后单列计时以量化收益）。
func runIndex(ctx context.Context, store *milvus.Store, contents map[string]string, conc int, skip bool) *idxStats {
	st := &idxStats{okFiles: map[string]bool{}}
	if skip {
		for rel := range contents {
			st.okFiles[rel] = true
			st.ok++
		}
		return st
	}
	t0 := time.Now()
	rels := make([]string, 0, len(contents))
	for rel := range contents {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	// 扇出骨架走 oekit/concurrency/fanout（家族库深采第五波）：固定 conc 个
	// worker、逐项 panic 收编——裸 goroutine 的 panic 会打死整个基准进程。
	var mu sync.Mutex
	_, _ = fanout.Map(ctx, rels, conc, func(_ context.Context, rel string) (struct{}, error) {
		ft0 := time.Now()
		// 指数退避重试（口径单源 = oekit/concurrency/retry，批次四百七十九收编：
		// 旧手搓 1s/2s 退避+sleep 不感知 ctx 取消；Retryable 只对频控错误重试）。
		err := ekitretry.Do(ctx, ekitretry.Config{
			Attempts:    3,
			Delay:       time.Second,
			Exponential: true,
			Retryable:   func(err error) bool { return strings.Contains(err.Error(), "rate limit") },
		}, func(int) error {
			return store.IndexQuiet(ctx, rel, contents[rel])
		})
		ft := time.Since(ft0)
		mu.Lock()
		defer mu.Unlock()
		st.perFileSum += ft
		if err != nil {
			st.fail++
			if strings.Contains(err.Error(), "413") || strings.Contains(err.Error(), "512 tokens") {
				st.tooLong++
			}
			if len(st.errSamples) < 10 {
				st.errSamples = append(st.errSamples, fmt.Sprintf("%s: %v", rel, err))
			}
			return struct{}{}, nil
		}
		st.ok++
		st.okFiles[rel] = true
		for ln := range strings.SplitSeq(contents[rel], "\n") {
			if len([]rune(ln)) > 512 {
				st.longLine++
				break
			}
		}
		return struct{}{}, nil
	}, fanout.WithOnItemError(func(i int, err error) {
		mu.Lock()
		st.fail++
		if len(st.errSamples) < 10 {
			st.errSamples = append(st.errSamples, fmt.Sprintf("%s: %v", rels[i], err))
		}
		mu.Unlock()
		log.Printf("索引子任务 panic（已收编）: file=%s err=%v", rels[i], err)
	}))
	ft0 := time.Now()
	if ferr := store.Flush(ctx); ferr != nil {
		log.Printf("批末 flush 失败（检索面仍可测 growing segments）: %v", ferr)
	}
	st.flushDur = time.Since(ft0)
	st.dur = time.Since(t0)
	return st
}

// buildTitleProbes 标题探针族：query=用户输入文本（组键），target=组（词面上界——
// 查询文本即文档原文，考「内容在不在库里」而非「检索聪不聪明」）。
func buildTitleProbes(docs []doc, n int) []qcase {
	sampled := docs
	if len(docs) > n {
		sampled = strideSample(docs, n)
	}
	out := make([]qcase, 0, len(sampled))
	for _, d := range sampled {
		out = append(out, qcase{Family: "title", Query: d.group, Target: d.group})
	}
	return out
}

// qcase 评测用例（target=知识组：用户输入文本）。json tag 必备：改写族缓存走
// JSON 往返，无 tag 序列化出空壳对象——复载后整族评测退化成空查询（首跑实弹在案）。
type qcase struct {
	Family string `json:"family"`
	Query  string `json:"query"`
	Target string `json:"target"`
}

// loadOrGenParaphrases 改写族：缓存文件存在则加载，否则 LLM 生成并落盘。
// 返回失败数与错误样本（生成成功率本身是报告的一部分）。
func loadOrGenParaphrases(work string, docs []doc, n int, llmURL, model, key string) (qs []qcase, genFail int, genErrSamples []string, err error) {
	cache := filepath.Join(work, "paraphrases.json")
	if data, rerr := os.ReadFile(cache); rerr == nil {
		var cached []qcase
		if json.Unmarshal(data, &cached) == nil && len(cached) > 0 {
			return cached, 0, nil, nil
		}
	}
	sampled := docs
	if len(docs) > n {
		sampled = strideSample(docs, n)
	}
	type job struct {
		d    doc
		text string
	}
	jobs := make([]job, len(sampled))
	for i, d := range sampled {
		data, rerr := os.ReadFile(filepath.Join(work, "kb", filepath.FromSlash(d.rel)))
		if rerr != nil {
			continue
		}
		jobs[i] = job{d: d, text: truncate(strings.TrimSpace(string(data)), 400)}
	}

	valid := make([]job, 0, len(jobs))
	for _, j := range jobs {
		if j.text != "" {
			valid = append(valid, j)
		}
	}

	out := make([]qcase, 0, len(valid))
	var mu sync.Mutex
	// 扇出骨架走 oekit/concurrency/fanout（家族库深采第五波）：固定 2 worker、
	// 逐项 panic 收编并计入失败样本。
	_, _ = fanout.Map(context.Background(), valid, 2, func(_ context.Context, j job) (struct{}, error) {
		q, gerr := genOneParaphrase(j.d.group, j.text, llmURL, model, key)
		if gerr != nil || q == "" {
			mu.Lock()
			genFail++
			if len(genErrSamples) < 5 {
				genErrSamples = append(genErrSamples, fmt.Sprintf("%s: %v", j.d.rel, gerr))
			}
			mu.Unlock()
			return struct{}{}, nil
		}
		mu.Lock()
		out = append(out, qcase{Family: "paraphrase", Query: q, Target: j.d.group})
		mu.Unlock()
		return struct{}{}, nil
	}, fanout.WithOnItemError(func(i int, err error) {
		mu.Lock()
		genFail++
		if len(genErrSamples) < 5 {
			genErrSamples = append(genErrSamples, fmt.Sprintf("%s: %v", valid[i].d.rel, err))
		}
		mu.Unlock()
	}))
	if len(out) == 0 {
		return nil, genFail, genErrSamples, ekiterrors.Newf("LLM 改写零产出（失败 %d，样本 %v）", genFail, genErrSamples)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	data, _ := json.MarshalIndent(out, "", "  ")
	_ = os.WriteFile(cache, data, 0o644)
	return out, genFail, genErrSamples, nil
}

// genOneParaphrase 单文档改写：口语化报障问句，禁止照抄标题措辞。
func genOneParaphrase(userInput, head, llmURL, model, key string) (string, error) {
	prompt := fmt.Sprintf(
		"下面是一份运维故障案例的用户提问和案例开头：\n用户提问：%s\n案例开头：%s\n\n"+
			"请站在报障运维人员的角度，写一句口语化的中文提问（15~40字，描述症状而非方案），"+
			"该问题的答案就藏在这份案例里。要求：不得照抄用户提问原文措辞，换用同义说法。"+
			"只输出问句本身，不要任何解释、引号或其他文字。", userInput, head)

	body, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
		// deepseek-v4.1-flash 是推理模型：reasoning token 计入 max_tokens，预算
		// 不足时 content 为空（首跑 1024 档 68/100 空产出实弹）——给足余量。
		"max_tokens": 2048,
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimSuffix(llmURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	cl := &http.Client{Timeout: 180 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	var cr struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &cr); err != nil {
		return "", ekiterrors.Wrapf(err, "解析 %d", resp.StatusCode)
	}
	if len(cr.Choices) == 0 {
		return "", ekiterrors.Newf("空补全 %d: %s", resp.StatusCode, truncate(string(data), 200))
	}
	q := strings.TrimSpace(cr.Choices[0].Message.Content)
	q = strings.Trim(q, "\"「」' \n\t")
	r := []rune(q)
	if len(r) < 6 || len(r) > 120 {
		return "", ekiterrors.Newf("长度不合: %q", q)
	}
	return q, nil
}

// agg 单方法×单查询族聚合。
//
// 指标口径不在这里算：hit@1/hit@k/MRR/nDCG 由 agent-memory 的 evaluation 包
// 逐用例算出（口径单源，见 scoreGroup），本结构只做**聚合**（计数与宏平均）。
type agg struct {
	n       int
	h1      int
	hk      int
	rrSum   float64
	ndcgSum float64
	lat     []float64 // ms
}

// scoreGroup 组级命中的逐用例判分。
//
// 判分数学**不落在本包**：记忆内核的判分包（evaluation）只经 internal/memstore
// 进入（架构门禁 agent-memory-single-entry 强制），故本包调 memstore 暴露的
// 宿主形状判分面（memstore.ScoreGroup）——本仓不再自己算一遍 hit/MRR：
// 手写一份的口径迟早与别处漂移，而漂了之后的数字仍然「看起来正常」。
//
// 相关集合 = 目标知识组；返回序列 = 各返回块所属知识组（组级命中：同输入多案例
// 是归档语料常态，doc 级判定会误伤）。
func scoreGroup(q qcase, groups []string, k int) (hit1, hitK bool, mrr, ndcg float64, rank int) {
	return memstore.ScoreGroup(q.Target, groups, k)
}

// qualityHeader 检索质量表头。
//
// hit@k 的 k **跟随实际 topK**：写死「hit@5」会在 -topk 改成别的值时让报告说谎
// （指标其实是「前 k 内命中」，标签却恒称 5）。
func qualityHeader(k int) string {
	return fmt.Sprintf("| 查询族 | 方法 | n | hit@1 | hit@%d | MRR | nDCG@%d | p50 ms | p95 ms |\n|---|---|---|---|---|---|---|---|---|",
		k, k)
}

// evaluate 全量评测并产出 markdown 报告（组级命中：fileGroup 把返回文件映射到
// 知识组，召回同组任一案例=命中——同输入多案例是归档语料常态，doc 级判定误伤）。
func evaluate(ctx context.Context, methods map[string]rag.KnowledgeService, queries []qcase, topK int,
	idx *idxStats, localMemMB float64, start time.Time, corpusN, sandboxN int,
	fileGroup map[string]string, workDir string, genFailN int, genErrSamples []string) string {

	type key struct {
		method, family string
	}
	aggs := map[key]*agg{}
	details := make([]map[string]any, 0, len(queries)*len(methods))

	names := make([]string, 0, len(methods))
	for m := range methods {
		names = append(names, m)
	}
	sort.Strings(names)

	for _, m := range names {
		for _, q := range queries {
			t0 := time.Now()
			chunks, err := methods[m].Retrieve(ctx, q.Query, topK, nil)
			ms := float64(time.Since(t0).Microseconds()) / 1000
			k := key{m, q.Family}
			a, ok := aggs[k]
			if !ok {
				a = &agg{}
				aggs[k] = a
			}
			if err != nil {
				details = append(details, map[string]any{"method": m, "family": q.Family, "query": q.Query, "target": q.Target, "error": err.Error()})
				a.n++
				a.lat = append(a.lat, ms)
				continue
			}
			a.n++
			a.lat = append(a.lat, ms)
			// 组级命中判分（口径单源在 agent-memory/evaluation）：相关集合=目标组，
			// 返回序列=各返回块所属组。
			groups := make([]string, 0, len(chunks))
			files := make([]string, 0, len(chunks))
			for _, c := range chunks {
				files = append(files, c.Metadata["file"])
				groups = append(groups, fileGroup[c.Metadata["file"]])
			}
			hit1, hitK, mrr, ndcg, rank := scoreGroup(q, groups, topK)
			if hit1 {
				a.h1++
			}
			if hitK {
				a.hk++
			}
			a.rrSum += mrr
			a.ndcgSum += ndcg
			details = append(details, map[string]any{
				"method": m, "family": q.Family, "query": q.Query, "target": q.Target,
				"rank": rank, "returned": files, "ms": ms,
			})
		}
	}

	// 明细 JSON（深挖用）
	dj, _ := json.MarshalIndent(details, "", " ")
	_ = os.WriteFile(filepath.Join(workDir, "details.json"), dj, 0o644)

	var b strings.Builder
	fmt.Fprintf(&b, "# RAG 检索对拍报告（%s）\n\n", start.Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "## 语料与索引成本\n\n")
	fmt.Fprintf(&b, "| 项 | 值 |\n|---|---|\n")
	fmt.Fprintf(&b, "| 语料 | %d 文档（沙盘 %d，向量路索引成功 %d / 失败 %d） |\n", corpusN, sandboxN, idx.ok, idx.fail)
	fmt.Fprintf(&b, "| TEI 413 超长拒绝文件 | %d（占比 %.1f%%） |\n", idx.tooLong, pct(idx.tooLong, idx.ok+idx.fail))
	fmt.Fprintf(&b, "| 向量路索引耗时 | %s（逐文件写均值 %d ms/文件；批末统一 Flush %s）|\n",
		idx.dur.Round(time.Millisecond), idx.perFileSum.Milliseconds()/max64(1, int64(idx.ok+idx.fail)), idx.flushDur.Round(time.Millisecond))
	fmt.Fprintf(&b, "| 含 >512 rune 行的索引成功文件 | %d（超长块风险上界 %.1f%%） |\n", idx.longLine, pct(idx.longLine, idx.ok))
	fmt.Fprintf(&b, "| TF-IDF 构建内存增量 | %.0f MB |\n", localMemMB)
	groups := make(map[string]int, len(fileGroup))
	for _, g := range fileGroup {
		groups[g]++
	}
	maxGroup := 0
	for _, n := range groups {
		if n > maxGroup {
			maxGroup = n
		}
	}
	fmt.Fprintf(&b, "| 知识组（按用户输入去重） | %d 组（最大组 %d 份案例）——同输入多归档是语料常态，评测按组判定 |\n", len(groups), maxGroup)
	if genFailN > 0 || len(genErrSamples) > 0 {
		fmt.Fprintf(&b, "| 改写生成失败样本 | %v |\n", genErrSamples)
	}
	fmt.Fprintf(&b, "| 索引错误样本（前 10） | %s |\n\n", strings.Join(idx.errSamples, "；"))

	fmt.Fprintf(&b, "## 检索质量（topK=%d，组级命中=返回块所属知识组==目标组）\n\n", topK)
	b.WriteString(qualityHeader(topK))
	families := []string{"title", "paraphrase"}
	for _, fam := range families {
		for _, m := range names {
			a, ok := aggs[key{m, fam}]
			if !ok || a.n == 0 {
				continue
			}
			sort.Float64s(a.lat)
			p50 := a.lat[len(a.lat)/2]
			p95 := a.lat[int(float64(len(a.lat))*0.95)]
			fmt.Fprintf(&b, "| %s | %s | %d | %d（%.1f%%） | %d（%.1f%%） | %.3f | %.3f | %.0f | %.0f |\n",
				fam, m, a.n, a.h1, pct(a.h1, a.n), a.hk, pct(a.hk, a.n),
				a.rrSum/float64(a.n), a.ndcgSum/float64(a.n), p50, p95)
		}
	}

	fmt.Fprintf(&b, "\n## 结论要点\n\n")
	hs := aggs[key{"sparse", "paraphrase"}]
	hd := aggs[key{"dense", "paraphrase"}]
	hh := aggs[key{"hybrid", "paraphrase"}]
	if hs != nil && hd != nil && hs.n > 0 {
		// k 跟随实际 topK：写死 hit@5 会在 -topk 改了值时让结论行说谎。
		fmt.Fprintf(&b, "- 改写族 hit@%d：sparse=%.1f%% dense=%.1f%%", topK,
			pct(hs.hk, hs.n), pct(hd.hk, hd.n))
		if hh != nil && hh.n > 0 {
			fmt.Fprintf(&b, " hybrid=%.1f%%", pct(hh.hk, hh.n))
		}
		b.WriteString("\n")
	}
	if idx.fail > 0 {
		fmt.Fprintf(&b, "- **开闸前置修复项**：%d 个文件因 TEI 512-token 上限被 413 拒绝（chunker 块上限 4000 rune ≫ TEI max_input_length=512 且 auto_truncate=false）——开 milvus 前须 TEI 开 auto_truncate 或 chunker 收敛块长。\n", idx.tooLong)
	}
	return b.String()
}

func pct(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) * 100 / float64(d)
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// inspectCollection 只读打印集合行数（生产现状盘点），返回进程退出码。
func inspectCollection(ctx context.Context, addr, coll string) int {
	c, err := client.NewClient(ctx, client.Config{Address: addr})
	if err != nil {
		return fatalf("milvus 连接失败: %v", err)
	}
	defer c.Close()
	has, err := c.HasCollection(ctx, coll)
	if err != nil {
		return fatalf("检查集合失败: %v", err)
	}
	if !has {
		fmt.Printf("collection %s 不存在\n", coll)
		return 0
	}
	stats, err := c.GetCollectionStatistics(ctx, coll)
	if err != nil {
		return fatalf("取统计失败: %v", err)
	}
	keys := make([]string, 0, len(stats))
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("%s=%s\n", k, stats[k])
	}
	return 0
}

// dropCollection 清理 bench 集合。
func dropCollection(ctx context.Context, addr, coll string) {
	c, err := client.NewClient(ctx, client.Config{Address: addr})
	if err != nil {
		log.Printf("清理失败（连接）: %v", err)
		return
	}
	defer c.Close()
	has, err := c.HasCollection(ctx, coll)
	if err == nil && has {
		if err := c.DropCollection(ctx, coll); err != nil {
			log.Printf("清理集合 %s 失败: %v", coll, err)
		} else {
			log.Printf("bench 集合 %s 已清理", coll)
		}
	}
}
