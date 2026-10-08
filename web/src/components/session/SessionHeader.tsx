// 会话元信息条：状态 + 标题 + case_id / 入口 / 主机 + LLM 用量摘要（token 栏）。
// 用量 = displayUsage(事件账本, 服务端账本)：两源各自精确，取 max 不相加（相加会把
// "REST 详情 + SSE 全量回放"重复计费，实弹出现过 2× 翻倍）。
import { App as AntApp, Badge, Button, Drawer, Popconfirm, Tag, Tooltip, Typography } from 'antd';
import { DesktopOutlined, DeploymentUnitOutlined, DatabaseOutlined, QuestionCircleOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { ShareButton } from './ShareButton';
import { useState } from 'react';
import type { SessionView } from '../../types/api';
import type { WireEvent } from '../../types/domain';
import { useSessionStore } from '../../store/sessionStore';
import { useAuthStore } from '../../store/authStore';
import { useAssetNav } from '../../store/assetNavStore';
import { displayUsage, formatTokens } from '../../utils/usage';
import { policyModePlain } from '../../utils/vocab';
import { distillSession, type SkillDraftView } from '../../api/inventory';
import { compactSession } from '../../api/sessions';
import { RunbookDrawer } from '../skills/RunbookDrawer';
import { SessionStatusTag } from '../shared/StatusTag';
import { ConnectionChip } from '../shared/ConnectionChip';
import { BianquePulse } from '../shared/BianqueMark';
import { ChainTopologyButton } from '../chains/ChainTopologyButton';
import { SessionControls } from './SessionControls';
import { ContextCompositionBar } from './ContextCompositionBar';
import { BrainView } from './BrainView';
import { HistoryReportsButton } from './HistoryReportsButton';
import { errMsg } from '../../api/client';

// 大脑入口失败红点色（与 utils/brain STATUS_COLORS.error 同值——错误色单源在那边）
const STATUS_RED = '#ff4d4f';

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

// 记忆面（批次三十六，对标 ZCode /compact）：跨轮结论压缩摘要 + 近轮结论保留数。
// 无折叠材料（首轮/单轮会话）不渲染——没东西可折，按钮纯属噪音。点击=手动压缩
// （无视阈值强制折叠一轮）；running/waiting_approval 禁用（与编排并发会竞写压缩面）。
function MemoryTag({ session, readonly = false }: { session: SessionView; readonly?: boolean }) {
  const retryDetail = useSessionStore((s) => s.retryDetail);
  const { message } = AntApp.useApp();
  const pendings = session.memory_pendings ?? 0;
  if (!session.memory_summary && pendings === 0) return null;
  const busy = readonly || session.status === 'running' || session.status === 'waiting_approval';
  const tip = (
    <div style={{ maxWidth: 320 }}>
      <div>多轮诊断的历史结论会折叠为摘要、连同近几轮原文进入模型上下文（详情见时间线「历史已压缩」卡）。</div>
      {session.memory_summary && (
        <div className="mono" style={{ marginTop: 6, whiteSpace: 'pre-wrap' }}>
          【摘要】{session.memory_summary}
        </div>
      )}
      {pendings > 0 && (
        <div className="mono" style={{ marginTop: 4 }}>
          保留近 {pendings} 轮结论原文
        </div>
      )}
      {!busy && <div style={{ marginTop: 6, color: 'var(--text-secondary)' }}>点击标签立即压缩</div>}
    </div>
  );
  return (
    <Popconfirm
      title="立即压缩跨轮记忆？"
      description="把保留的历史结论折叠为摘要（起一个只读核验环节，历史原文保留最近一轮）"
      okText="压缩"
      cancelText="取消"
      disabled={busy}
      onConfirm={() =>
        compactSession(session.session_id)
          .then((r) => {
            if (r.compacted) message.success('已压缩跨轮记忆');
            else message.info('暂无待压缩的新内容');
            retryDetail();
          })
          .catch((e) => message.error(errMsg(e, '压缩失败')))
      }
    >
      <Tooltip title={tip}>
        <Tag icon={<DatabaseOutlined />} color="cyan" style={{ cursor: busy ? 'default' : 'pointer' }} className="mono">
          记忆{pendings > 0 && ` · ${pendings} 轮`}
        </Tag>
      </Tooltip>
    </Popconfirm>
  );
}

export function SessionHeader({ session, readonly = false }: { session: SessionView; readonly?: boolean }) {
  const needsReview = useSessionStore((s) => s.needsReview);
  const connected = useSessionStore((s) => s.connected);
  const role = useAuthStore((s) => s.role);
  const { message } = AntApp.useApp();
  const [distilling, setDistilling] = useState(false);
  const [draft, setDraft] = useState<SkillDraftView | null>(null);
  const canDistill = session.status === 'succeeded';
  // 患者画像入口（批次二百二十）：记忆档案页是 adminOnly 面——入口仅 admin 且非分享
  // 只读形态渲染（分享页访客点进登录墙是坏体验）；目标未确认（host/cluster 均空）不渲染。
  const subjectProfileTarget = session.cluster ? `cluster:${session.cluster}` : session.host ? `host:${session.host}` : '';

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
          ) : session.target_pending ? (
            // 目标待确认（意图驱动创建反问轮中）：如实显示待确认，不冒认缺省 localhost。
            <Tooltip title="诊断目标待确认：系统正在会话里向你确认目标（本机/远程主机/K8s 集群），回答后此处显示实际目标">
              <Tag icon={<QuestionCircleOutlined />} color="orange" style={{ cursor: 'default' }}>
                目标待确认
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
          {!readonly && role === 'admin' && subjectProfileTarget && (
            <Tooltip title="查看该目标的患者画像：历史事实卡综合的病史档案（记忆档案页）">
              <Button
                size="small"
                type="link"
                style={{ padding: 0, fontSize: 12 }}
                onClick={() => {
                  // SPA 显式通道（批次二百二十一追加二）：store 递锚点+切视图，与 hash
                  // 翻译/挂载时序解耦；URL 只落干净的记忆页地址（不带 subject 参数）。
                  const [kind, subject] = subjectProfileTarget.split(':') as ['host' | 'cluster', string];
                  useAssetNav.getState().openSubjectPage(kind, subject);
                  window.location.hash = '#/memory';
                }}
              >
                画像
              </Button>
            </Tooltip>
          )}
          {session.pinned_expert && (
              <Tooltip title="会话绑定该专家：你的追问直接交给它处理（不再每轮重新分诊）；话题超出其领域时自动改派更合适的专家">
                <Tag color="geekblue" style={{ cursor: 'default' }} className="mono">
                  {/* 状态化文案（批次一百五十七）：终态显示「已结束」——「已完成」会话旁
                      常驻「处理中」曾造成进行中的误读 */}
                  {session.pinned_expert.split('/').pop()}
                  {['succeeded', 'failed', 'cancelled', 'timed_out'].includes(session.status) ? ' 已结束' : ' 处理中'}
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
          {(session.conv_mode === 'quick' || session.conv_mode === 'deep' || session.conv_mode === 'general' || session.conv_mode === 'explore') && (
            <Tooltip
              title={
                session.conv_mode === 'quick'
                  ? '快速咨询模式：跳过分诊直派问答专家（可在输入框下方模式切换器改回）'
                  : session.conv_mode === 'deep'
                    ? '深度诊断模式：绑定链>绑定专家>强制故障链（可在输入框下方模式切换器改回）'
                    : session.conv_mode === 'general'
                      ? '通用任务模式：锁通用轨只读顾问，跨域配置/内容/评估（可在输入框下方模式切换器改回）'
                      : '探索巡检模式：多域只读体检（可在输入框下方模式切换器改回）'
              }
            >
              <Tag color={session.conv_mode === 'quick' ? 'cyan' : session.conv_mode === 'deep' ? 'purple' : session.conv_mode === 'general' ? 'geekblue' : 'gold'} style={{ cursor: 'default' }}>
                {session.conv_mode === 'quick' ? '快答模式' : session.conv_mode === 'deep' ? '深诊模式' : session.conv_mode === 'general' ? '通用模式' : '探索模式'}
              </Tag>
            </Tooltip>
          )}
          <MemoryTag session={session} readonly={readonly} />
          <div style={{ flex: 1 }} />
          {/* 只读分享页不渲染任何操作面（队列/速答/设目标/分享/提炼/链拓扑）：匿名点了只会 401 */}
          {!readonly && (
            <>
              <SessionControls session={session} />
              <ShareButton session={session} />
            </>
          )}
          {!readonly && canDistill && (
            <Tooltip title="把本次会话提炼为可复用的 Runbook 技能草稿">
              <Button size="small" loading={distilling} onClick={doDistill}>
                提炼 Runbook
              </Button>
            </Tooltip>
          )}
          {!readonly && <ChainTopologyButton session={session} />}
          <BrainButton />
          <HistoryReportsButton />
        </div>
        <div className="session-topbar-meta">
          {/* 断连指示放次行元信息首位：不挤主行行动按钮群，出现/消失不再推移「提炼/链拓扑」 */}
          {!connected && <ConnectionChip />}
          <Typography.Text code copyable={{ tooltips: ['复制 case_id', '已复制'] }} className="mono" style={{ fontSize: 11 }}>
            {session.case_id}
          </Typography.Text>
          {!session.host && !session.cluster && <span>主机 —</span>}
          <TokenBar session={session} />
          <ContextCompositionBar />
        </div>
      </div>
      <RunbookDrawer open={!!draft} draft={draft} onClose={() => setDraft(null)} />
    </>
  );
}

// 诊断大脑入口（批次一百三十五）：会话级观测台抽屉——9 脑区活跃度+回放 scrubber，
// 纯前端从事件窗派生（含历史会话回放）。分享只读页同享（只读面无操作项，观测本就只读）。
// 一百五十二：失败会话入口挂红点（排障第一入口）；详情条目 onJump 先关抽屉再按
// data-jump 锚点定位滚动高亮（事件卡缺位时回退 step 锚点；双缺=事件在折叠轮内，静默）。
function BrainButton() {
  const [open, setOpen] = useState(false);
  const failed = useSessionStore((s) => s.session?.status === 'failed');
  const jumpToEvent = (ev: WireEvent) => {
    setOpen(false);
    window.setTimeout(() => {
      const stepEl =
        ev.step_id !== undefined ? document.querySelector(`[data-jump="step-${ev.step_id}"]`) : null;
      const el = document.querySelector(`[data-jump="ev-${ev.id}"]`) ?? stepEl;
      if (!el) return;
      el.scrollIntoView({ block: 'center', behavior: 'smooth' });
      el.classList.add('find-flash');
      window.setTimeout(() => el.classList.remove('find-flash'), 1200);
    }, 320); // 抽屉关闭动画（~300ms）结束后再定位，免容器收起吞掉滚动
  };
  return (
    <>
      <Tooltip title={failed ? '诊断大脑：本会话失败——点开看哪个脑区出的事' : '诊断大脑：会话事件的脑区活跃度观测与回放'}>
        <Badge dot={failed} color={STATUS_RED} offset={[-4, 2]}>
          <Button size="small" icon={<ThunderboltOutlined />} onClick={() => setOpen(true)}>
            大脑
          </Button>
        </Badge>
      </Tooltip>
      <Drawer
        title="诊断大脑"
        open={open}
        onClose={() => setOpen(false)}
        width="min(920px, 94vw)"
        destroyOnClose
      >
        <BrainView onJump={jumpToEvent} />
      </Drawer>
    </>
  );
}
