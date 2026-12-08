// 效能报表 SVG 导出（#21 残留）：SSR 自包含 SVG（无外部 CSS/字体/脚本），
// 供控制台「导出 SVG」与邮件/工单附件直接使用。
//
// 口径与 EfficiencyReport 同源：分桶=会话数堆叠（成功/失败/取消/其他），
// 机读数值仍以 JSON 端点为准——SVG 只是同一份数据的可分享快照，不另算一套。
package overview

import (
	"fmt"
	"html"
	"strings"
)

const (
	svgW      = 960
	svgH      = 420
	svgLeft   = 64
	svgRight  = 24
	svgTop    = 76
	svgBottom = 64
)

// EfficiencySVG 渲染自包含 SVG（确定性输出：同报表同字节，便于截图/差异比对）。
func EfficiencySVG(rep *EfficiencyReport) []byte {
	if rep == nil {
		rep = &EfficiencyReport{}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img">`, svgW, svgH, svgW, svgH)
	b.WriteString(`<rect width="100%" height="100%" fill="#ffffff"/>`)
	unit := map[string]string{"day": "日", "week": "周", "month": "月"}[rep.BucketUnit]
	if unit == "" {
		unit = "日"
	}
	fmt.Fprintf(&b, `<text x="%d" y="34" font-family="sans-serif" font-size="20" font-weight="600" fill="#1f2329">扁鹊效能报表 · 近 %d 天（按%s）</text>`,
		svgLeft, rep.Days, unit)
	fmt.Fprintf(&b, `<text x="%d" y="58" font-family="sans-serif" font-size="13" fill="#646a73">会话 %d · 成功率 %.1f%% · 人工决策 %d · Token %d · 成本 $%.2f</text>`,
		svgLeft, rep.Totals.Sessions, rep.Totals.SuccessRate, rep.Totals.ManualDecisions, rep.Totals.Tokens, rep.Totals.CostUSD)

	plotW := svgW - svgLeft - svgRight
	plotH := svgH - svgTop - svgBottom
	// 空态：不画坐标轴（避免「0 轴 + 空白」看起来像数据全 0）。
	if len(rep.Buckets) == 0 {
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="sans-serif" font-size="14" fill="#8f959e">窗口内暂无会话数据</text>`,
			svgLeft, svgTop+plotH/2)
		b.WriteString(`</svg>`)
		return []byte(b.String())
	}

	max := 1
	for _, x := range rep.Buckets {
		if x.Sessions > max {
			max = x.Sessions
		}
	}
	// 网格 + Y 轴刻度（4 等分）。
	for i := 0; i <= 4; i++ {
		y := svgTop + plotH - plotH*i/4
		val := max * i / 4
		fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#e5e6eb" stroke-width="1"/>`, svgLeft, y, svgLeft+plotW, y)
		fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" font-family="sans-serif" font-size="11" fill="#8f959e">%d</text>`,
			svgLeft-8, y+4, val)
	}
	// 堆叠柱：成功（绿）/失败（红）/取消（灰）/其他（浅灰）。
	step := float64(plotW) / float64(len(rep.Buckets))
	barW := step * 0.56
	if barW > 52 {
		barW = 52
	}
	if barW < 4 {
		barW = 4
	}
	for i, x := range rep.Buckets {
		cx := float64(svgLeft) + step*(float64(i)+0.5)
		baseY := float64(svgTop + plotH)
		segs := []struct {
			n     int
			color string
		}{
			{x.Succeeded, "#2ea121"},
			{x.Failed, "#f54a45"},
			{x.Cancelled, "#8f959e"},
		}
		used := x.Succeeded + x.Failed + x.Cancelled
		if rest := x.Sessions - used; rest > 0 {
			segs = append(segs, struct {
				n     int
				color string
			}{rest, "#d0d3d9"})
		}
		for _, sg := range segs {
			if sg.n <= 0 {
				continue
			}
			h := float64(sg.n) / float64(max) * float64(plotH)
			baseY -= h
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`,
				cx-barW/2, baseY, barW, h, sg.color)
		}
		// X 标签：桶多时隔位抽稀（保留首尾，避免重叠成墨块）。
		if len(rep.Buckets) <= 16 || i%2 == 0 || i == len(rep.Buckets)-1 {
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" font-family="sans-serif" font-size="10" fill="#646a73">%s</text>`,
				cx, svgTop+plotH+18, html.EscapeString(x.Bucket))
		}
	}
	// 图例
	legend := []struct {
		label, color string
	}{
		{"成功", "#2ea121"}, {"失败", "#f54a45"}, {"取消", "#8f959e"}, {"其他", "#d0d3d9"},
	}
	lx := svgLeft
	for _, lg := range legend {
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="10" height="10" rx="2" fill="%s"/>`, lx, svgH-32, lg.color)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="sans-serif" font-size="11" fill="#646a73">%s</text>`, lx+15, svgH-23, lg.label)
		lx += 66
	}
	fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" font-family="sans-serif" font-size="10" fill="#8f959e">生成 %s</text>`,
		svgW-svgRight, svgH-12, html.EscapeString(rep.GeneratedAt))
	b.WriteString(`</svg>`)
	return []byte(b.String())
}

// EfficiencySVGFilename 下载文件名（窗口/单位进名字，避免多次导出互相覆盖）。
func EfficiencySVGFilename(rep *EfficiencyReport) string {
	if rep == nil {
		return "bianque-efficiency.svg"
	}
	return fmt.Sprintf("bianque-efficiency-%dd-%s.svg", rep.Days, rep.BucketUnit)
}
