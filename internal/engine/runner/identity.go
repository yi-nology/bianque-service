// 身份守卫（spec 2026-09-15-tool-identity-otel-guard-design P2）：
// 工具执行边界的身份一致性校验——「声明加载技能 A、实际返回 B 正文」在守卫处即被拒绝，
// 污染内容不进模型上下文。校验锚点是结果自证字段（agentkit v0.10.3 起 use_skill 出参
// 携带 name/requested/version/checksum），不依赖事件流相邻顺序。
// 链路位置铁律：本装饰器必须包在装饰链最内层（先于 timeout/audit/budget/redact）——
// 输出被截断/落盘/掩码后 checksum 校验即失效。
package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// 违规类型词表（scheduler 事件 payload / OTel span 属性同源）。
const (
	ViolationNameMismatch     = "name_mismatch"     // 请求 A（含别名归一化）实得 B
	ViolationChecksumMismatch = "checksum_mismatch" // 名字对、内容与技能库不符（内容被换/库过期）
)

// IdentityViolation 身份守卫违规记录（热路径同步回调，OnViolation 消费方负责留痕与升级）。
type IdentityViolation struct {
	Tool      string // 恒 use_skill（一期唯一可校验面）
	Requested string // 模型原始入参（未经别名归一化）
	Resolved  string // 实际返回的规范名
	Checksum  string // 实际返回内容的自报校验和
	Kind      string // Violation* 词表
	Args      string // 原始参数 JSON（调度器按 argsDigest 联查声明）
}

// useSkillShape use_skill 出参 shape（对齐 agentkit skill.useSkillOut；只解自证字段，
// 非 import 复用——守卫必须容忍旧版本无自证字段的出参：版本兼容窗口内透传不拦）。
type useSkillShape struct {
	Name     string `json:"name"`
	Checksum string `json:"checksum"`
	Error    string `json:"error"`
}

type identityGate struct {
	tool.InvokableTool
	next        tool.InvokableTool
	lib         *skills.Library
	onViolation func(IdentityViolation)
}

// WithIdentityGate 身份守卫装饰器：仅对 use_skill 生效（其余工具原样透传）；
// lib 或 onViolation 为 nil 时整体旁路（守卫关闭语义）。
func WithIdentityGate(t tool.InvokableTool, lib *skills.Library, onViolation func(IdentityViolation)) tool.InvokableTool {
	if lib == nil || onViolation == nil {
		return t
	}
	if toolName(t) != "use_skill" {
		return t
	}
	return &identityGate{InvokableTool: t, next: t, lib: lib, onViolation: onViolation}
}

func (g *identityGate) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := g.next.InvokableRun(ctx, args, opts...)
	if err != nil {
		return out, err // 执行失败是业务失败，不是身份问题
	}
	v, ok := g.check(ctx, args, out)
	if !ok {
		return out, nil
	}
	g.onViolation(v)
	// 立刻中断本次调用：污染内容不回灌，模型收到明确违规话术可自纠（换正确技能重试）
	return "", fmt.Errorf("身份校验失败（%s）：请求加载技能 %q，实际返回 %q（checksum %s）——请从可用清单中选择正确技能重试",
		v.Kind, v.Requested, v.Resolved, v.Checksum)
}

// check 校验结果身份；返回违规记录与是否违规。
func (g *identityGate) check(ctx context.Context, args, out string) (IdentityViolation, bool) {
	v := IdentityViolation{Tool: "use_skill", Args: args}
	var in struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(args), &in) != nil || in.Name == "" {
		return v, false // 参数本身不可解析：交由工具自身报错，守卫不越位
	}
	v.Requested = in.Name
	canonical, ok := g.lib.CanonicalName(ctx, in.Name)
	if !ok {
		return v, false // 清单外名字：use_skill 自身会拒绝，非「说 A 得 B」
	}

	var res useSkillShape
	if json.Unmarshal([]byte(out), &res) != nil {
		return v, false // 出参非契约 JSON（异常形态）：不判违规，交协议层
	}
	if res.Error != "" {
		return v, false // 业务失败路径（清单外/加载失败），身份无意义
	}
	if res.Name == "" {
		return v, false // 旧契约出参（无自证字段）：版本兼容窗口内透传
	}
	v.Resolved = res.Name
	v.Checksum = res.Checksum
	if res.Name != canonical {
		v.Kind = ViolationNameMismatch
		return v, true // 说 A（含别名归一化后）得 B——名字级错配
	}
	body, ok := g.lib.Body(res.Name)
	if !ok {
		v.Kind = ViolationNameMismatch
		return v, true // 返回了技能库里不存在的技能内容——身份不可溯，按名字错配处置
	}
	sum := sha256.Sum256([]byte(body))
	if hex.EncodeToString(sum[:])[:16] != res.Checksum {
		v.Kind = ViolationChecksumMismatch
		return v, true // 名字对、内容与技能库不符——内容级错配（更严重，策略层升级 abort_step）
	}
	return v, false
}
