// 会话元信息条：状态 + 标题 + case_id / 入口 / 主机 + LLM 用量摘要（token 栏）。
// 用量 = displayUsage(事件账本, 服务端账本)：两源各自精确，取 max 不相加（相加会把
// "REST 详情 + SSE 全量回放"重复计费，实弹出现过 2× 翻倍）。
import { App as AntApp, Badge, Button, Tag, Tooltip, Typography } from 'antd';
import { DesktopOutlined, DeploymentUnitOutlined } from '@ant-design/icons';
import { ShareButton } from './ShareButton';
import { useState } from 'react';
import type { SessionView } from '../../types/api';
import { useSessionStore } from '../../store/sessionStore';
import { displayUsage, formatTokens } from '../../utils/usage';
import { entryPlain, policyModePlain } from '../../utils/vocab';
import { distillSession, type SkillDraftResult } from '../../api/inventory';
import { RunbookDrawer } from '../skills/RunbookDrawer';
import { SessionStatusTag } from '../shared/StatusTag';
import { BianquePulse } from '../shared/BianqueMark';
import { ChainTopologyButton } from '../chains/ChainTopologyButton';
import { SessionControls } from './SessionControls';
import { errMsg } from '../../api/client';

// 用量弱化为次行悬浮项（spec 2026-09-19-console-workbench-simplify）：默认只占一个次级
// 文本位，prompt/completion/缓存/按模型/按环节/成本明细全部留在悬浮层。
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
      {usage.reasoningTokens > 0 && <div className="mono">推理 token {formatTokens(usage.reasoningTokens)}</div>}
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
            {agent}: {formatTokens(u.prompt)}+{formatTokens(u.completion)}
            {(u.reasoning ?? 0) > 0 && ` (推理 ${formatTokens(u.reasoning ?? 0)})`} tok × {u.calls}
          </div>
        ))}
      </div>
    </div>
  );
  return (
    <Tooltip title={tip} styles={{ root: { maxWidth: 340 } }}>
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11, cursor: 'default', whiteSpace: 'nowrap' }}>
        ⚡ {formatTokens(total)} tok{usage.costUsd > 0 && ` · ≈$${usage.costUsd < 0.01 ? usage.costUsd.toFixed(4) : usage.costUsd.toFixed(2)}`}
      </Typography.Text>
    </Tooltip>
  );
}

export function SessionHeader({ session }: { session: SessionView }) {
  const needsReview = useSessionStore((s) => s.needsReview);
  const connected = useSessionStore((s) => s.connected);
  const { message } = AntApp.useApp();
  const [distilling, setDistilling] = useState(false);
  const [draft, setDraft] = useState<SkillDraftResult | null>(null);
  const canDistill = session.status === 'succeeded';

  // 提炼入口：仅 succeeded 会话可触发；草稿拉回后由 RunbookDrawer 展示确认入库。
  const doDistill = () => {
    setDistilling(true);
    void distillSession(session.session_id)
      .then(setDraft)
      .catch((e) => message.error(errMsg(e, '提炼失败')))
      .finally(() => setDistilling(false));
  };

  return (
    <>
      <div className="session-topbar">
        <div className="session-topbar-main">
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
          <b className="session-topbar-title">{session.title || session.case_id}</b>
          {session.cluster ? (
            <Tooltip title="K8s 诊断目标集群（kubeconfig 凭证名）：经 k8sgpt 面做集群只读诊断">
              <Tag icon={<DeploymentUnitOutlined />} color="geekblue" style={{ cursor: 'default' }} className="mono">
                K8s·{session.cluster}
              </Tag>
            </Tooltip>
          ) : (
            session.host && (
              <Tooltip title="目标主机：采集与执行命令的作用机器（localhost = bianque 服务本机）">
                <Tag icon={<DesktopOutlined />} color="gold" style={{ cursor: 'default' }} className="mono">
                  {session.host}
                </Tag>
              </Tooltip>
            )
          )}
          {session.pinned_expert && (
              <Tooltip title="会话绑定该专家：你的追问直接交给它处理（不再每轮重新分诊）；话题超出其领域时自动改派更合适的专家">
                <Tag color="geekblue" style={{ cursor: 'default' }} className="mono">
                  {session.pinned_expert.split('/').pop()} 处理中
                </Tag>
              </Tooltip>
          )}
          {session.policy_mode && session.policy_mode !== 'confirm' && (
            <Tooltip title={`执行策略（创建时定死，运行中不可变更）：${policyModePlain(session.policy_mode)?.detail ?? ''}；灾难命令黑名单与 L4 双确认任何模式不豁免`}>
              <Tag color={session.policy_mode === 'auto' ? 'gold' : session.policy_mode === 'plan' ? 'purple' : 'red'} style={{ cursor: 'default' }}>
                {policyModePlain(session.policy_mode)?.label ?? session.policy_mode}
              </Tag>
            </Tooltip>
          )}
          <div style={{ flex: 1 }} />
          <SessionControls session={session} />
          <ShareButton session={session} />
          {!connected && (
            <Tooltip title="实时推送未连接，正在自动重试；期间新事件由轮询补齐，不影响使用">
              <Badge status="error" text="连接断开" style={{ fontSize: 12 }} />
            </Tooltip>
          )}
          {canDistill && (
            <Tooltip title="把本次会话提炼为可复用的 Runbook 技能草稿">
              <Button size="small" loading={distilling} onClick={doDistill}>
                提炼 Runbook
              </Button>
            </Tooltip>
          )}
          <ChainTopologyButton session={session} />
        </div>
        <div className="session-topbar-meta">
          <Typography.Text code copyable={{ tooltips: ['复制 case_id', '已复制'] }} className="mono" style={{ fontSize: 11 }}>
            {session.case_id}
          </Typography.Text>
          <span>入口 {entryPlain(session.entry, '—')}</span>
          {!session.host && <span>主机 —</span>}
          <TokenBar session={session} />
        </div>
      </div>
      <RunbookDrawer open={!!draft} draft={draft} onClose={() => setDraft(null)} />
    </>
  );
}
