// 审批卡：批准/驳回 + L4 双确认短语 + 截止倒计时 + 方案详情结构化渲染。
// 决策成功后拉全量视图回写 store；L4 首次批准仍 pending 时提示二次确认。
import { App as AntApp, Badge, Button, Card, Collapse, Input, Space, Tag, Tooltip, Typography } from 'antd';
import { DesktopOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as approvalsApi from '../../api/approvals';
import { operator } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { ApprovalView } from '../../types/api';
import { PlanReportView } from './PlanReportView';
import { RiskTag } from '../shared/RiskTag';

const STATUS_VIEW: Record<string, { color: 'warning' | 'success' | 'error' | 'default'; text: string }> = {
  pending: { color: 'warning', text: '待审批' },
  approved: { color: 'success', text: '已批准' },
  rejected: { color: 'error', text: '已驳回' },
  expired: { color: 'default', text: '已超时（deny by default）' },
  cancelled: { color: 'default', text: '已取消' },
};

function useCountdown(expiresAt: string, active: boolean): number | null {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active || !expiresAt) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [active, expiresAt]);
  if (!expiresAt) return null;
  const remain = (new Date(expiresAt).getTime() - now) / 1000;
  return Number.isFinite(remain) ? Math.max(0, Math.floor(remain)) : null;
}

export function ApprovalCard({ approval: a, onDecided }: { approval: ApprovalView; onDecided?: (fresh: ApprovalView) => void }) {
  const { message } = AntApp.useApp();
  const upsertApproval = useSessionStore((s) => s.upsertApproval);
  const sessionHost = useSessionStore((s) => s.session?.host || '');
  const [phrase, setPhrase] = useState('');
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const l4 = a.risk_level >= 4;
  const pending = a.status === 'pending';
  const remainSec = useCountdown(a.expires_at, pending);

  const act = async (decision: 'approved' | 'rejected') => {
    setBusy(true);
    try {
      await approvalsApi.decide(a.approval_id, decision, operator(), phrase, note.trim());
      const fresh = await approvalsApi.getApproval(a.approval_id);
      upsertApproval(fresh);
      onDecided?.(fresh); // 宿主列表即时收敛（审批中心行状态不 waits 轮询）
      if (decision === 'approved' && fresh.status === 'pending') {
        message.info('L4 首次确认已受理：请再次点击批准并携带确认短语，完成二次确认');
      } else {
        setPhrase('');
        setNote('');
        message.success(decision === 'approved' ? '已批准' : '已驳回');
      }
    } catch (e) {
      message.error(e instanceof Error ? e.message : '决策失败');
    } finally {
      setBusy(false);
    }
  };

  const st = STATUS_VIEW[a.status] ?? { color: 'default' as const, text: a.status };
  const urgent = remainSec !== null && remainSec < 60;

  const collapseItems = [
    a.plan_report && {
      key: 'plan',
      label: '方案详情（plan_report）',
      children: <PlanReportView raw={a.plan_report} />,
    },
    // llm_risk_assessment 即 change-control 风控 agent 的 protocol.Report，结构化渲染；异常形态回退原文
    a.llm_risk_assessment && {
      key: 'assessment',
      label: 'LLM 风险评估',
      children: <PlanReportView raw={a.llm_risk_assessment} />,
    },
  ].filter(Boolean) as { key: string; label: string; children: React.ReactNode }[];

  return (
    <Card size="small" style={{ borderColor: pending ? '#d48806' : undefined }}>
      <Space direction="vertical" style={{ width: '100%' }} size={6}>
        <Space wrap size={6}>
          <Badge status={st.color as 'warning'} text={<b>{st.text}</b>} />
          <RiskTag level={a.risk_level} />
          {a.request_type && <Tag style={{ marginRight: 0 }}>{a.request_type}</Tag>}
          {sessionHost && (
            <Tag icon={<DesktopOutlined />} color="gold" style={{ marginRight: 0 }}>
              将在 {sessionHost} 执行
            </Tag>
          )}
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            <Typography.Text copyable={{ tooltips: ['复制审批单号', '已复制'] }} className="mono">
              {a.approval_id}
            </Typography.Text>
            {pending && remainSec !== null && (
              <>
                {' · 截止 '}
                <span style={{ color: urgent ? '#ff4d4f' : undefined }}>
                  剩余 {Math.floor(remainSec / 60)}:{String(remainSec % 60).padStart(2, '0')}
                </span>
              </>
            )}
          </Typography.Text>
        </Space>
        {pending && l4 && (
          <Typography.Text type="warning" style={{ fontSize: 12 }}>
            L4 高危变更需双确认：输入短语「确认执行 {a.request_type}」后批准，并再次批准完成二次确认
          </Typography.Text>
        )}
        {pending && (
          <>
            <Input.TextArea
              placeholder="备注（可选，随决策记录）"
              value={note}
              onChange={(e) => setNote(e.target.value)}
              autoSize={{ minRows: 1, maxRows: 3 }}
            />
            <Space.Compact style={{ width: '100%' }}>
              {l4 && (
                <Input
                  placeholder={`确认执行 ${a.request_type}`}
                  value={phrase}
                  onChange={(e) => setPhrase(e.target.value)}
                  style={{ maxWidth: 320 }}
                />
              )}
              <Button danger type="primary" loading={busy} onClick={() => void act('approved')}>
                {l4 ? (a.l4_first_at ? '批准（第二次·需短语）' : '批准（第一次）') : '批准'}
              </Button>
              <Button loading={busy} onClick={() => void act('rejected')}>
                驳回
              </Button>
            </Space.Compact>
          </>
        )}
        {!pending && a.decided_by && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {a.decided_by === 'system_policy' ? (
              <Tooltip title="操作审计门策略代批（auto/full 模式矩阵放行）：审批单/凭据与人工决策同一语义">
                <Tag color="blue" style={{ marginRight: 4 }}>
                  系统代批
                </Tag>
              </Tooltip>
            ) : (
              <>决策人：{a.decided_by}</>
            )}
            {a.decided_at && Number.isNaN(new Date(a.decided_at).getTime())
              ? ''
              : ` · 决策时间：${new Date(a.decided_at!).toLocaleString()}`}
            {a.decision_note ? ` · 备注：${a.decision_note}` : ''}
          </Typography.Text>
        )}
        {collapseItems.length > 0 && <Collapse size="small" items={collapseItems} />}
      </Space>
    </Card>
  );
}
