// 会话内查找文本提取投影（批次五百五十六 P3-b task-4d1）。
// 实现体由 utils/timeline/findText.ts 原样搬入（函数体逐字未动，仅 import 路径适配）；
// 旧模块现为纯 re-export 转调壳。等价性判据 = timelineDerived.golden.json。
// 会话内查找（⌘F）的条目文本提取（批次四十二，自 EventTimeline 拆出）：流式与树形
// 视图必须共用同一套映射，留在组件里就成不了单源——树形查找曾因各写一份而与流式
// 结果不一致。纯函数，TimelineItem 各 kind 的回归准绳。
import type { ObservationVM, TimelineItem } from '../../types/domain';

// 观测 → 查找文本（step/step-group 同一映射；此前 lambda 两份逐字复制）。
export function obsFindText(o: ObservationVM): string {
  return o.type === 'tool-call'
    ? `${o.tool} ${o.args}`
    : o.type === 'tool-result'
      ? o.output
      : o.type === 'execution'
        ? `${o.cmd} ${o.output}`
        : o.text ?? '';
}

// 按 kind 取主要人话字段。无 default——新增 TimelineItem kind 而漏登记时此处编译期
// 报错（杜绝 ⌘F 查找静默缺席）。
export function findTextOf(it: TimelineItem): string {
  switch (it.kind) {
    case 'user-msg':
      return it.text;
    case 'session-start':
      return `${it.continued ? '续跑起点' : '会话起点'} ${it.entry} ${it.host} ${it.cluster ?? ''}`;
    case 'intent':
      return `${it.target} ${it.reason} ${it.question} ${it.track ?? ''}`;
    case 'spawn':
      return `${it.target} ${it.detail} ${it.status ?? ''}`;
    case 'step':
      return [
        it.node.step.agent_slug,
        it.node.confidence ?? '',
        ...it.node.observations.map(obsFindText),
      ].join(' ');
    case 'step-group':
      return [
        it.title,
        ...it.steps.map((n) => n.step.agent_slug),
        ...it.observations.map(obsFindText),
      ].join(' ');
    case 'notice':
      return it.text;
    case 'verdict':
      return `${it.confidence} ${JSON.stringify(it.stances)}`;
    case 'approval':
      return `${it.approval.request_type} ${it.approval.status}`;
    case 'automation-suggest':
      return `${it.draft.title} ${it.draft.input}`;
    case 'artifact':
      return `${it.title} v${it.seq}`;
    case 'round-report':
      return it.raw;
    case 'report':
      return it.markdown;
  }
}
