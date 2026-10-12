// 树形视图（对标 ZCode 递归工具块+轮级折叠组）：buildStepTree 产物 → 递归嵌套渲染。
// 子树折叠组：运行中/含失败默认展开，全部完成默认收起成一行摘要（N 个子环节 · 失败数 ·
// 跨度耗时）；用户点击优先并跨重建保持（模块级 Map，同 useTypewriter revealed 手法）。
// 层级视觉=左导线缩进（对标 NESTED_TOOLCALL_CONTAINER_CLASS），不再盒子套盒子。
import { Card, Collapse, Empty, Space, Tag, Typography } from 'antd';
import { ThunderboltOutlined } from '@ant-design/icons';
import { useState } from 'react';
import type { StepTreeVM } from '../../types/domain';
import { stepTone } from '../../theme';
import { LiveOutputStream } from './LiveOutputStream';
import { RoundFeed } from './ObservationFeed';
import { StepStatusTag } from '../shared/StatusTag';
import { formatTokens } from '../../utils/usage';
import { useExpertNames } from '../../hooks/useExpertNames';
import { durationText, envelopeDurationText } from '../../utils/datetime';

// 用户交互优先：stepId → 展开态；未交互的子树走默认态（运行/失败展开，全成收起）。
const subtreeOpen = new Map<number, boolean>();

const RUNNING = new Set(['running', 'created']);
const FAILED = new Set(['failed', 'rejected', 'expired']);

// 子树统计（纯函数，组件测试同源）：总数/失败数/是否运行中/跨度耗时（完成态不吃当前时钟）。
export function subtreeStats(vm: StepTreeVM): { total: number; failed: number; running: boolean; span: string | null } {
  let total = 0;
  let failed = 0;
  let running = false;
  let minStart = Infinity;
  let maxEnd = -Infinity;
  const walk = (node: StepTreeVM): void => {
    for (const c of node.children) {
      total += 1;
      const st = c.node.step.status;
      if (FAILED.has(st)) failed += 1;
      if (RUNNING.has(st)) running = true;
      walk(c);
      const s = new Date(c.node.step.started_at ?? '').getTime();
      const f = new Date(c.node.step.finished_at ?? '').getTime();
      if (Number.isFinite(s)) minStart = Math.min(minStart, s);
      if (Number.isFinite(f)) maxEnd = Math.max(maxEnd, f);
    }
  };
  walk(vm);
  const span =
    Number.isFinite(minStart) && Number.isFinite(maxEnd) && maxEnd >= minStart
      ? durationText(new Date(minStart).toISOString(), new Date(maxEnd).toISOString())
      : null;
  return { total, failed, running, span };
}

// 默认展开：子树里有运行中或失败环节（失败要看得见，对标 ZCode「异常态可见性」取向，
// 但失败在扁鹊是终态留痕——保持展开让红色链条直达，不藏进摘要行）。
function defaultOpen(vm: StepTreeVM): boolean {
  const st = subtreeStats(vm);
  return st.running || st.failed > 0;
}

function SubtreeSummary({ vm, onOpen, groupLabel }: { vm: StepTreeVM; onOpen: () => void; groupLabel?: string }) {
  const st = subtreeStats(vm);
  return (
    <button type="button" className="tree-subtree-summary" onClick={onOpen} aria-expanded={false}>
      <span className="thought-caret" aria-hidden="true" />
      {groupLabel ? `${groupLabel} · ${vm.children.length} 个子环节` : `${vm.children.length} 个子环节`}
      {st.failed > 0 && <span style={{ color: '#ff4d4f' }}> · {st.failed} 失败</span>}
      {st.running && <span style={{ color: 'var(--fn-color-brand)' }}> · 进行中</span>}
      {st.span && <span> · 耗时 {st.span}</span>}
      <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
        展开
      </Typography.Text>
    </button>
  );
}

// 并行组标题回填（stepId → 组名）：流式侧 assemble 把同深度并行子步骤合成 step-group
// （专家会诊/巡检采集/通用评估勘探），树里它们只是父环节的 children——不回填的话
// 「这批是并行会诊、不是串行三步」这层语义在树视图彻底消失。
export type GroupTitleOf = (stepId: number) => string | undefined;

function TreeCard({
  vm,
  groupTitleOf,
  findIndexOf,
}: {
  vm: StepTreeVM;
  groupTitleOf?: GroupTitleOf;
  findIndexOf?: Map<number, number>;
}) {
  const node = vm.node;
  const s = node.step;
  const duration = durationText(node.step.started_at, node.step.finished_at);
  const agentName = useExpertNames();
  const hasChildren = vm.children.length > 0;
  const key = s.id;
  const open = subtreeOpen.has(key) ? subtreeOpen.get(key)! : defaultOpen(vm);
  const toggle = () => {
    subtreeOpen.set(key, !open);
    setTick((t) => t + 1);
  };
  const [tick, setTick] = useState(0);
  void tick;

  const groupMembers = vm.children.filter((c) => groupTitleOf?.(c.node.step.id));
  const groupLabel =
    groupMembers.length >= 2 && groupTitleOf ? groupTitleOf(groupMembers[0].node.step.id) : undefined;

  return (
    <Card
      size="small"
      style={{ borderLeft: `3px solid ${stepTone(s.status).color}`, marginBottom: 8 }}
      styles={{ body: { padding: '8px 12px' } }}
    >
      <Space direction="vertical" size={4} style={{ width: '100%' }}>
        <Space wrap size={6}>
          <b style={{ fontSize: 13 }} title={s.agent_slug || undefined}>
            {s.agent_slug ? agentName(s.agent_slug) : s.step_type}
          </b>
          <StepStatusTag status={s.status} />
          {duration && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              耗时 {duration}
            </Typography.Text>
          )}
          {node.usage && (node.usage.prompt > 0 || node.usage.completion > 0 || node.usage.calls > 0) && (
            <Tag style={{ marginRight: 0 }} icon={<ThunderboltOutlined />} className="mono">
              {formatTokens(node.usage.prompt)}+{formatTokens(node.usage.completion)} tok · {node.usage.calls} 次调用
              {node.usage.costUsd !== undefined && node.usage.costUsd > 0 && ` · ≈$${node.usage.costUsd.toFixed(4)}`}
            </Tag>
          )}
          {node.observations.length > 0 && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              观测 {node.observations.length} 条
            </Typography.Text>
          )}
        </Space>
        {s.error && (
          <Typography.Text type="danger" style={{ fontSize: 12 }}>
            {s.error}
          </Typography.Text>
        )}
        {node.observations.length > 0 && (
          <Collapse
            size="small"
            items={[
              {
                key: 'obs',
                label: `执行过程（${node.observations.length}）`,
                children: <RoundFeed items={node.observations} roundUsage={node.roundUsage} />,
              },
            ]}
          />
        )}
        {/* 真流式内嵌：本环节正在生成时活输出跟随在观测面之后（桶 step 归属过滤，非本环节零渲染） */}
        {RUNNING.has(s.status) && <LiveOutputStream stepId={s.id} />}
        {hasChildren &&
          (open ? (
            <div className="tree-children">
              <button type="button" className="tree-subtree-summary" onClick={toggle} aria-expanded>
                <span className="thought-caret open" aria-hidden="true" />
                子环节（{vm.children.length}）{envelopeDurationText(collectSteps(vm)) && ` · 耗时 ${envelopeDurationText(collectSteps(vm))}`}
                <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
                  收起
                </Typography.Text>
              </button>
              {groupLabel && (
                <div className="tree-group-title">
                  <span className="tree-group-name">{groupLabel}</span>
                  <span className="tree-group-count">{groupMembers.length} 个并行环节</span>
                </div>
              )}
              {vm.children.map((c) => (
                // data-find=⌘F 锚点（序由调用方给的 Map 决定，与树形查找文本同源；
                // 未订阅查找时 Map 缺席 → 属性不落地，DOM 形态不变）
                <div key={c.node.step.id} data-find={findIndexOf?.get(c.node.step.id)}>
                  <TreeCard vm={c} groupTitleOf={groupTitleOf} findIndexOf={findIndexOf} />
                </div>
              ))}
            </div>
          ) : (
            <SubtreeSummary vm={vm} onOpen={toggle} groupLabel={groupLabel} />
          ))}
      </Space>
    </Card>
  );
}

function collectSteps(vm: StepTreeVM): { step: { started_at?: string | null; finished_at?: string | null } }[] {
  const out: { step: { started_at?: string | null; finished_at?: string | null } }[] = [];
  const walk = (node: StepTreeVM): void => {
    for (const c of node.children) {
      out.push({ step: c.node.step });
      walk(c);
    }
  };
  walk(vm);
  return out;
}

export function StepTree({
  roots,
  groupTitleOf,
  findIndexOf,
}: {
  roots: StepTreeVM[];
  groupTitleOf?: GroupTitleOf;
  findIndexOf?: Map<number, number>;
}) {
  if (roots.length === 0) {
    return <Empty description="暂无环节：等待编排推进或详情回包" style={{ marginTop: 48 }} />;
  }
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
      {roots.map((r) => (
        <div key={r.node.step.id} data-find={findIndexOf?.get(r.node.step.id)}>
          <TreeCard vm={r} groupTitleOf={groupTitleOf} findIndexOf={findIndexOf} />
        </div>
      ))}
    </div>
  );
}
