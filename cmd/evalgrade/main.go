// 金标准评测路由自动判分（原 scripts/eval-golden/grade.py 的 Go 化）：
// summary.csv + data-eval/bianque.db → 路由命中表。
// 结论/证据两维仍需人工（score.md），本工具只填「路由」维度供基线参考。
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
	"fmt"
	"os"
	"strings"

	_ "github.com/glebarez/sqlite"

	"git.enjoye.top/enjoydream/bianque/internal/service"
)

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

	fmt.Printf("%s %s %s\n", pad("工单", 18), pad("终态", 10), "环节专家")
	fmt.Println(strings.Repeat("-", 90))
	hit, total := 0, 0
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
		fmt.Printf("%s %s %s%s\n", pad(r.id, 18), pad(r.status, 10), joined, mark)
	}
	fmt.Println(strings.Repeat("-", 90))
	if total > 0 {
		fmt.Printf("路由命中: %d/%d\n", hit, total)
	}
}
