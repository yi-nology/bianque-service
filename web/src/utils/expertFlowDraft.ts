// 专家 → 操作流程链草稿（P3，spec 2026-09-30-chain-skill-pin；批621 转 v3 单模型）：
// 以该专家为主角、按有效技能顺序（页面挂摘 > 文件基座）逐技能生成钉扎节点——
// 「专家的操作流程」一键产品化。纯函数（可测）；保存仍走编辑器+服务端全量校验。
import { GRAPH_NODE_MAX } from './chainGraph';
import type { ChainSpecVM, GraphEdgeVM, GraphNodeVM } from './chainGraph';
import type { ExpertView } from '../types/api';

export interface ExpertFlowDraftResult {
  spec: ChainSpecVM;
  truncated: boolean; // 技能数超节点预算被截断（调用方提示）
  skillCount: number; // 实际写入草稿的技能节点数（截断时=预算-1）
}

// slug 尾段消毒：非 [a-z0-9-] 归一为 '-'（specialists/security-assistant →
// security-assistant；异常字符不进 slug 规则校验面）。
function slugTail(slug: string): string {
  const tail = slug.split('/').pop() ?? 'expert';
  const cleaned = tail.toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '');
  return cleaned || 'expert';
}

// expertFlowDraft 生成草稿（v3 图）：每技能一个钉扎 agent 节点（无 instruction——
// 技能即指令），首尾以边串成链，尾部补 notify 收口（文案引用末个技能产出，无技能时
// 退回纯文案避免悬空变量）。技能数 > 节点预算-1 时截断。
export function expertFlowDraft(expert: ExpertView): ExpertFlowDraftResult {
  const skills = expert.skills ?? [];
  const cap = GRAPH_NODE_MAX - 1; // 预留 notify 收口一位
  const take = skills.slice(0, cap);
  const nodes: GraphNodeVM[] = take.map((sk, i) => ({
    id: `n${i + 1}`,
    type: 'agent',
    agent: expert.slug,
    skill: sk.name,
    ...(sk.version_required ? { skill_version: sk.version_required } : {}),
  }));
  const lastSkillId = take.length > 0 ? `n${take.length}` : '';
  nodes.push({
    id: `n${take.length + 1}`,
    type: 'notify',
    message: lastSkillId ? `操作流程完成：{{${lastSkillId}.output.summary}}` : '操作流程完成',
  });
  const edges: GraphEdgeVM[] = [];
  for (let i = 0; i < nodes.length - 1; i++) edges.push({ from: nodes[i].id, to: nodes[i + 1].id });
  return {
    spec: {
      slug: `workflow/custom/${slugTail(expert.slug)}-flow`,
      name: `${expert.name}操作流程`,
      description: `由专家页生成：${expert.name}（${expert.slug}）按已挂技能顺序执行`,
      version: 3,
      // 路由字段显式空值：与 templateGraphSpec 同惯例——dump/parse 往返恒等（缺省与空值
      // 在 parse 侧都会回填空串，显式给出可让草稿与回读形态一致）。
      route_priority: '',
      route_group: '',
      route_keywords: [],
      symptoms: [],
      route_desc: '',
      nodes,
      edges,
    },
    truncated: skills.length > take.length,
    skillCount: take.length,
  };
}
