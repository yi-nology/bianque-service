// 历史轮报告抽屉（批次一百五十 B）：多轮持续对话的 final_report 只保留最新轮，此前
// 历史轮报告在页面上「消失」——本组件从 sessionStore.steps 重建各轮报告清单（带报告
// 的 succeeded 环节，seq 升序），抽屉内逐份 Markdown 渲染。单轮不显示（报告卡已覆盖）。
import { useState } from 'react';
import { Button, Drawer, Empty, Typography } from 'antd';
import { HistoryOutlined } from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import Markdown from '../timeline/Markdown';
import { parsePlanReport } from '../../utils/planReport';

export function HistoryReportsButton() {
  const steps = useSessionStore((s) => s.steps);
  const [open, setOpen] = useState(false);
  const [current, setCurrent] = useState(0);

  // 有报告的顶层环节（子环节报告随父轮上下文，不单列）；seq 升序=时间序。
  // 顶层判定用 parent_step_id=0——引擎深度约定 1=顶层/2=子步、全仓无人建 depth=0，
  // 旧写法 (depth??0)===0 恒假：本按钮自批次一百五十 B 落地起从未对真实会话显形
  // （sess-1007-fqw8ks8r 实弹：两轮报告俱全却无入口）。
  const rounds = steps
    .filter((st) => (st.report ?? '').trim() !== '' && !st.parent_step_id)
    .sort((a, b) => a.id - b.id);
  if (rounds.length < 2) return null;

  const idx = Math.min(Math.max(current, 0), rounds.length - 1);
  const step = rounds[idx];
  // step.report = protocol.Report JSON 串 → 本地镜像 Go Render 的极简 markdown
  //（结论/方案/证据要点；轮次历史回看够用，不做全字段复刻）。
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

  return (
    <>
      <Button size="small" icon={<HistoryOutlined />} onClick={() => setOpen(true)}>
        历史报告（{rounds.length}）
      </Button>
      <Drawer
        title="历史轮报告"
        open={open}
        onClose={() => setOpen(false)}
        width="min(760px, 94vw)"
        destroyOnClose
      >
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginBottom: 12 }}>
          {rounds.map((r, i) => (
            <Button
              key={r.id}
              size="small"
              type={i === idx ? 'primary' : 'default'}
              onClick={() => setCurrent(i)}
            >
              第 {i + 1} 轮 · {r.agent_slug.replace(/^.*\//, '')}
            </Button>
          ))}
        </div>
        {rounds.length === 0 ? (
          <Empty description="无历史报告" />
        ) : (
          <div style={{ maxHeight: '72vh', overflowY: 'auto' }}>
            <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 8 }}>
              {step.agent_slug} · {step.finished_at?.slice(0, 19).replace('T', ' ')}
            </Typography.Text>
            <Markdown text={reportText} />
          </div>
        )}
      </Drawer>
    </>
  );
}
