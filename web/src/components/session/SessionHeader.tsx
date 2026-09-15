// 会话元信息条：状态 + 标题 + case_id / 入口 / 主机 + LLM 用量摘要（token 栏）。
// 用量 = displayUsage(事件账本, 服务端账本)：两源各自精确，取 max 不相加（相加会把
// "REST 详情 + SSE 全量回放"重复计费，实弹出现过 2× 翻倍）。
import { App as AntApp, Button, Space, Tag, Tooltip, Typography } from 'antd';
import { DesktopOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useState } from 'react';
import type { SessionView } from '../../types/api';
import { useSessionStore } from '../../store/sessionStore';
import { displayUsage, formatTokens } from '../../utils/usage';
import { distillSession, type SkillDraftResult } from '../../api/inventory';
import { RunbookDrawer } from '../skills/RunbookDrawer';
import { SessionStatusTag } from '../shared/StatusTag';
import { BianquePulse } from '../shared/BianqueMark';

function TokenBar({ session }: { session: SessionView }) {
  const events = useSessionStore((s) => s.usage);
  const server = useSessionStore((s) => s.serverUsage);
  const usage = displayUsage(events, server);
  const total = usage.promptTokens + usage.completionTokens;
  if (usage.llmCalls === 0 && session.llm_calls === 0) return null;

  const agents = Object.entries(usage.byAgent);
  const models = Object.entries(usage.byModel);
  const cachedLabel =
    usage.cachedTokens > 0
      ? `缓存命中 ${formatTokens(usage.cachedTokens)}（${Math.round((usage.cachedTokens / Math.max(usage.promptTokens, 1)) * 100)}%）`
      : null;
  const tip = (
    <div style={{ maxHeight: 240, overflowY: 'auto', minWidth: 200 }}>
      <div className="mono">
        prompt {formatTokens(usage.promptTokens)} · completion {formatTokens(usage.completionTokens)}
        {cachedLabel && <div>{cachedLabel}</div>}
      </div>
      {usage.costUsd > 0 && <div className="mono" style={{ marginTop: 4 }}>成本 ≈ ${usage.costUsd.toFixed(4)}</div>}
      {models.length > 1 && (
        <div style={{ marginTop: 6 }}>
          <div style={{ color: 'var(--text-secondary)' }}>按模型</div>
          {models.map(([model, u]) => (
            <div key={model} className="mono">
              {model}: {formatTokens(u.prompt)}+{formatTokens(u.completion)} tok × {u.calls}
            </div>
          ))}
        </div>
      )}
      <div style={{ marginTop: 6 }}>
        <div style={{ color: 'var(--text-secondary)' }}>按环节</div>
        {agents.map(([agent, u]) => (
          <div key={agent} className="mono">
            {agent}: {formatTokens(u.prompt)}+{formatTokens(u.completion)} tok × {u.calls}
          </div>
        ))}
      </div>
    </div>
  );
  return (
    <Tooltip title={tip} styles={{ root: { maxWidth: 340 } }}>
      <Tag icon={<ThunderboltOutlined />} className="mono" style={{ cursor: 'default' }}>
        {formatTokens(total)} tok · {usage.llmCalls} 次调用
        {usage.costUsd > 0 && ` · ≈$${usage.costUsd < 0.01 ? usage.costUsd.toFixed(4) : usage.costUsd.toFixed(2)}`}
      </Tag>
    </Tooltip>
  );
}

export function SessionHeader({ session }: { session: SessionView }) {
  const needsReview = useSessionStore((s) => s.needsReview);
  const { message } = AntApp.useApp();
  const [distilling, setDistilling] = useState(false);
  const [draft, setDraft] = useState<SkillDraftResult | null>(null);
  const canDistill = session.status === 'succeeded';

  // 提炼入口：仅 succeeded 会话可触发；草稿拉回后由 RunbookDrawer 展示确认入库。
  const doDistill = () => {
    setDistilling(true);
    void distillSession(session.session_id)
      .then(setDraft)
      .catch((e) => message.error(e instanceof Error ? e.message : '提炼失败'))
      .finally(() => setDistilling(false));
  };

  return (
    <>
      <div style={{ padding: '10px 16px', borderBottom: '1px solid var(--border)' }}>
        <Space wrap>
          <SessionStatusTag status={session.status} />
          {needsReview && (
            <Tooltip title="链路存在失败/降级环节，或处置验证低置信：方案已执行，结果需人工复核后再采信">
              <Tag color="orange" style={{ cursor: 'default' }}>
                待人工复核
              </Tag>
            </Tooltip>
          )}
          {session.status === 'running' && (
            <Tooltip title="任务在诊 · 事件实时推送中">
              <BianquePulse />
            </Tooltip>
          )}
          <b>{session.title || session.case_id}</b>
          {session.host && (
            <Tooltip title="目标主机：采集与执行命令的作用机器（localhost = bianque 服务本机）">
              <Tag icon={<DesktopOutlined />} color="gold" style={{ cursor: 'default' }} className="mono">
                {session.host}
              </Tag>
            </Tooltip>
          )}
          {session.pinned_expert && (
            <Tooltip title="会话绑定该专家：域内追问粘性直派（不再逐轮重新路由），话题出域自动改派并更新绑定，决策树可见 pinned 层">
              <Tag color="geekblue" style={{ cursor: 'default' }} className="mono">
                绑定 {session.pinned_expert.split('/').pop()}
              </Tag>
            </Tooltip>
          )}
          {session.policy_mode && session.policy_mode !== 'confirm' && (
            <Tooltip title="执行策略模式（创建时定死，运行中不可变更）：决定执行类方案由系统代批还是人工审批；灾难命令与 L4 双确认任何模式不豁免">
              <Tag color={session.policy_mode === 'auto' ? 'gold' : session.policy_mode === 'plan' ? 'purple' : 'red'} style={{ cursor: 'default' }}>
                {session.policy_mode === 'auto' ? '自动执行' : session.policy_mode === 'plan' ? '计划模式' : '完全访问'}
              </Tag>
            </Tooltip>
          )}
          <TokenBar session={session} />
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            <Typography.Text code copyable={{ tooltips: ['复制 case_id', '已复制'] }} className="mono" style={{ fontSize: 11 }}>
              {session.case_id}
            </Typography.Text>{' '}
            · 入口 {session.entry}
            {!session.host && ' · 主机 —'}
          </Typography.Text>
          {canDistill && (
            <Tooltip title="把本次会话提炼为可复用的 Runbook 技能草稿">
              <Button size="small" loading={distilling} onClick={doDistill}>
                提炼 Runbook
              </Button>
            </Tooltip>
          )}
        </Space>
      </div>
      <RunbookDrawer open={!!draft} draft={draft} onClose={() => setDraft(null)} />
    </>
  );
}
