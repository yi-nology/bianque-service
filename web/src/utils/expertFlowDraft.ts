// 专家 → 操作流程链草稿（P3，spec 2026-09-30-chain-skill-pin）：以该专家为主角、按
// 有效技能顺序（页面挂摘 > 文件基座）逐技能生成钉扎节点——「专家的操作流程」一键
// 产品化。纯函数（可测）；保存仍走编辑器+服务端全量校验（草稿≠合法，治理动作留人）。
import { CHAIN_NODE_MAX } from './chainGraph';
import type { ChainSpecVM } from './chainGraph';
import type { ExpertView } from '../types/api';

export interface ExpertFlowDraftResult {
  spec: ChainSpecVM;
  truncated: boolean; // 技能数超节点预算被截断（调用方提示）
}

// slug 尾段消毒：非 [a-z0-9-] 归一为 '-'（specialists/security-assistant →
// security-assistant；异常字符不进 slug 规则校验面）。
function slugTail(slug: string): string {
  const tail = slug.split('/').pop() ?? 'expert';
  const cleaned = tail.toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '');
  return cleaned || 'expert';
}

// expertFlowDraft 生成草稿：每技能一个钉扎 agent 节点（无 instruction——技能即指令），
// 尾部补 notify 收口；技能数 > 预算-1 时截断。零技能返回 truncated=false 且 steps
// 仅 notify（调用方按 disabled 拦，不该走到）。
export function expertFlowDraft(expert: ExpertView): ExpertFlowDraftResult {
  const skills = expert.skills ?? [];
  const cap = CHAIN_NODE_MAX - 1; // 预留 notify 收口一位
  const take = skills.slice(0, cap);
  const steps: ChainSpecVM['steps'] = take.map((sk) => ({
    type: 'agent',
    agent: expert.slug,
    skill: sk.name,
    ...(sk.version_required ? { skill_version: sk.version_required } : {}),
  }));
  if (steps.length < CHAIN_NODE_MAX) {
    steps.push({ type: 'notify', message: '操作流程完成：{{summary}}' });
  }
  return {
    spec: {
      slug: `workflow/custom/${slugTail(expert.slug)}-flow`,
      name: `${expert.name}操作流程`,
      description: `由专家页生成：${expert.name}（${expert.slug}）按已挂技能顺序执行`,
      steps,
    },
    truncated: skills.length > take.length,
  };
}
