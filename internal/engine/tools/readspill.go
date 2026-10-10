// read_spill 工具输出溢出取回（批次二百八十五，对标 deepseek-harness spill seam 的
// 「locator+retrieval hint」检索闭环）：budgetTool 超预算把工具输出全文落盘
// （<mcp.spill_dir>/<session_id>/<ts>-spill.txt）并在截断提示里带 spill 定位符——
// 此前落盘路径是服务器本地文件系统的死胡同（模型无任何工具可读回，提示形同虚设）；
// 本工具是检索半边：模型按 offset/limit 分页取回原文，无需重放昂贵的远端采集。
//
// 会话隔离三重守卫：ctx 会话元数据归属（只能读本会话目录）+ 定位符单段净化
// （filepath.Base 剥目录，含分隔符/.. 即拒）+ 路径前缀显式校验（防御纵深）。
// 只读无副作用：不经审计门装饰（同 ask_user 纪律），confirm 档不拦。
// 授予面=agent.yaml platform allow 显式声明（内置工具唯一来源纪律，2026-10-07 清扫后
// 无隐式注入通道）；budgetTool 的截断提示只在 read_spill 实际被授予时才引导取回，
// 未授予专家看到的仍是「过滤/分页重查」存量提示（不引导调用不存在的工具）。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
)

const (
	// readSpillDefaultLimit limit 缺省的单次取回字节数。
	readSpillDefaultLimit = 8192
	// readSpillMaxLimit 单次取回上限（字节）：取回文本直接进上下文，上限与输出预算
	// 同数量级——防「分页取回」退化成「全文重塞」（上下文预算守卫，与截断提示引导
	// 「先过滤重查」同一意图）。
	readSpillMaxLimit = 16384
)

// ReadSpillArgs 入参（schema 自动推导）。
type ReadSpillArgs struct {
	Name   string `json:"name" jsonschema:"required,description=spill 定位符（工具输出截断提示中「spill:」后的文件名，形如 1760000000000000000-spill.txt）"`
	Offset int    `json:"offset,omitempty" jsonschema:"description=读取起始字节偏移（缺省 0 从头读；响应带 next_offset/eof 供续页）"`
	Limit  int    `json:"limit,omitempty" jsonschema:"description=单次最多取回字节数（缺省 8192，上限 16384）"`
}

// NewReadSpill 构造 read_spill 工具；spillRoot=溢出落盘根目录（conf mcp.spill_dir
// 同源，组合根注入——归一化后恒非空）。构造永不失败（装配缺口在调用期如实回包）。
func NewReadSpill(spillRoot string) (tool.InvokableTool, error) {
	return utils.InferTool("read_spill",
		"分页取回被溢出存档的工具输出原文：某次工具结果过长被截断时，全文已存档且截断提示带「spill:」定位符（文件名）。传 name=定位符，用 offset/limit 取回原文片段（响应含 total/next_offset/eof，可续页）。适用：截断丢掉的正是你需要的中段（报错栈/关键行）。优先仍用采集工具自身的过滤/分页参数缩小范围重查——本工具取回的是已产出的存档，不会重新执行采集。",
		func(ctx context.Context, args ReadSpillArgs) (string, error) {
			if strings.TrimSpace(spillRoot) == "" {
				return readSpillFail("spill 面未装配（mcp.spill_dir 空），无存档可取")
			}
			sess := metaSessionID(ctx)
			if sess == "" {
				return readSpillFail("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			name := strings.TrimSpace(args.Name)
			base := filepath.Base(name)
			if name == "" || base != name || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
				return readSpillFail("定位符非法（只允许本会话存档目录下的裸文件名）: %q", args.Name)
			}
			dir := filepath.Join(spillRoot, sess)
			p := filepath.Join(dir, base)
			// 前缀守卫（防御纵深：base 已无分隔符理论上出不去，仍显式校验落点）。
			if !strings.HasPrefix(filepath.Clean(p), filepath.Clean(dir)+string(os.PathSeparator)) {
				return readSpillFail("定位符越界（不在本会话存档目录内）: %q", args.Name)
			}
			f, err := os.Open(p)
			if err != nil {
				return readSpillFail("存档不存在或不可读: %s（%v）", base, err)
			}
			defer f.Close()
			st, err := f.Stat()
			if err != nil {
				return readSpillFail("存档状态读取失败: %s（%v）", base, err)
			}
			total := st.Size()
			off := int64(args.Offset)
			if off < 0 {
				off = 0
			}
			if off > total {
				off = total
			}
			limit := int64(args.Limit)
			if limit <= 0 {
				limit = readSpillDefaultLimit
			}
			if limit > readSpillMaxLimit {
				limit = readSpillMaxLimit
			}
			n := total - off
			if n > limit {
				n = limit
			}
			buf := make([]byte, n)
			got, rerr := f.ReadAt(buf, off)
			if rerr != nil && got == 0 {
				return readSpillFail("存档读取失败: %s（%v）", base, rerr)
			}
			out := map[string]any{
				"ok": true, "name": base, "offset": off, "bytes": got,
				"total": total, "eof": off+int64(got) >= total, "content": string(buf[:got]),
			}
			if off+int64(got) < total {
				out["next_offset"] = off + int64(got)
			}
			b, _ := json.Marshal(out)
			return string(b), nil
		})
}

// readSpillFail 失败也走 JSON 文本回包（LLM 可判读，不中断轮次；同 askUserFail 纪律）。
func readSpillFail(format string, a ...any) (string, error) {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": fmt.Sprintf(format, a...)})
	return string(b), nil
}
