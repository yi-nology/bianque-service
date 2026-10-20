package scheduler

// 裁决簇（adjudicate 子包）的宿主接线。
//
// 门面只给**窄接口**（contract.Adjudicator）——编排面看不到裁决簇的具体类型，
// 裁决面也看不到编排面的具体类型（只经 contract.Flow）。这是簇级解耦的兑现处。

import (
	"github.com/oagentkit/rag"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// Adjudicator 裁决面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) Adjudicator() contract.Adjudicator {
	s.ajOnce.Do(func() { s.aj = adjudicate.New(host{s}) })
	return s.aj
}

// ModelProfileKnown 模型档案是否在路由器快照内（对外只读查询）。
func (s *Scheduler) ModelProfileKnown(name string) bool {
	return s.Adjudicator().ModelProfileKnown(name)
}

// ApplySemanticFace 语义面装配（对外 API：意图语义层按需热装）。
func (s *Scheduler) ApplySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error {
	return s.Adjudicator().ApplySemanticFace(embedder, minScore, queryInstr)
}
