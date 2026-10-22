// 提问卡（批次二百五十一 ask_user，spec 2026-10-09-dialog-zcode-alignment §2）：
// 运行中专家发起的结构化提问——ZCode AskUserQuestion 形态、扁鹊预算纪律：卡片带
// 倒计时，超窗未答自动按专家声明的假设继续（不无限等待）。管道与审批单同族
// （bq_approval request_type=ask_user），回答走既有 decide 通道（note=答案文本）。
// 分享只读态展示问题与结局不给按钮；pending 态由 EventTimeline 折叠保护/定位闪烁
// 免费继承（待响应卡族单源）。
import { App as AntApp, Badge, Button, Card, Input, Space, Tag, Tooltip, Typography } from 'antd';
import { memo, useState } from 'react';
import * as approvalsApi from '../../api/approvals';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { ApprovalView } from '../../types/api';
import { APPROVAL_STATUS_VIEW } from '../shared/StatusTag';
import { fmtDateTime } from '../../utils/datetime';
import { useNow } from '../../hooks/useNow';

interface AskPayload {
  kind?: string;
  question?: string;
  options?: string[];
  assumption?: string;
  text_render?: string;
}

// plan_report 字符串直读（载荷形态=AskUserSubmit 钉死；解析失败回落 text_render/原文，
// 问题可见性优先于选项形态——「展示层兜底」纪律同报告净化批）。
function parseAsk(planReport?: string): AskPayload {
  if (!planReport) return {};
  try {
    const p = JSON.parse(planReport) as AskPayload;
    if (p && typeof p === 'object' && (p.question || p.text_render)) return p;
  } catch {
    /* fallthrough */
  }
  return { question: planReport };
}

export const QuestionCard = memo(function QuestionCard({ approval: a, readonly = false }: { approval: ApprovalView; readonly?: boolean }) {
  const { message } = AntApp.useApp();
  const upsertApproval = useSessionStore((s) => s.upsertApproval);
  const payload = parseAsk(a.plan_report);
  const pending = a.status === 'pending';
  const [busy, setBusy] = useState(false);
  const [freeText, setFreeText] = useState('');
  const [customOpen, setCustomOpen] = useState(false);
  const now = useNow(pending && !!a.expires_at);
  const remainSec = pending && a.expires_at
    ? Math.max(0, Math.floor((new Date(a.expires_at).getTime() - now) / 1000))
    : null;

  const answer = async (decision: 'approved' | 'rejected', note: string) => {
    setBusy(true);
    try {
      await approvalsApi.decide(a.approval_id, decision, '', note);
      try {
        upsertApproval(await approvalsApi.getApproval(a.approval_id));
      } catch {
        // 回答已生效，仅视图回读失败（同 ApprovalCard 纪律）：不误报失败诱发重复提交。
        message.success('已回答（视图刷新失败，稍后自动对齐）');
        return;
      }
      message.success(decision === 'approved' ? '已回答，专家继续' : '已跳过，专家将按声明假设继续');
    } catch (e) {
      message.error(errMsg(e, '回答失败'));
    } finally {
      setBusy(false);
    }
  };

  const st = APPROVAL_STATUS_VIEW[a.status] ?? { color: 'default', long: a.status };
  const fallback = payload.assumption
    ? `专家已按声明假设继续：${payload.assumption}`
    : '专家已按自行判断继续';

  return (
    <Card size="small" style={{ borderColor: pending ? '#d48806' : undefined }}>
      <Space direction="vertical" style={{ width: '100%' }} size={6}>
        <Space wrap size={6}>
          <Badge status={st.color as 'warning'} text={<b>{st.long}</b>} />
          <Tag color="purple" style={{ marginRight: 0 }}>向你提问</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            <Typography.Text copyable={{ tooltips: ['复制提问单号', '已复制'] }} className="mono">
              {a.approval_id}
            </Typography.Text>
            {pending && remainSec !== null && (
              <>
                {' · 剩余 '}
                <span style={{ color: remainSec < 60 ? '#ff4d4f' : undefined }}>
                  {Math.floor(remainSec / 60)}:{String(remainSec % 60).padStart(2, '0')}
                </span>
                （超窗按假设继续，不会无限等待）
              </>
            )}
          </Typography.Text>
        </Space>
        <Typography.Paragraph style={{ marginBottom: 0 }} strong>
          {payload.question || payload.text_render || '（提问载荷缺失）'}
        </Typography.Paragraph>
        {pending && !readonly && (
          <Space direction="vertical" style={{ width: '100%' }} size={4}>
            {(payload.options ?? []).map((opt, i) => (
              <Button key={i} size="small" block loading={busy} onClick={() => void answer('approved', opt)}>
                {i + 1}. {opt}
              </Button>
            ))}
            {customOpen ? (
              <Space.Compact style={{ width: '100%' }}>
                <Input
                  placeholder="自由回答（回车提交）"
                  value={freeText}
                  onChange={(e) => setFreeText(e.target.value)}
                  onPressEnter={() => freeText.trim() && void answer('approved', freeText.trim())}
                  autoFocus
                />
                <Button type="primary" loading={busy} disabled={!freeText.trim()} onClick={() => void answer('approved', freeText.trim())}>
                  回答
                </Button>
              </Space.Compact>
            ) : (
              <Button size="small" type="link" style={{ padding: 0 }} onClick={() => setCustomOpen(true)}>
                其他回答…
              </Button>
            )}
            <Button size="small" type="text" danger loading={busy} onClick={() => void answer('rejected', '')}>
              跳过（按假设继续）
            </Button>
          </Space>
        )}
        {pending && readonly && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            分享视图为只读：回答请在控制台的会话内进行
          </Typography.Text>
        )}
        {!pending && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {a.status === 'approved' && (
              <>
                回答：{a.decision_note || '（空）'}
                {a.decided_by ? ` · 回答人：${a.decided_by}` : ''}
                {a.decided_at && !Number.isNaN(new Date(a.decided_at).getTime()) ? ` · ${fmtDateTime(a.decided_at)}` : ''}
              </>
            )}
            {a.status === 'rejected' && `用户跳过回答——${fallback}`}
            {a.status === 'expired' && (
              <Tooltip title="提问窗超时是设计行为：诊断会话轮内预算有界，等待不可无限">
                <span>超窗未答——{fallback}</span>
              </Tooltip>
            )}
            {a.status === 'cancelled' && '提问已取消'}
          </Typography.Text>
        )}
      </Space>
    </Card>
  );
});
