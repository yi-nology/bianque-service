package contract

import (
	"context"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/agent-harness/protocol"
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
}

// NextSeq 节点序号自增（链内序号单源）。
func (st *ChainRunState) NextSeq() int { st.Seq++; return st.Seq }

// Append 追加一份产出报告（并记为最近一份）——链内 artifacts 的唯一写入口。
func (st *ChainRunState) Append(rep *protocol.Report) {
	st.Chain = append(st.Chain, *rep)
	st.Last = rep
}
