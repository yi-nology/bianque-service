package markettool

// list.go 本地面速览（易用性批次三）：「这台机器装了啥」不必跑 outdated 全量比对
// ——一行一包，名称/来源/版本/启停/专家数/血缘/漂移一眼齐。两面与 outdated 同口径：
//
//	--api  读插件登记面（bq_plugin）：禁用态、目录缺失漂移、迷你包血缘+staleness 全在；
//	--dest 扫落盘目录：pack.yaml 现读版本 + provenance 血缘；无登记面→启停态不适用。
//
// 目标解析与 install 同缺省链（--api/--dest 皆缺省自动探测本机实例）。--json 给
// 脚本与智能体消费（schema 版本随 discover.go jsonSchema 钉住）。

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
)

// listRow 单包速览行（表格与 --json 共用同一形态）。
type listRow struct {
	Name       string   `json:"name"`
	Source     string   `json:"source"`
	Version    string   `json:"version,omitempty"`
	Disabled   bool     `json:"disabled,omitempty"`
	Experts    []string `json:"experts,omitempty"`
	Derived    string   `json:"derived,omitempty"` // 迷你包血缘 <pack>.<expert>（wire 无派生版本；staleness 见 derived_stale）
	Stale      *bool    `json:"derived_stale,omitempty"`
	DirPresent *bool    `json:"dir_present,omitempty"` // 仅 API 面；落盘面恒在目录=nil
	Note       string   `json:"note,omitempty"`        // 行级异常说明（坏包目录 skip+note，不硬失败拖垮整表）
}

type listPayload struct {
	Schema  int       `json:"schema"`
	Surface string    `json:"surface"` // api|dest
	Target  string    `json:"target"`
	Plugins []listRow `json:"plugins"`
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	api := fs.String("api", "", fmt.Sprintf("扁鹊实例基址（读登记面）；--api/--dest 皆缺省时自动探测本机 %s", defaultAPIBase))
	token := fs.String("token", "", "API Bearer token（缺省回落 "+envToken+"；仅 --api 面消费）")
	user := fs.String("user", "", "API 登录用户名（缺省回落 "+envUser+"；仅 --api 面消费）")
	pass := fs.String("pass", "", "API 登录口令（缺省回落 "+envPass+"；仅 --api 面消费）")
	dest := fs.String("dest", "", "落盘面：experts 目录路径（扫目录不读登记面）")
	jsonOut := fs.Bool("json", false, "机器可读输出（schema 版本化 JSON）")
	fs.Parse(args)
	if extra := fs.Args(); len(extra) > 0 {
		return ekiterrors.Newf("list 不吃位置参（多余参数：%s）", strings.Join(extra, " "))
	}
	tgt, err := resolveTarget(*api, *dest, "一览目标")
	if err != nil {
		return err
	}
	// announce 与 outdated 同纪律：--json 面人类提示全静默——自动发现/BQMT_API 常设恰是
	// 缺省主推路径，不闸住则 json 契约在这两条路上必坏。
	if !*jsonOut {
		tgt.announce()
	}
	tok, usr, pwd := resolveCreds(*token, *user, *pass)

	var (
		rows []listRow
		surf = "dest"
	)
	if tgt.API != "" {
		surf = "api"
		admins, err := apiAdminList(tgt.API, tok, usr, pwd)
		if err != nil {
			return err
		}
		for _, p := range admins {
			row := listRow{Name: p.Name, Source: p.Source, Version: p.Version,
				Disabled: p.Disabled, Experts: p.Experts, DirPresent: p.DirPresent}
			if p.DerivedFrom != nil {
				row.Derived = p.DerivedFrom.Pack + "." + p.DerivedFrom.Expert
				row.Stale = p.DerivedStale
			}
			rows = append(rows, row)
		}
	} else {
		rows, err = listFromDest(tgt.Dest)
		if err != nil {
			return err
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })

	if *jsonOut {
		return emitJSON(listPayload{Schema: jsonSchema, Surface: surf,
			Target: orDash(firstNonEmpty(tgt.API, tgt.Dest)), Plugins: notNil(rows)})
	}
	if len(rows) == 0 {
		fmt.Println("本地面为空：没有任何已装包。")
		return nil
	}
	fmt.Printf("%-32s %-8s %-8s %-6s %-6s %s\n", "插件", "来源", "版本", "状态", "专家", "备注")
	for _, r := range rows {
		status := "启用"
		if r.Source == "" {
			status = "-"
		} else if r.Disabled {
			status = "禁用"
		}
		var notes []string
		if r.Note != "" {
			notes = append(notes, r.Note)
		}
		if r.Derived != "" {
			notes = append(notes, "派生自 "+r.Derived)
		}
		if r.Stale != nil && *r.Stale {
			notes = append(notes, "源包已升级未重派生")
		}
		if r.DirPresent != nil && !*r.DirPresent {
			notes = append(notes, "目录缺失（登记与目录漂移）")
		}
		fmt.Printf("%-32s %-8s %-8s %-6s %-6d %s\n", r.Name, orDash(r.Source), orDash(r.Version), status, len(r.Experts), strings.Join(notes, "；"))
	}
	return nil
}

// listFromDest 落盘目录为本地面：与 outdatedFromDest 同扫描口径（跳过 _/. 前缀、
// 须含 pack.yaml），附专家枚举与血缘。
func listFromDest(dest string) ([]listRow, error) {
	dirs, err := os.ReadDir(dest)
	if err != nil {
		return nil, fmt.Errorf("读 --dest 目录 %s: %w（--dest 应指向 experts 目录）", dest, err)
	}
	var rows []listRow
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), "_") || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		packDir := filepath.Join(dest, d.Name())
		if !fileExists(filepath.Join(packDir, "pack.yaml")) {
			continue
		}
		_, ver, _, err := readPackMeta(packDir)
		if err != nil {
			// 坏包目录（清单残缺/.bak 备份等）skip+note 不硬失败：速览面一行坏不拖整表
			// （experts 目录内建备份曾致启动崩，同款形态不在此再炸）。
			rows = append(rows, listRow{Name: d.Name(), Note: fmt.Sprintf("清单读取失败：%v", err)})
			continue
		}
		// 落盘面无登记信息：source/disabled 留空（表格打 "-"），不冒充登记态。
		row := listRow{Name: d.Name(), Version: ver}
		if sums, err := packExperts(packDir); err == nil {
			for _, s := range sums {
				row.Experts = append(row.Experts, s.Dir)
			}
		}
		if df := readDerivedFrom(packDir); df != nil && df.Pack != "" {
			row.Derived = df.Pack + "." + df.Expert
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// firstNonEmpty 两值取先非空（Target 字段用）。
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
