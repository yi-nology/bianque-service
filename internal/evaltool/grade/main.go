// Package grade 是 evalgrade 金标准评测路由自动判分工具的可导入实现（原
// scripts/eval-golden/grade.py 的 Go 化）：
// summary.csv + data-eval/bianque.db → 路由命中表 + 报告结构表。
// 结论/证据两维仍需人工（score.md），本工具填「路由」与「结构」两维供基线参考。
//
// 结构维（批次二百九十六，差距审计 P1-6 报告面结构断言）：终报 JSON 可解析 +
// agent_name/conclusion/summary 非空 + confidence=high 必带 evidence（高置信无证据
// 引用=报告面最常见的虚构形态）。旧会话无 final_report_json 记 n/a 不计分。
//
// 用法：go run ./cmd/evalgolden -grade <summary.csv> <sqlite>   —— 或独立：
//
//	go run ./cmd/evalgrade <summary.csv> <sqlite> <cases.tsv>
//
// （cases.tsv 为历史签名兼容参数，内容不参与判分。）
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/evaltool 族门面分发（bianque eval grade …）。
package grade

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	_ "github.com/glebarez/sqlite"

	"git.enjoye.top/enjoydream/bianque/internal/service/eval"
)

// gradeStructure 报告结构断言（纯函数，main_test 覆盖）：返回 (通过, 未通过原因)。
// jsonRaw 空=旧会话无机器面存档，返回 (false, "n/a") 由调用方单列不计分。
func gradeStructure(jsonRaw string) (bool, string) {
	if strings.TrimSpace(jsonRaw) == "" {
		return false, "n/a"
	}
	var rep struct {
		AgentName  string            `json:"agent_name"`
		Conclusion string            `json:"conclusion"`
		Summary    string            `json:"summary"`
		Confidence string            `json:"confidence"`
		Evidence   []json.RawMessage `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(jsonRaw), &rep); err != nil {
		return false, "JSON 解析失败"
	}
	if strings.TrimSpace(rep.AgentName) == "" {
		return false, "agent_name 空"
	}
	if strings.TrimSpace(rep.Conclusion) == "" {
		return false, "conclusion 空"
	}
	if strings.TrimSpace(rep.Summary) == "" {
		return false, "summary 空"
	}
	if rep.Confidence == "high" && len(rep.Evidence) == 0 {
		return false, "high 置信无 evidence"
	}
	return true, ""
}

// pad 按字符（rune）左对齐补空格——与列宽语义对齐（CJK 列头不塌）。
func pad(s string, w int) string {
	n := len([]rune(s))
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

// fatal 打印错误并返回退出码 2。
//
// 为什么不 os.Exit：可导入包不能自行终结进程——族门面（internal/evaltool）还要
// 收尾（汇总退出码），退出决策归调用方。退出码语义沿用原 CLI：错误一律 2
// （原 fatal 是 os.Exit(2)），错误文案与前缀逐字未动。
func fatal(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, "evalgrade: "+format+"\n", a...)
	return 2
}

// Main 是命令行入口：解析参数并执行，返回进程退出码（0=成功，2=失败）。
//
// 参数面用独立 FlagSet 而非全局 flag——族门面把多个工具塞进同一二进制，全局
// flag 集会让同名 flag 互相覆盖（flag redefined panic），且各工具的 flag 语义
// 互不相干。FlagSet 每次调用新建（进程内多次调用不炸）。
//
// 本工具无旗标面（CLI 契约是位置参数），FlagSet 只用于把「旗标」与「位置参数」
// 分流，且刻意保留原 CLI 的参数解释：
//   - ContinueOnError + 丢弃旗标包自带的 usage/错误输出——原 CLI 的 stderr 只有
//     本工具自己的错误文案，旗标包的 "Usage of ..." 不能混进来；
//   - 解析失败（--help/未知旗标）不改变语义：原 CLI 把任何 argv 当位置参数处理
//     （--help 落「读 summary」错误路径），故解析失败回落到原参数序列；
//   - 位置参数取自 fs.Args()；唯首个 "--" 单列——旗标包把它当终止符吞掉，而
//     原 CLI 把它当文件名（落「读 summary: open --」错误路径），语义不能变。
func Main(args []string) int {
	fs := flag.NewFlagSet("grade", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pos := args
	if len(args) > 0 && args[0] != "--" {
		if err := fs.Parse(args); err == nil {
			pos = fs.Args()
		}
	}
	if len(pos) < 2 {
		return fatal("用法: evalgrade <summary.csv> <sqlite> [cases.tsv]")
	}
	summaryPath, dbPath := pos[0], pos[1]

	raw, err := os.ReadFile(summaryPath)
	if err != nil {
		return fatal("读 summary: %v", err)
	}
	records, err := csv.NewReader(strings.NewReader(string(raw))).ReadAll()
	if err != nil {
		return fatal("summary.csv 解析: %v", err)
	}
	header := map[string]int{}
	if len(records) > 0 {
		for i, h := range records[0] {
			header[h] = i
		}
	}
	type row struct {
		id        string
		status    string
		sessionID string
	}
	var rows []row
	for _, r := range records[1:] {
		if len(r) == 0 || r[0] == "id" {
			continue
		}
		get := func(k string) string {
			if i, ok := header[k]; ok && i < len(r) {
				return r[i]
			}
			return ""
		}
		rows = append(rows, row{id: r[0], status: get("status"), sessionID: get("session_id")})
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fatal("开 sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	fmt.Printf("%s %s %s %s\n", pad("工单", 18), pad("终态", 10), pad("结构", 22), "环节专家")
	fmt.Println(strings.Repeat("-", 110))
	hit, total := 0, 0
	structOK, structTotal := 0, 0
	for _, r := range rows {
		var slugs []string
		q := "SELECT DISTINCT agent_slug FROM bq_case_step WHERE session_id=? AND agent_slug<>''"
		if res, err := db.Query(q, r.sessionID); err == nil {
			for res.Next() {
				var s string
				if res.Scan(&s) == nil {
					slugs = append(slugs, s)
				}
			}
			_ = res.Close()
		}
		// 结构维（批次二百九十六）：终报机器面断言。
		structCol := "—"
		var reportJSON string
		if err := db.QueryRow("SELECT COALESCE(final_report_json,'') FROM bq_session WHERE session_id=?", r.sessionID).Scan(&reportJSON); err == nil {
			if ok, why := gradeStructure(reportJSON); why != "n/a" {
				structTotal++
				if ok {
					structOK++
					structCol = "✓"
				} else {
					structCol = "✗(" + why + ")"
				}
			}
		}
		mark := ""
		if exp, ok := eval.GoldenExpectRoutes[r.id]; ok {
			total++
			hitOK := false
			for _, e := range exp {
				for _, s := range slugs {
					if s == e {
						hitOK = true
					}
				}
			}
			if hitOK {
				hit++
				mark = " ✓"
			} else {
				mark = " ✗(期望 " + strings.Join(exp, "/") + ")"
			}
		}
		joined := strings.Join(slugs, ",")
		if joined == "" {
			joined = "(零环节)"
		}
		fmt.Printf("%s %s %s %s%s\n", pad(r.id, 18), pad(r.status, 10), pad(structCol, 22), joined, mark)
	}
	fmt.Println(strings.Repeat("-", 110))
	if total > 0 {
		fmt.Printf("路由命中: %d/%d\n", hit, total)
	}
	if structTotal > 0 {
		fmt.Printf("报告结构: %d/%d（关键字段非空+高置信必带证据；旧会话无机器面不计）\n", structOK, structTotal)
	}
	return 0
}
