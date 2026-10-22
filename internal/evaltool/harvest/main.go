// Package harvest 是 bq-golden-harvest 生产路由日志收割工具的可导入实现（批次一百九十四，
// 路线图 R3 开工件）：从 bq_event 的 intent_routed 台账收割路由样本 → 评测案例集五列
// TSV（id/entry/host/input/hint），经管理面「设置→评测」导入建集即可跑路由判分。
//
// **收割≠golden（人工确认制，与 nl-draft 同哲学）**：hint=观测到的实际 target（生产
// 分诊结论），不是真值——收割产物是「待人工确认的候选集」：人工逐条核对 hint 是否为
// 期望路由（顺手修正错分样本=错分即 golden 用例），确认后导入。默认剔除非标准分诊
// （clarify 反问/自主面调整/调度员重发布），-include-autonomy 放开。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/evaltool 族门面分发（bianque eval harvest …）。
package harvest

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// harvestedCase 收割样本（TSV 行源）。
type harvestedCase struct {
	ID     string
	Entry  string
	Host   string
	Input  string
	Target string // 观测 target（候选 hint，非真值）
	Source string // 决策来源（keyword|llm|pinned...人工复核参考）
}

// routedPayload intent_routed 事件载荷判读面（宽容解码：缺键=零值）。
type routedPayload struct {
	Target   string `json:"target"`
	Source   string `json:"source"`
	Priority string `json:"priority"`
	Action   string `json:"action,omitempty"`
	Autonomy string `json:"autonomy,omitempty"`
}

// filterPayload 收割过滤（纯函数，单测钉语义）：clarify 反问/自主面调整/调度员重发布
// 不是标准分诊，默认剔除；target 空（self 语义保留——self 也是路由结论）照收。
func filterPayload(p routedPayload, includeAutonomy bool) (keep bool, reason string) {
	if p.Source == "supervisor" {
		return false, "调度员重发布"
	}
	if p.Action == "clarify" {
		return false, "clarify 反问"
	}
	if p.Autonomy != "" && !includeAutonomy {
		return false, "自主面调整:" + p.Autonomy
	}
	if p.Target == "" {
		return false, "无 target"
	}
	return true, ""
}

type evRow struct {
	SessionID string
	Payload   string
}

type sessRow struct {
	SessionID string
	Entry     string
	Host      string
	Creator   string
}

type inputRow struct {
	SessionID string
	Content   string
}

// Main 是命令行入口：解析参数并执行收割，返回进程退出码（0=成功，1=失败）。
//
// 参数面用独立 FlagSet 而非全局 flag——族门面把多个工具塞进同一个二进制，全局
// flag 集会让同名 flag 互相覆盖（flag redefined panic），且各工具的 flag 语义
// 互不相干。
func Main(args []string) int {
	fs := flag.NewFlagSet("harvest", flag.ExitOnError)
	env := fs.String("env", "local", "运行环境（读取 etc/config-<env>.yaml 取库连接）")
	days := fs.Int("days", 30, "收割回溯窗口（天）")
	limit := fs.Int("limit", 200, "收割上限（条）")
	includeAutonomy := fs.Bool("include-autonomy", false, "包含自主面调整样本（memory_hint/clarify_auto 非标准分诊）")
	source := fs.String("source", "", "按决策来源过滤（keyword|llm|decision|pinned|...；空=全部）")
	target := fs.String("target", "", "按观测 target 过滤（空=全部）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := conf.LoadFrom(*env)
	if err != nil {
		return fatal("配置加载失败: %v", err)
	}
	db, err := repo.Open(cfg)
	if err != nil {
		return fatal("打开数据库失败: %v", err)
	}
	since := time.Now().AddDate(0, 0, -*days)

	var evs []evRow
	if err := db.WithContext(context.Background()).Table("bq_event").
		Where("type = ? AND created_at >= ?", "intent_routed", since).
		Order("id ASC").Limit(*limit * 3). // 预过滤冗余量：过滤/去重后截到 limit
		Select("session_id, payload").Scan(&evs).Error; err != nil {
		return fatal("读事件失败: %v", err)
	}

	sessByID := map[string]sessRow{}
	inputBySess := map[string]string{}
	seenInput := map[string]bool{}

	var out []harvestedCase
	for _, ev := range evs {
		if len(out) >= *limit {
			break
		}
		var p routedPayload
		if json.Unmarshal([]byte(ev.Payload), &p) != nil {
			continue
		}
		if *source != "" && p.Source != *source {
			continue
		}
		if *target != "" && p.Target != *target {
			continue
		}
		keep, _ := filterPayload(p, *includeAutonomy)
		if !keep {
			continue
		}
		sess, ok := sessByID[ev.SessionID]
		if !ok {
			var rows []sessRow
			if qerr := db.WithContext(context.Background()).Table("bq_session").
				Where("session_id = ?", ev.SessionID).
				Select("session_id, entry, host, creator").Scan(&rows).Error; qerr != nil || len(rows) == 0 {
				continue
			}
			sess = rows[0]
			sessByID[ev.SessionID] = sess
		}
		input, ok := inputBySess[ev.SessionID]
		if !ok {
			var rows []inputRow
			// 不按 status 过滤：首轮输入在会话跑完即结算 consumed——收割的是历史，
			// 取该会话最早一条注入原文即可。
			if qerr := db.WithContext(context.Background()).Table("bq_session_input").
				Where("session_id = ?", ev.SessionID).
				Order("id ASC").Limit(1).Select("content").Scan(&rows).Error; qerr == nil && len(rows) > 0 {
				input = rows[0].Content
			}
			inputBySess[ev.SessionID] = input
		}
		input = strings.TrimSpace(input)
		if input == "" || seenInput[input] {
			continue // 首条注入原文缺失/重复输入去重——golden 案例一题一例
		}
		seenInput[input] = true
		out = append(out, harvestedCase{
			ID:    fmt.Sprintf("hv-%s", strings.TrimPrefix(ev.SessionID, "sess-")),
			Entry: orDefault(sess.Entry, "incident"), Host: sess.Host,
			Input: input, Target: p.Target, Source: p.Source,
		})
	}

	w := os.Stdout
	fmt.Fprintln(w, "id\tentry\thost\tinput\thint")
	for _, c := range out {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.ID, tsv(c.Entry), tsv(c.Host), tsv(c.Input), tsv(c.Target))
	}
	fmt.Fprintf(os.Stderr, "收割 %d 条候选（窗口 %d 天；hint=观测 target 非真值，人工逐条确认后经「设置→评测」导入；剔除面：clarify 反问/自主面调整/调度员重发布%t）\n",
		len(out), *days, *includeAutonomy)
	return 0
}

func tsv(s string) string {
	return strings.NewReplacer("\t", " ", "\n", " ", "\r", "").Replace(s)
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// fatal 打印错误并返回退出码 1。
//
// 为什么不 os.Exit：可导入包不能自行终结进程——族门面（internal/evaltool）还要
// 收尾（释放资源、汇总退出码），退出决策归调用方。
func fatal(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	return 1
}
