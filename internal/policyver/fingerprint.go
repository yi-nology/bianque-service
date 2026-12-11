package policyver

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/oekit/pkg/canon"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
)

// Schema 规范形版本。**改动本包的 canonical 结构必须升这里**——否则两个不同
// 形状的 Surface 可能算出同一版本（例如旧版多看一个字段、新版不看，两者在
// 该字段取缺省值时哈希相同），「版本变了」就不再是可靠信号。
const Schema = "policyver/v1"

// Version 策略版本（12 位十六进制 = 48 bit）。
//
// 长度取舍：它只用于**对比**（同版/不同版、哪些会话落后），不用于防篡改或身份
// 派生，48 bit 足够区分同机的策略演进；短一些才好在日志与诊断面里一眼读完。
// 空串 = 未装配（不是某一版策略，别把它当版本用）。
type Version string

func (v Version) String() string { return string(v) }

// IsZero 未装配（装配期 Set 之前）。调用方据此区分「没有策略面」与「某版策略」。
func (v Version) IsZero() bool { return v == "" }

// canonical 规范形：哈希与 diff 都只看它。
//
// 为什么用具名字段而不是直接哈希 Surface：Surface 里是 map 与指针语义的切片，
// 直接序列化会漏掉归一（顺序、缺省折算）；且 Diff 需要按面比较，规范形让
// 「变了哪一块」变成一次字段比较而不是重算。
type canonical struct {
	Schema    string              `json:"schema"`
	Roles     map[string][]string `json:"roles"`
	Admission admissionCanon      `json:"admission"`
	Tenancy   []tenancyCanon      `json:"tenancy"`
	Guards    Guards              `json:"guards"`
}

type admissionCanon struct {
	ListedUnaddressed   string `json:"listed_unaddressed"`
	UnlistedAddressed   string `json:"unlisted_addressed"`
	UnlistedUnaddressed string `json:"unlisted_unaddressed"`
}

type tenancyCanon struct {
	Table string `json:"table"`
	Shape string `json:"shape"`
}

// canonical 归一（四处，逐条都在包文档里说明过理由）。
func (s Surface) canonical() canonical {
	out := canonical{
		Schema: Schema,
		Roles:  make(map[string][]string, len(s.Roles)),
		Guards: s.Guards,
	}

	for role, perms := range s.Roles {
		words := make([]string, 0, len(perms))
		for _, p := range perms {
			words = append(words, string(p))
		}
		// 能力词排序：矩阵声明顺序不是语义，改一下排列不该换版本。
		slices.Sort(words)
		// 去重：同一词写两遍与写一遍是同一个能力集（去重后才是集合语义）。
		out.Roles[role] = slices.Compact(words)
	}

	// 准入三格取**有效值**：{} 与显式写缺省必须同版（admission.Effective 单源）。
	eff := admission.Effective(s.Admission)
	out.Admission = admissionCanon{
		ListedUnaddressed:   string(eff.ListedUnaddressed),
		UnlistedAddressed:   string(eff.UnlistedAddressed),
		UnlistedUnaddressed: string(eff.UnlistedUnaddressed),
	}

	out.Tenancy = make([]tenancyCanon, 0, len(s.Tenancy))
	for _, p := range s.Tenancy {
		out.Tenancy = append(out.Tenancy, tenancyCanon{Table: p.Table, Shape: p.Shape.String()})
	}
	// 登记顺序不是语义（策略集是集合）：按表名排序后再哈希。
	slices.SortFunc(out.Tenancy, func(a, b tenancyCanon) int {
		switch {
		case a.Table < b.Table:
			return -1
		case a.Table > b.Table:
			return 1
		case a.Shape < b.Shape:
			return -1
		case a.Shape > b.Shape:
			return 1
		}
		return 0
	})

	return out
}

// Canonical 确定性规范形 JSON（键序由 encoding/json 保证：map 键排序、字段按声明序）。
//
// 暴露它是为了**可 diff**：诊断包与运维对比两机策略时，看规范形比看哈希有用。
func (s Surface) Canonical() []byte {
	b, err := json.Marshal(s.canonical())
	if err != nil {
		// 规范形只含可序列化类型；序列化失败是编程错误，不是运行期状况。
		panic("policyver: canonical marshal: " + err.Error())
	}
	return b
}

// Version 由规范形算出（同一 Surface 恒同值；不同规范形几乎不可能同值）。
// 摘要内核单源 = oekit/pkg/canon.FacetDigest（48bit 十六进制）。
func (s Surface) Version() Version {
	d, err := canon.FacetDigest(canon.Facet{Value: s.canonical()})
	if err != nil {
		// 规范形只含可序列化类型；失败是编程错误，不是运行期状况（与 Canonical 同）。
		panic("policyver: canonical marshal: " + err.Error())
	}
	return Version(d)
}

// EffectiveAdmission 归一后的准入三格（观测面用）。
//
// 为什么要有这个方法：消费方（诊断包、将来的控制台面板）需要「实际生效的档位」，
// 而缺省折算规则只能有一份（admission.Effective）。让它们各自判空，就是让
// 「{} 与显式缺省同版」这条纪律在每个消费方重写一遍——写漏一处就假漂移。
func (s Surface) EffectiveAdmission() admission.Config { return admission.Effective(s.Admission) }

// Facet 授权面的分块名（Diff 的输出元素）。
type Facet string

const (
	FacetRoles     Facet = "roles"
	FacetAdmission Facet = "admission"
	FacetTenancy   Facet = "tenancy"
	FacetGuards    Facet = "guards"
)

// Facets 按固定顺序列出四块（Diff 与观测面共用同一顺序，避免输出顺序随 map 漂）。
func Facets() []Facet {
	return []Facet{FacetRoles, FacetAdmission, FacetTenancy, FacetGuards}
}

// FacetVersions 按块给出指纹（重校验用，批次五百二十六）。
//
// 为什么需要分块版本：方案 §3.3 判据 1 要求「只影响受影响的，不批量吊销」。只有总
// 版本时，改一条能力词与改一条租户策略在消费侧毫无区别，结果就是把所有快照一起判
// 失效——那不是谨慎，是把重校验变成噪音，最后必然被关掉。
//
// 与 Diff 的**同一性**由用例钉住：改某一块 ⇒ Diff 只报该块，且只有该块的指纹变。
// 两者若各写一份归一，就会出现「Diff 说变了、指纹说没变」的假结论。
func (s Surface) FacetVersions() map[Facet]Version {
	c := s.canonical()
	return map[Facet]Version{
		FacetRoles:     versionOf(c.Roles),
		FacetAdmission: versionOf(c.Admission),
		FacetTenancy:   versionOf(c.Tenancy),
		FacetGuards:    versionOf(c.Guards),
	}
}

// versionOf 单块规范形的短指纹（与总版本同长度口径，便于日志里并排看）。
func versionOf(v any) Version {
	d, err := canon.FacetDigest(canon.Facet{Value: v})
	if err != nil {
		// 规范形只含可序列化类型；失败是编程错误，不是运行期状况（与 Canonical 同）。
		panic("policyver: facet marshal: " + err.Error())
	}
	return Version(d)
}

// Diff 返回两版之间**变了哪几块**（按 Facets 顺序，空 = 同版）。
//
// 用途：方案 §3.3 判据 1「只影响受影响的」的前提——先能说出变的是能力矩阵还是
// 配额档位，才谈得上「只吊销受影响的授权」。块级粒度刻意不做更细：细到「某个
// 角色的某条能力词」在重校验面上并不会改变动作（整块变更都要重验），却会让
// 报告长到没人读。
func Diff(a, b Surface) []Facet {
	ca, cb := a.canonical(), b.canonical()
	var out []Facet
	if !maps.EqualFunc(ca.Roles, cb.Roles, slices.Equal) {
		out = append(out, FacetRoles)
	}
	if ca.Admission != cb.Admission {
		out = append(out, FacetAdmission)
	}
	if !slices.Equal(ca.Tenancy, cb.Tenancy) {
		out = append(out, FacetTenancy)
	}
	if ca.Guards != cb.Guards {
		out = append(out, FacetGuards)
	}
	return out
}
