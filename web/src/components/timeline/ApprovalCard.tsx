// 审批卡：批准/驳回 + L4 双确认短语 + 截止倒计时 + 方案详情结构化渲染。
// 决策成功后拉全量视图回写 store；L4 首次批准仍 pending 时提示二次确认。
import { App as AntApp, Badge, Button, Card, Collapse, Input, Radio, Space, Tag, Tooltip, Typography } from 'antd';
import { fmtDateTime } from '../../utils/datetime';
import { DesktopOutlined } from '@ant-design/icons';
import { memo, useState } from 'react';
import * as approvalsApi from '../../api/approvals';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { ApprovalView } from '../../types/api';
import { PlanReportView } from './PlanReportView';
import { RiskTag } from '../shared/RiskTag';
import { APPROVAL_STATUS_VIEW } from '../shared/StatusTag';
import { requestTypePlain } from '../../utils/vocab';
import { FeedbackBlock } from '../shared/FeedbackBlock';
import { useNow } from '../../hooks/useNow';

function useCountdown(expiresAt: string, active: boolean): number | null {
  const now = useNow(active && !!expiresAt);
  if (!expiresAt) return null;
  const remain = (new Date(expiresAt).getTime() - now) / 1000;
  return Number.isFinite(remain) ? Math.max(0, Math.floor(remain)) : null;
}

export const ApprovalCard = memo(function ApprovalCard({ approval: a, onDecided, readonly = false }: { approval: ApprovalView; onDecided?: (fresh: ApprovalView) => void; readonly?: boolean }) {
  const { message } = AntApp.useApp();
  const upsertApproval = useSessionStore((s) => s.upsertApproval);
  const sessionHost = useSessionStore((s) => s.session?.host || '');
  const [phrase, setPhrase] = useState('');
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  // 会话授权三档（批次五十一同类 + 批次八十一全放行，对标 Octop HITL）：ask=每次
  // 确认（缺省）/ same=本会话同类不再确认 / all=本会话全部放行；L4 永不授予（隐藏选择）。
  const [grantMode, setGrantMode] = useState<'ask' | 'same' | 'all'>('ask');
  const l4 = a.risk_level >= 4;
  const pending = a.status === 'pending';
  const remainSec = useCountdown(a.expires_at, pending);

  const act = async (decision: 'approved' | 'rejected') => {
    setBusy(true);
    try {
      const scope = decision === 'approved' && !l4 && grantMode !== 'ask' ? (grantMode === 'same' ? 'session_same' : 'session_all') : '';
      await approvalsApi.decide(a.approval_id, decision, phrase, note.trim(), scope);
      let fresh: ApprovalView;
      try {
        fresh = await approvalsApi.getApproval(a.approval_id);
      } catch {
        // 决策已生效，仅视图回读失败（评审 P2）：不得误报「决策失败」诱发重复决策。
        message.success(decision === 'approved' ? '已批准（视图刷新失败，稍后自动对齐）' : '已驳回（视图刷新失败，稍后自动对齐）');
        return;
      }
      upsertApproval(fresh);
      onDecided?.(fresh); // 宿主列表即时收敛（审批中心行状态不 waits 轮询）
      if (decision === 'approved' && fresh.status === 'pending') {
        message.info('L4 首次确认已受理：请再次点击批准并携带确认短语，完成二次确认');
      } else {
        setPhrase('');
        setNote('');
        setGrantMode('ask');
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
        {pending && l4 && !readonly && (
          <Typography.Text type="warning" style={{ fontSize: 12 }}>
            高危操作需两步确认：先输入短语「确认执行 {a.request_type}」点批准，再点一次批准生效
          </Typography.Text>
        )}
        {pending && readonly && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            分享视图为只读：审批请在控制台的会话内进行
          </Typography.Text>
        )}
        {pending && !readonly && (
          <>
            <Input.TextArea
              placeholder="备注（可选，随决策记录）"
              value={note}
              onChange={(e) => setNote(e.target.value)}
              autoSize={{ minRows: 1, maxRows: 3 }}
            />
            {!l4 && (
              <Radio.Group
                size="small"
                value={grantMode}
                onChange={(e) => setGrantMode(e.target.value)}
                style={{ fontSize: 12, marginBottom: 4 }}
              >
                <Radio.Button value="ask">每次确认</Radio.Button>
                <Radio.Button value="same">同类免确认</Radio.Button>
                <Radio.Button value="all">全部放行</Radio.Button>
              </Radio.Group>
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
              {/* 色彩语义与全站对齐（评审 P1）：主色=批准、红=驳回——此前红色主按钮
                  吸睛，急性子用户按「红=拒」直觉误点即放行高危变更。 */}
              <Button type="primary" loading={busy} onClick={() => void act('approved')}>
                {l4 ? (a.l4_first_at ? '批准（第二次·需短语）' : '批准（第一次）') : '批准'}
              </Button>
              <Button danger loading={busy} onClick={() => void act('rejected')}>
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
        {/* 诊断质量反馈（批次四十七）：终态报告一键提交，匿名可提交（快捷档：问题固定备注直提） */}
        {!pending && (
          <FeedbackBlock
            sessionId={a.session_id || useSessionStore.getState().session?.session_id || ''}
            issuePreset="结论依据不足"
          />
        )}
      </Space>
    </Card>
  );
});
