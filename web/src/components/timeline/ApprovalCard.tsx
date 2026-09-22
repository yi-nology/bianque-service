// 审批卡：批准/驳回 + L4 双确认短语 + 截止倒计时 + 方案详情结构化渲染。
// 决策成功后拉全量视图回写 store；L4 首次批准仍 pending 时提示二次确认。
import { App as AntApp, Badge, Button, Card, Checkbox, Collapse, Input, Space, Tag, Tooltip, Typography } from 'antd';
import { fmtDateTime } from '../../utils/datetime';
import { DesktopOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as approvalsApi from '../../api/approvals';
import { createFeedback } from '../../api/feedback';
import { operator, errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { ApprovalView } from '../../types/api';
import { PlanReportView } from './PlanReportView';
import { RiskTag } from '../shared/RiskTag';
import { APPROVAL_STATUS_VIEW } from '../shared/StatusTag';
import { requestTypePlain } from '../../utils/vocab';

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
  // 会话同类授权（批次五十一）：批准时可授「本会话同类不再确认」；L4 永不授予
  const [grantScope, setGrantScope] = useState(false);
  const [fbGiven, setFbGiven] = useState<'helpful' | 'issue' | null>(null);
  const [fbBusy, setFbBusy] = useState(false);
  const l4 = a.risk_level >= 4;
  const pending = a.status === 'pending';
  const remainSec = useCountdown(a.expires_at, pending);

  const act = async (decision: 'approved' | 'rejected') => {
    setBusy(true);
    try {
      const scope = decision === 'approved' && grantScope && !l4 ? 'session_same' : '';
      await approvalsApi.decide(a.approval_id, decision, operator(), phrase, note.trim(), scope);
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
      message.error(errMsg(e, '决策失败'));
    } finally {
      setBusy(false);
    }
  };

  const st = APPROVAL_STATUS_VIEW[a.status] ?? { color: 'default', long: a.status };
  const urgent = remainSec !== null && remainSec < 60;

  const collapseItems = [
    a.plan_report && {
      key: 'plan',
      label: '方案详情',
      children: <PlanReportView raw={a.plan_report} />,
    },
    // llm_risk_assessment 即 change-control 风控 agent 的 protocol.Report，结构化渲染；异常形态回退原文
    a.llm_risk_assessment && {
      key: 'assessment',
      label: '风险复核意见',
      children: <PlanReportView raw={a.llm_risk_assessment} />,
    },
  ].filter(Boolean) as { key: string; label: string; children: React.ReactNode }[];

  return (
    <Card size="small" style={{ borderColor: pending ? '#d48806' : undefined }}>
      <Space direction="vertical" style={{ width: '100%' }} size={6}>
        <Space wrap size={6}>
          <Badge status={st.color as 'warning'} text={<b>{st.long}</b>} />
          <RiskTag level={a.risk_level} />
          {/* 人话化展示位；原值留 Tooltip 与 L4 短语（后端按原值校验，短语原样不动） */}
          {a.request_type && (
            <Tooltip title={a.request_type}>
              <Tag style={{ marginRight: 0 }}>{requestTypePlain(a.request_type)}</Tag>
            </Tooltip>
          )}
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
            高危操作需两步确认：先输入短语「确认执行 {a.request_type}」点批准，再点一次批准生效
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
            {!l4 && (
              <Checkbox
                checked={grantScope}
                onChange={(e) => setGrantScope(e.target.checked)}
                style={{ fontSize: 12, marginBottom: 4 }}
              >
                本会话同类方案不再确认
              </Checkbox>
            )}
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
              <Tooltip title={a.decision_note?.includes('session_grant') ? '会话同类授权自动放行（操作者此前批准过同类方案）' : '按会话执行方式自动批准（低风险放行），与人工决策同等留痕'}>
                <Tag color="blue" style={{ marginRight: 4 }}>
                  系统自动批准
                </Tag>
              </Tooltip>
            ) : (
              <>决策人：{a.decided_by}</>
            )}
            {a.decided_at && Number.isNaN(new Date(a.decided_at).getTime())
              ? ''
              : ` · 决策时间：${fmtDateTime(a.decided_at)}`}
            {a.decision_note ? ` · 备注：${a.decision_note}` : ''}
          </Typography.Text>
        )}
        {collapseItems.length > 0 && <Collapse size="small" items={collapseItems} />}
        {/* 诊断质量反馈（批次四十七）：终态报告一键提交，匿名可提交 */}
        {!pending && fbGiven === null && (
          <Space size={6} style={{ marginTop: 6 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>这份报告对你有帮助吗？</Typography.Text>
            <Button size="small" disabled={fbBusy} onClick={() => {
              setFbBusy(true);
              void createFeedback(a.session_id || useSessionStore.getState().session?.session_id || '', 'helpful')
                .then(() => { setFbGiven('helpful'); message.success('感谢反馈'); })
                .catch((e) => message.error(errMsg(e, '提交失败')))
                .finally(() => setFbBusy(false));
            }}>👍 有帮助</Button>
            <Button size="small" disabled={fbBusy} onClick={() => {
              setFbBusy(true);
              void createFeedback(a.session_id || useSessionStore.getState().session?.session_id || '', 'issue', '结论依据不足')
                .then(() => { setFbGiven('issue'); message.success('反馈已留档'); })
                .catch((e) => message.error(errMsg(e, '提交失败')))
                .finally(() => setFbBusy(false));
            }}>✎ 有问题</Button>
          </Space>
        )}
      </Space>
    </Card>
  );
}
