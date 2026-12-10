package contract

import (
	"context"
	"sync"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// StepCall runAgentStep 的静态调用参数束（stickyFailover 改派重入同参换 slug 用）。
//
// 跨簇共享类型：编排引擎（flow）产出它、专家调度（dispatch）消费它——
// 两侧都在同一包时它是私有结构体，拆包后必须升为契约（本文件），
// 否则 dispatch 无法表达「用同一组参数换专家重试」这件事。
type StepCall struct {
	Ctx         context.Context
	Wctx        context.Context // 编排 ctx 已死时的终态写句柄（detached）
	DB          *gorm.DB
	Sess        *model.Session
	Parent      *uint64
	Seq         int
	Caller      string
	StepType    string
	Instruction string
	Depth       int
	Artifacts   []protocol.Report
}

// ChainRunState 决策链运行态（链顶 slug + 产出报告 + 断点续跑面）。
//
// 跨簇共享类型：编排引擎（flow）推进它、后验校验（verify）回放它。
type ChainRunState struct {
	ChainSlug string            // 链顶 slug（环节归属标签）
	Input     string            // 会话输入原文（{{input}} 替换源 + keyword 判定域）
	Chain     []protocol.Report // 产出报告的节点 artifacts（聚合/合议输入）
	Last      *protocol.Report  // 最近一份产出报告（condition 判定域对象）
	Seq       int               // 节点序号计数（含 skipped 留痕行）
	Aborted   string            // 非空=链已被人工闸门终止（原因），余下节点全部 skip 留痕

	// 断点续跑面（批次三十八）：resume=path→已完成节点凭据（首轮运行恒空表），
	// resumeRow=锚点行（首个只读节点成功时才落库，崩溃后保留供同链同输入重跑复用）。
	Resume    map[string]*repo.ChainResumeNode
	ResumeRow *model.ChainResume

	// PathPrefix 子链嵌套命名空间（M4-C）：子链内节点的事件 path/node_id、续跑键、
	// 产物键 = 前缀 + node_id（如 "sub1/"）——避免子链节点 id 与父图同名互相踩。
	PathPrefix string
	// ChainStack 当前嵌套栈（含本链 slug；运行期环/深度守卫用）。
	ChainStack []string

	// Graph 图模型模式（spec 2026-10-22 §5.1）：true ⇒ 本运行的 path 段即 node_id
	// （事件、续跑锚点、画布节点 id 同一口径；v2 树模型的 path 是层级路径）。
	//
	// 为什么加这个标志而不改 pubChainNode 的载荷：同一事件类型要同时服务两种模型
	// ——v2 树的 path 是层级路径（图模型的 node_id 在那里没有意义），v3 图的 path
	// 是 node_id。标志位让载荷按模型增补 node_id 字段，两面都不失真。
	Graph bool

	// mu 保护 Seq/Chain/Last 三个可变成员（迁移 M1 并行放开）：wf 路径的并行
	// 波次会从多个 goroutine 同时 NextSeq/Append；写入口加锁 + 读面走下方
	// 访问器（ChainView/LastReport）。直接读字段在「无并发写」的 legacy 串行
	// 路径依旧合法（声明与实现一致：并发面只存在于 wf 路径）。
	mu sync.Mutex
}

// NextSeq 节点序号自增（链内序号单源；并发安全）。
func (st *ChainRunState) NextSeq() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.Seq++
	return st.Seq
}

// Append 追加一份产出报告（并记为最近一份）——链内 artifacts 的唯一写入口
// （并发安全）。
func (st *ChainRunState) Append(rep *protocol.Report) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.Chain = append(st.Chain, *rep)
	st.Last = rep
}

// ChainView 产出报告切片的**即时快照**（值拷贝切片头+元素；wf 并行波次的
// artifacts 视野用——append 可能原地扩写，快照把视野钉在调用时刻）。
func (st *ChainRunState) ChainView() []protocol.Report {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]protocol.Report, len(st.Chain))
	copy(out, st.Chain)
	return out
}

// LastReport 最近一份产出报告（wf 并行波次的条件判定域读取面）。
func (st *ChainRunState) LastReport() *protocol.Report {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.Last
}

type StepOpts struct {
	PinnedSkills  []string // 钉扎技能（链 agent 节点 skill 字段 → RunRequest.PinnedSkills）
	ArtifactsView string   // 上游产物注入视图档位（批次一百二十八：合议步传 evidence 证据档）
	Label         string   // 环节语义标签（批次一百八十四：step_started 随载荷下发，前端子任务卡副标题）
}

// StepOpt 环节执行选项构造器。

type StepOpt func(*StepOpts)

// WithPinnedSkills 本步钉扎技能（强制 static 注入，spec 2026-09-30-chain-skill-pin）。

func WithPinnedSkills(names []string) StepOpt {
	return func(o *StepOpts) { o.PinnedSkills = names }
}

// WithArtifactsView 本步注入视图档位（runner.ArtifactsViewEvidence=合议证据增强档）。

func WithArtifactsView(view string) StepOpt {
	return func(o *StepOpts) { o.ArtifactsView = view }
}

// WithStepLabel 本步语义标签（step_started payload.label；空=不下发，存量消费者零感知）。

func WithStepLabel(label string) StepOpt {
	return func(o *StepOpts) { o.Label = label }
}

// Flow 编排引擎面（簇间最热能力：执行一个 agent 环节）。
//
// 为什么是窄接口而不是具体类型：编排引擎（flow 簇）与专家调度（dispatch 簇）互为
// 类型引用（dispatch 的粘性改派要重入跑环节；flow 的派发要问改派候选）——直接用具体
// 类型会成 import 环。本接口是破环点：两侧只认契约，实现方在各自包里。

type FanoutChild struct {
	Slug        string
	Instruction string
	Label       string
}

// Generalist 通用顾问面（开放型会话的三棱镜勘探 + 建议交接）。
