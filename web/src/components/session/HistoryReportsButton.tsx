// 历史轮报告抽屉（批次一百五十 B）：多轮持续对话的 final_report 只保留最新轮，此前
// 历史轮报告在页面上「消失」——本组件从 sessionStore.steps 重建各轮报告清单（带报告
// 的 succeeded 环节，seq 升序），抽屉内逐份 Markdown 渲染。单轮不显示（报告卡已覆盖）。
//
// 批次623：入口收进会话头「更多」菜单；抽屉本体抽成受控组件（HistoryReportsDrawer），
// 头部自己持开合态。文案从「第 N 轮」改为「报告 N」——原写法把「有报告的顶层环节」
// 说成「轮」，多环节轮次会让计数与用户心智对不上（6 轮出现 7 份的实弹）。
import { useEffect, useRef, useState } from 'react';
import { Button, Drawer, Empty, Space, Typography } from 'antd';
import { HistoryOutlined, LeftOutlined, RightOutlined } from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import Markdown from '../timeline/Markdown';
import { parsePlanReport } from '../../utils/planReport';
import type { StepView } from '../../types/api';

export function historyReportSteps(steps: StepView[]): StepView[] {
  // 有报告的顶层环节（子环节报告随父轮上下文，不单列）；seq 升序=时间序。
  // 顶层判定用 parent_step_id=0——引擎深度约定 1=顶层/2=子步、全仓无人建 depth=0，
  // 旧写法 (depth??0)===0 恒假：本按钮自批次一百五十 B 落地起从未对真实会话显形
  // （sess-1007-fqw8ks8r 实弹：两轮报告俱全却无入口）。
  return steps
    .filter((st) => (st.report ?? '').trim() !== '' && !st.parent_step_id)
    .sort((a, b) => a.id - b.id);
}

function reportTextOf(step: StepView): string {
  let reportText = step.report ?? '';
  try {
    const parsed = parsePlanReport(JSON.parse(step.report!));
    if (parsed) {
      const parts = [`**结论**：${parsed.conclusion || '（无）'}`];
      if (parsed.summary) parts.push(`**小结**：${parsed.summary}`);
      const planSteps = (parsed as { steps?: string[] }).steps;
      if (planSteps?.length) parts.push(`**方案与步骤**：\n${planSteps.map((st: string, i: number) => `${i + 1}. ${st}`).join('\n')}`);
      if (parsed.needs_followup?.length) parts.push(`**待跟进**：${parsed.needs_followup.join('；')}`);
      reportText = parts.join('\n\n');
    }
  } catch {
    /* 非 JSON：原样渲染 */
  }
  return reportText;
}

// 受控抽屉：会话头「更多」菜单与旧按钮共用同一份内容。
export function HistoryReportsDrawer({ steps, open, onClose }: { steps: StepView[]; open: boolean; onClose: () => void }) {
  const rounds = historyReportSteps(steps);
  const [current, setCurrent] = useState(0);
  const idx = Math.min(Math.max(current, 0), Math.max(rounds.length - 1, 0));
  const step = rounds[idx];
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const go = (d: number) => setCurrent((c) => Math.min(Math.max(c + d, 0), rounds.length - 1));

  // 翻到另一份报告时回顶：长报告滚到中段再切换，新内容会从半截开始（批次623）。
  useEffect(() => {
    if (bodyRef.current) bodyRef.current.scrollTop = 0;
  }, [idx]);

  // ←/→ 翻报告（抽屉打开时）：多份报告逐份对照时不必抬鼠标。
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowLeft') { e.preventDefault(); go(-1); }
      if (e.key === 'ArrowRight') { e.preventDefault(); go(1); }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, rounds.length]);

  return (
    <Drawer
      title="历史轮报告"
      open={open}
      onClose={onClose}
      width="min(760px, 94vw)"
      destroyOnClose
    >
      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginBottom: 12, alignItems: 'center' }}>
        {rounds.map((r, i) => (
          <Button
            key={r.id}
            size="small"
            type={i === idx ? 'primary' : 'default'}
            onClick={() => setCurrent(i)}
          >
            报告 {i + 1} · {r.agent_slug.replace(/^.*\//, '')}
          </Button>
        ))}
        {rounds.length > 1 && (
          <Space size={2} style={{ marginLeft: 'auto' }}>
            <Button size="small" icon={<LeftOutlined />} aria-label="上一份报告" disabled={idx === 0} onClick={() => go(-1)} />
            <Button size="small" icon={<RightOutlined />} aria-label="下一份报告" disabled={idx >= rounds.length - 1} onClick={() => go(1)} />
          </Space>
        )}
      </div>
      {!step ? (
        <Empty description="无历史报告" />
      ) : (
        <div ref={bodyRef} style={{ maxHeight: '72vh', overflowY: 'auto' }}>
          <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 8 }}>
            {step.agent_slug} · {step.finished_at?.slice(0, 19).replace('T', ' ')}
          </Typography.Text>
          <Markdown text={reportTextOf(step)} />
        </div>
      )}
    </Drawer>
  );
}

export function HistoryReportsButton() {
  const steps = useSessionStore((s) => s.steps);
  const [open, setOpen] = useState(false);
  const rounds = historyReportSteps(steps);
  if (rounds.length < 2) return null;

  return (
    <>
      <Button size="small" icon={<HistoryOutlined />} onClick={() => setOpen(true)}>
        历史报告（{rounds.length}）
      </Button>
      <HistoryReportsDrawer steps={steps} open={open} onClose={() => setOpen(false)} />
    </>
  );
}