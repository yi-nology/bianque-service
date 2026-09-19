# 报告数据可视化(charts)设计 —— 2026-09-09

> 状态：已实施——报告 JSON 内嵌 charts（pie/line/bar）+ 前端 SVG 渲染 + 四专家 prompt + mock 样例（2026-09-19 登记复核）

## 目标

控制台把专家**观测到的量化数据**画成图:占比类(磁盘用量、内存分布)→ 饼图;时序类(一段时间网络流量)→ 折线图。图表跟报告走,在专家报告卡片内直接可见,不需要用户展开原始日志去脑补数字。

## 方案取舍

- **数据从哪来**:统一报告 JSON schema 新增可选 `charts` 数组,由专家在报告里结构化给出(数据必须来自真实采集)。不做前端解析 `df`/`sar` 原始命令输出——输出形态因平台而异,解析器必然脆弱;专家本来就是数据的判读者,让它顺手出图形数据最稳。
- **渲染方式**:手写纯 SVG(饼图=donut、折线图=多系列),**不引入图表库**。数据规模小(专家给的点有限)、深色主题需完全可控、纯函数归一化可进 vitest;引 recharts/echarts 收益不抵包体与主题适配成本。
- **展示位置**:`PlanReportView`(专家报告)的 summary/impact 之后、执行步骤之前——证据可视化要直接可见,不折叠。终态 `ReportCard` 的 Markdown 分享文本不含图(markdown 渠道画不了图,`Render` 保持不变)。
- **mock 演示**:默认 mock 报告自带一份饼图+折线图样例,`BQ_LLM_MOCK=1` 演示开箱见图。

## 协议(chart spec schema)

```json
{
  "type": "pie",                    // pie | line(donut/bar 等漂移由解析归一)
  "title": "磁盘用量分布",
  "unit": "%",
  "items":  [ {"label": "/ (sda1)", "value": 78.2} ],            // pie 用
  "series": [ {"label": "eth0 rx", "points": [{"t": "14:00", "v": 12.4}]} ]  // line 用
}
```

`Report` 新增 `Charts []ChartSpec json:"charts,omitempty"`,位于 `biz` 视图 `st.ReportJSON` 整串透传链路上,后端无需改动 biz 层。

## 容错(宽容留给格式,拦截留给白名单——项目既有哲学)

真实 LLM 的形态漂移在两层消化:

- **Go 侧**(`protocol`):`ChartSpec` 自定义 `UnmarshalJSON`——`type` 含 pie/donut→pie、line/trend/timeseries→line,其余按 items/series 有无推断;数值字段容忍字符串(`"62.4"`、`"62.4%"`),解析失败的点丢弃、解不出的 spec 置空。**任何 charts 畸形都不得让整份报告解析失败**(降级只是没图)。
- **前端**(`utils/charts.ts normalizeCharts`):二次归一——非数组包数组、剔除无有效数据的 spec(pie 合计为 0、line 点数 <2)、负值/非有限值丢弃;产出判别联合 `ChartSpecVM`,组件只画干净数据。
- `Validate` 不校验 charts(展示性字段,无治理语义)。

## 组件

- `web/src/utils/charts.ts`:`normalizeCharts(raw): ChartSpecVM[]` 纯函数 + vitest。
- `web/src/components/charts/PieChart.tsx` / `LineChart.tsx`:纯 SVG;调色板适配深色主题;折线图含 y 轴网格、x 标签抽稀、hover 最近点提示;饼图 donut + 图例(label/value/百分比)。
- `PlanReportView` 接线:网格排布多图。

## Prompt 约定(四个专家各加一节「数据可视化」)

- io-analysis:各挂载点已用量 → pie。
- network-analysis:接口流量采样(如间隔数秒两次读 `/proc/net/dev` 差值、或 sar 记录,4–12 个点)→ line。
- memory-analysis:内存分布(已用/缓冲/缓存/可用)→ pie。
- security-assistant:风险/端口分布计数 → pie(有合适的数据才填)。

统一铁律:**只画真实采集到的数据,严禁编造;无适合数据不填该字段(宁缺毋滥)。**

## 测试

- Go `report_test.go`:正常解析、字符串数字容错、type 漂移归一、畸形 charts 不影响整份报告。
- vitest `charts.test.ts`:归一化/剔除/降级全分支。
- 验收:`make web-test`、`go test ./internal/engine/protocol/`、`make console-build`、mock 模式起服务截图目检。

## 明确不做(YAGNI)

- 柱状图/面积图/热力图等其它类型(协议 type 字段可扩展,前端暂只认两种)。
- 终态 Markdown 报告与 IM 分享文本中的图表。
- 观测流(工具原始输出)内的即时绘图。
