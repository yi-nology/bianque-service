package memstore

import (
	"math"

	"github.com/yi-nology/agent-memory/evaluation"
)

// ScoreGroup 组级命中的判分（内核 evaluation 口径的**宿主形状**转译）。
//
// # 为什么放在本层
//
// 记忆内核的依赖只经 internal/memstore 进入（架构门禁 agent-memory-single-entry
// 强制）。内核的**判分包**（evaluation：Recall@k / Precision@k / nDCG / MRR /
// HitRate 的口径单源）也是内核的一部分 ⇒ 它同样只经本层进入；业务层拿到的是
// **宿主形状**（bool / float），不是内核的 Case / Metrics 类型——内核概念面不外泄。
//
// 换句话说：本层是「内核依赖的唯一入口」这条不变式的**兑现处**，不是绕开它的例外。
//
// # 为什么用内核的判分而不是自己算
//
// 判分口径（分母、截断、去重、跳过规则）写死在上游一处，跨实现可比；本仓自己
// 再算一份，迟早与别处漂移，而漂了之后的数字仍然「看起来正常」——而这份数字是
// 「向量面开闸/去留」的决策依据，漂了不会有任何症状。
//
// # 口径
//
// 相关集合 = 目标知识组（组级命中：同输入多案例是归档语料常态，doc 级判定会误伤）；
// 返回序列 = 各返回块所属知识组（有序）。返回：
//
//   - hit1：首位命中（单相关项时等价于 Precision@1==1）
//   - hitK：前 k 内命中（单相关项时等价于 Recall@k==1）
//   - mrr：首命中位的倒数（未命中为 0）
//   - ndcg：k 处的归一化折损累计增益（排序质量的细粒度刻画）
//   - rank：首个命中位（1 起；0=未命中）——**由 MRR 反解**，不另算一遍口径
//     （两处各算一份，改一处就漂）。
func ScoreGroup(target string, groups []string, k int) (hit1, hitK bool, mrr, ndcg float64, rank int) {
	ks := []int{1, k}
	if ks[1] < 1 {
		ks[1] = 1
	}
	m := evaluation.Score(evaluation.Case{
		ID:       target,
		Relevant: []string{target},
	}, groups, ks)
	hit1 = m.PrecisionAtK[1] == 1
	hitK = m.RecallAtK[ks[1]] == 1
	mrr = m.MRR
	ndcg = m.NDCGAtK[ks[1]]
	if mrr > 0 {
		rank = int(math.Round(1 / mrr))
	}
	return
}
