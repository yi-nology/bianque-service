// 金标准评测路由自动判分（原 scripts/eval-golden/grade.py 的 Go 化）：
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
package main

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	_ "github.com/glebarez/sqlite"

	"git.enjoye.top/enjoydream/bianque/internal/service"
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

func fatal(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "evalgrade: "+format+"\n", a...)
	os.Exit(2)
}

func main() {
	if len(os.Args) < 3 {
		fatal("用法: evalgrade <summary.csv> <sqlite> [cases.tsv]")
	}
	summaryPath, dbPath := os.Args[1], os.Args[2]

	raw, err := os.ReadFile(summaryPath)
	if err != nil {
		fatal("读 summary: %v", err)
	}
	records, err := csv.NewReader(strings.NewReader(string(raw))).ReadAll()
	if err != nil {
		fatal("summary.csv 解析: %v", err)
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
		fatal("开 sqlite: %v", err)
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
		if exp, ok := service.GoldenExpectRoutes[r.id]; ok {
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
}
