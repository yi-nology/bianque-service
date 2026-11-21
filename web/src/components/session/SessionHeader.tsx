// 会话元信息条：状态 + 标题 + case_id / 入口 / 主机 + LLM 用量摘要（token 栏）。
// 用量 = displayUsage(事件账本, 服务端账本)：两源各自精确，取 max 不相加（相加会把
// "REST 详情 + SSE 全量回放"重复计费，实弹出现过 2× 翻倍）。
import { App as AntApp, Badge, Button, Drawer, Dropdown, Input, Modal, Popconfirm, Popover, Spin, Tag, Tooltip, Typography } from 'antd';
import type { MenuProps } from 'antd';
import {
  ApartmentOutlined, ControlOutlined, DatabaseOutlined, DesktopOutlined, DeploymentUnitOutlined,
  EllipsisOutlined, ForkOutlined, HistoryOutlined, QuestionCircleOutlined, RobotOutlined,
  SettingOutlined, ShareAltOutlined, ThunderboltOutlined,
} from '@ant-design/icons';
import { useSessionShare } from './ShareButton';
import { useEffect, useState } from 'react';
import type { SessionView } from '../../types/api';
import type { WireEvent } from '../../types/domain';
import { useSessionStore } from '../../store/sessionStore';
import { SessionElapsedChip } from './SessionElapsedChip';
import { useAuthStore } from '../../store/authStore';
import { useAssetNav } from '../../store/assetNavStore';
import { useExpertsStore } from '../../store/expertsStore';
import { costVerdict, displayUsage, formatTokens } from '../../utils/usage';
import { isTerminalStatus } from '../../utils/sessionStatus';
import { expertFallbackName, useExpertNames } from '../../hooks/useExpertNames';
import { distillSession, type SkillDraftView } from '../../api/inventory';
import { compactSession, forkSession, setSessionInstruction, setSessionTeam } from '../../api/sessions';
import { getExpertSoul, type ExpertSoulView } from '../../api/experts';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import { Select } from 'antd';
import { RunbookDrawer } from '../skills/RunbookDrawer';
import { SessionStatusTag } from '../shared/StatusTag';
import { ConnectionChip, UnknownEventsChip } from '../shared/ConnectionChip';
import { BianquePulse } from '../shared/BianqueMark';
import { ChainTopologyDrawer } from '../chains/ChainTopologyDrawer';
import { chainSlugOf } from '../../utils/chainRuntime';
import { GoalControl, QueueControl } from './SessionControls';
import { BrainView } from './BrainView';
import { HistoryReportsDrawer, historyReportSteps } from './HistoryReportsButton';
import { useWorkbenchStore } from '../../store/workbenchStore';
import { errMsg } from '../../api/client';

// 大脑入口失败红点色（与 utils/brain STATUS_COLORS.error 同值——错误色单源在那边）
const STATUS_RED = '#ff4d4f';

// 用量弱化为次行悬浮项（spec 2026-09-19-console-workbench-simplify）：默认只占一个次级
// 文本位，prompt/completion/缓存/按模型/按环节/成本明细全部留在悬浮层。
function TokenBar({ session }: { session: SessionView }) {
  const events = useSessionStore((s) => s.metrics.usage);
  const server = useSessionStore((s) => s.serverUsage);
  const usage = displayUsage(events, server);
  // 成本口径四态：priced/unpriced/free/unknown（utils/usage.ts 的 costVerdict）。
  // 「没配价」与「免费」必须分开：运维显式配 0 单价的免费模型不是账目缺口，
  // 混报成「未配置定价」会让运维白跑一趟去补价表（台账 §8.17.6 #3）。
  const verdict = costVerdict(events, server);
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
      {/* 成本：token 用了但成本是 0，多半是「模型单价没配」而不是真的免费。
          静默隐藏会让运维以为没花钱；显式说明才能让人去补价表（设置 → LLM）。
          四态而非两态：priced/unpriced/free/unknown——「免费」（运维显式配 0 单价）
          是明确意图，报成「未配置定价」是误报；unknown 是判据不全，不能硬猜。 */}
      {verdict === 'priced' ? (
        <div className="mono" style={{ marginTop: 4 }}>
          成本 ≈ ${usage.costUsd.toFixed(4)}
          {usage.unpricedCalls > 0 && `（另有 ${usage.unpricedCalls} 次调用未配价，未计入）`}
        </div>
      ) : verdict === 'unpriced' ? (
        <div
          className="mono"
          style={{ marginTop: 4 }}
          title="模型单价未配置：token 已消耗但成本记 0。到「设置 → LLM」按模型名精确填入输入/输出单价后即显示真实成本"
        >
          成本：未配置定价（{usage.unpricedCalls} 次调用缺单价，成本暂记 0）
        </div>
      ) : verdict === 'free' ? (
        <div
          className="mono"
          style={{ marginTop: 4 }}
          title="模型单价被显式配为 0（免费模型）——这是明确意图，不是账目缺口"
        >
          成本 $0（模型单价配为 0）
        </div>
      ) : usage.promptTokens > 0 ? (
        <div
          className="mono"
          style={{ marginTop: 4 }}
          title="未取得逐次调用的计价信息（服务端汇总列不带单价信号）——无法判定是「免费」还是「没配价」"
        >
          成本：未知（未取得计价信息）
        </div>
      ) : null}
      {usage.reasoningTokens > 0 && <div className="mono">推理 token {formatTokens(usage.reasoningTokens)}</div>}
      {models.length > 1 && (
        <div style={{ marginTop: 6 }}>
          <div style={{ color: 'var(--text-secondary)' }}>按模型</div>
          {models.map(([model, u]) => (
            <div key={model} className="mono">
              {model}: {formatTokens(u.prompt)}+{formatTokens(u.completion)} tok × {u.calls}
              {(u.unpricedCalls ?? 0) > 0 && ' · 未配价'}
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

// TeamTag 会话团队标签（批次二百四十前端面）：挂团会话显示归属（本队成员可只读查看
// 的共享语义显形）；admin 点开可挂/摘/换团（属主守卫在服务层）。未挂团仅 admin 渲染
//「+ 团队」弱入口（创建时未选团的补挂通道，常态零噪音）。
function TeamTag({ session, readonly }: { session: SessionView; readonly?: boolean }) {
  const retryDetail = useSessionStore((s) => s.retryDetail);
  const role = useAuthStore((s) => s.role);
  const isAdmin = role === 'admin';
  const teams = useTeamInfos(true);
  const { message } = AntApp.useApp();
  const attached = session.team_slug || '';
  // 属主亦可挂/摘（后端 CanManage=属主或 admin；非 admin 须本队成员——服务层守卫）
  const me = useAuthStore.getState().identity;
  const canManage = !readonly && (isAdmin || (me !== '' && me === session.owner));
  if (!attached && !canManage) return null;
  const change = (slug: string) => {
    void setSessionTeam(session.session_id, slug)
      .then(() => {
        message.success(slug ? `已挂团队 ${slug}` : '已摘除团队');
        retryDetail();
      })
      .catch((e) => message.error(errMsg(e, '团队操作失败')));
  };
  return (
    <Popover
      trigger="click"
      placement="bottomLeft"
      content={
        <div style={{ minWidth: 240 }}>
          {canManage ? (
            <>
              <Select
                style={{ width: '100%' }}
                placeholder="选择团队（清空=摘除）"
                allowClear
                value={attached || undefined}
                options={toTeamOptions(teams)}
                onChange={(v) => change(v || '')}
              />
              <Typography.Paragraph type="secondary" style={{ fontSize: 11, marginTop: 6, marginBottom: 0 }}>
                挂团后本队成员可只读查看本会话与诊断产出；摘除恢复私有。
              </Typography.Paragraph>
            </>
          ) : (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              团队共享会话：本队成员只读可见。
            </Typography.Text>
          )}
        </div>
      }
    >
      <Tooltip title={attached ? `团队作用域：${attached}（本队成员共享只读）` : '挂到团队：本队成员可只读查看'}>
        <Tag icon={<DeploymentUnitOutlined />} color="purple" style={{ cursor: 'pointer' }} className="mono">
          {attached ? `团队·${attached}` : '+ 团队'}
        </Tag>
      </Tooltip>
    </Popover>
  );
}

export function SessionHeader({ session, readonly = false }: { session: SessionView; readonly?: boolean }) {
  const needsReview = useSessionStore((s) => s.needsReview);
  const connected = useSessionStore((s) => s.connected);
  const headerSteps = useSessionStore((s) => s.steps);
  const role = useAuthStore((s) => s.role);
  const { message, modal } = AntApp.useApp();
  const [distilling, setDistilling] = useState(false);
  const [draft, setDraft] = useState<SkillDraftView | null>(null);
  const [instrOpen, setInstrOpen] = useState(false);
  // 批次623 信息架构：分享/历史报告/链拓扑/工作台/分叉收进「更多」——主行只留
  // 队列/目标/大脑三个高频入口（此前 9 个按钮在 1024 宽折 4 行、占视口 23%）。
  const share = useSessionShare(session);
  const historyCount = historyReportSteps(headerSteps).length;
  const [historyOpen, setHistoryOpen] = useState(false);
  const [chainOpen, setChainOpen] = useState(false);
  const chainSlug = chainSlugOf(session);
  const workbenchOpen = useWorkbenchStore((s) => s.open);
  const toggleWorkbench = useWorkbenchStore((s) => s.toggle);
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

  // 分叉（原 ForkButton 的 Popconfirm 改走全局 modal.confirm）：从下拉菜单触发时
  // 不再依赖菜单内按钮锚点（下拉收起会把 Popconfirm 一起带走）。
  const doFork = () => {
    modal.confirm({
      title: '分叉当前会话？',
      content: '将开出一条新会话承接原会话上下文；新会话归属你，并会消耗额度。',
      okText: '确认分叉',
      cancelText: '取消',
      onOk: () =>
        forkSession(session.session_id)
          .then((r) => {
            message.success('已分叉为新会话');
            // 回调里不能调 hook ⇒ 取 store 快照跳新会话（useSessionStore.getState()）。
            useSessionStore.getState().selectSession(r.session_id);
          })
          .catch((e) => message.error(errMsg(e, '分叉失败'))),
    });
  };

  // 「更多」菜单（批次623）：低频但有用的动作收进来，主行只留高频入口。
  const moreItems: MenuProps['items'] = [
    { key: 'share', icon: <ShareAltOutlined />, label: '分享会话', disabled: share.busy },
    ...(canDistill ? [{ key: 'distill', icon: <ThunderboltOutlined />, label: distilling ? '提炼中…' : '提炼 Runbook', disabled: distilling }] : []),
    ...(chainSlug ? [{ key: 'chain', icon: <ApartmentOutlined />, label: '链拓扑' }] : []),
    { type: 'divider' },
    { key: 'workbench', icon: <ControlOutlined />, label: workbenchOpen ? '关闭工作台' : '工作台' },
    { key: 'fork', icon: <ForkOutlined />, label: '分叉会话' },
  ];

  return (
    <>
      <div className="session-topbar">
        <div className="session-topbar-main">
          <SessionStatusTag status={session.status} />
          {session.status === 'running' && (
            <Tooltip title="任务在诊 · 事件实时推送中">
              <BianquePulse />
            </Tooltip>
          )}
          {/* 耗时构成（批次四百四十七）：端到端 = 执行 + 审批等待——只显示总耗时会把
              「人工审批的 7 分钟」误读成「平台慢 8 分钟」（台账 §2.3）。 */}
          <SessionElapsedChip />
          <b className="session-topbar-title">{session.title || session.case_id}</b>
          {/* 主行只留高频会话操作（批次623）：队列/设目标/历史报告/大脑 + 更多。
              低频动作（分享/提炼/链拓扑/工作台/分叉）收进「更多」——1024 宽下
              9 个按钮折 4 行、顶栏吃掉视口 23% 的实弹即由此而来。 */}
          {!readonly && (
            <>
              <QueueControl sessionID={session.session_id} />
              <GoalControl session={session} />
              {historyCount >= 2 && (
                <Tooltip title="查看历史轮报告（抽屉内 ←/→ 翻页）">
                  <Button size="small" icon={<HistoryOutlined />} onClick={() => setHistoryOpen(true)}>
                    历史报告（{historyCount}）
                  </Button>
                </Tooltip>
              )}
            </>
          )}
          <BrainButton />
          {!readonly ? (
            <Dropdown
              trigger={['click']}
              menu={{
                items: moreItems,
                onClick: ({ key }) => {
                  if (key === 'share') share.openShare();
                  else if (key === 'distill') doDistill();
                  else if (key === 'chain') setChainOpen(true);
                  else if (key === 'workbench') toggleWorkbench();
                  else if (key === 'fork') doFork();
                },
              }}
            >
              <Button size="small" icon={<EllipsisOutlined />} aria-label="更多操作">
                更多
              </Button>
            </Dropdown>
          ) : (
            historyCount >= 2 && (
              <Button size="small" icon={<HistoryOutlined />} onClick={() => setHistoryOpen(true)}>
                历史报告（{historyCount}）
              </Button>
            )
          )}
        </div>
        <div className="session-topbar-meta">
          {/* 断连指示放次行元信息首位：不挤主行行动按钮群，出现/消失不再推移「提炼/链拓扑」 */}
          {!connected && <ConnectionChip />}
          <UnknownEventsChip />
          {/* 目标身份（批次623 从主行下移）：host/cluster 属「身份类元信息」，与标题
              争主行宽度只会让标题更早截断；待确认态同样归此。 */}
          {session.cluster ? (
            <Tooltip title="K8s 诊断目标集群（kubeconfig 凭证名）：经 k8sgpt 面做集群只读诊断">
              <Tag icon={<DeploymentUnitOutlined />} color="geekblue" style={{ cursor: 'default' }} className="mono">
                K8s·{session.cluster}
              </Tag>
            </Tooltip>
          ) : session.target_pending && !isTerminalStatus(session.status) ? (
            // 目标待确认（意图驱动创建反问轮中）：如实显示待确认，不冒认缺省 localhost。
            // 终端态隐徽标（批次二百六十一显示契约）：target_pending 是后续轮路由的潜伏
            // 位（后端保留），终态会话没有正在向用户索取的目标——问候/概念类直答轮报告
            // 已声明「不涉及主机」还挂待确认自相矛盾（实弹 sess-1010-akyekwwv）。
            <Tooltip title="诊断目标待确认：系统正在会话里向你确认目标（本机/远程主机/K8s 集群），回答后此处显示实际目标">
              <Tag icon={<QuestionCircleOutlined />} color="orange" style={{ cursor: 'default' }}>
                目标待确认
              </Tag>
            </Tooltip>
          ) : (
            session.host && (
              // 批六四四（用户指认）：单机自诊场景 "localhost" 是连接地址不合场景语义，
              // 显示「本机」；远程主机/K8s 集群照旧（目标事实在远程场景是关键信息）。
              <Tooltip title={`目标主机：采集与执行命令的作用机器（${session.host === 'localhost' ? '本机 = bianque 服务所在机器' : session.host}）`}>
                <Tag icon={<DesktopOutlined />} color="gold" style={{ cursor: 'default' }} className={session.host === 'localhost' ? undefined : 'mono'}>
                  {session.host === 'localhost' ? '本机' : session.host}
                </Tag>
              </Tooltip>
            )
          )}
          {/* 身份类徽标下移到次行（octop ChatTitleBar 对标：主行只留「状态 + 标题 + 目标」，
              身份/策略/模式/记忆等归次行元信息）——主行此前塞了 8 个徽标 + 6 个按钮，
              一屏里标题被挤成一小条（实弹截图）。 */}
          {needsReview && (
            <Tooltip title="链路存在失败/降级环节，或处置验证低置信：方案已执行，结果需人工复核后再采信">
              <Tag color="orange" style={{ cursor: 'default' }}>
                待人工复核
              </Tag>
            </Tooltip>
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
          <AnswererTag session={session} readonly={readonly} onEditInstruction={() => setInstrOpen(true)} />
          <InstructionTag session={session} readonly={readonly} onEdit={() => setInstrOpen(true)} />
          <TeamTag session={session} readonly={readonly} />
          {/* 执行策略/对话模式徽标（批次623 移除）：输入台动作行已逐轮显示同一组值
              （「智能分诊 · 低风险自动执行」），头部重复一遍 = 同一事实两处维护。 */}
          <MemoryTag session={session} readonly={readonly} />
          <Typography.Text code copyable={{ tooltips: ['复制 case_id', '已复制'] }} className="mono" style={{ fontSize: 11 }}>
            {session.case_id}
          </Typography.Text>
          {!session.host && !session.cluster && <span>主机 —</span>}
          <TokenBar session={session} />
          {/* ⚠️ 上下文构成条已从会话头移除（批次四百七十一）：
              缺陷本体：它与**输入台右端的窗口环**构成纯重复——
              ① 环的 Popover 弹的就是同一个 ContextUsagePanel（逐字相同，实测），
                 信息是头部条的**严格超集**（段位构成 + 字数 + 占比 + 窗口压力 + 基线）；
              ② 头部条旁的「窗口 N%」文字与环心的数字**是同一个值**（实弹都是 4%）。
              ⇒ 两处显示同一个数字、点开是同一块面板 ⇒ 头部那份纯属冗余，
                 且它占会话头次行 209px、把 case_id/token 等元信息往右挤。
              ⇒ 保留输入台右端的环（那是「用户下一步要发消息」的位置，语境更对），
                 头部不再重复。读数与面板组件本身保留（环仍在用）。 */}
        </div>
      </div>
      <RunbookDrawer open={!!draft} draft={draft} onClose={() => setDraft(null)} />
      <InstructionModal
        open={instrOpen}
        session={session}
        onClose={() => setInstrOpen(false)}
      />
      {/* 「更多」菜单打开的弹层/抽屉挂在这里（不放进下拉内容）——下拉收起不连带卸载。 */}
      {share.modal}
      <HistoryReportsDrawer steps={headerSteps} open={historyOpen} onClose={() => setHistoryOpen(false)} />
      {chainSlug && (
        <ChainTopologyDrawer
          open={chainOpen}
          slug={chainSlug}
          sessionId={session.session_id}
          onClose={() => setChainOpen(false)}
        />
      )}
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

// ── 答主可见化 + 会话级灵魂设定（批次二百三十五）──
// 实弹 sess-1008-3gfvw7ed：用户问「你是谁」被 explore 巡检语义碾过回了体检报告——
// 页面上找不到「我在跟谁说话」的答案。答主卡把「当前谁在答」（钉住专家或最近环节
// 执行者）与平台灵魂/角色设定（懒拉只读端点）摆到头部；设定面是会话级自定义偏好。

// 答主 slug：钉住专家优先（整轮都归它）；无钉取最近环节执行者（合议/巡检的末位收口者）。
function useAnswererSlug(session: SessionView): string {
  const steps = useSessionStore((s) => s.steps);
  return session.pinned_expert || steps[steps.length - 1]?.agent_slug || '';
}

// AnswererPopover 卡内容：名册元信息（渐进增强）+ 灵魂/角色设定（懒拉，失败静默降级——
// 分享 token 被服务端拒读是预期，只报名册不报错）。
function AnswererPopover({ slug, readonly, onEditInstruction }: { slug: string; readonly?: boolean; onEditInstruction?: () => void }) {
  const [soul, setSoul] = useState<ExpertSoulView | null>(null);
  const [loaded, setLoaded] = useState(false);
  const name = useExpertNames()(slug);
  const routeDesc = useExpertsStore((s) => s.experts.find((e) => e.slug === slug)?.route_desc) || '';
  useEffect(() => {
    setSoul(null);
    setLoaded(false);
    if (!slug) return;
    let alive = true;
    void getExpertSoul(slug)
      .then((r) => alive && setSoul(r))
      // 名册是渐进增强、灵魂透出对分享 token 403 是预期：失败静默，卡只剩名册信息
      .catch(() => undefined)
      .finally(() => alive && setLoaded(true));
    return () => {
      alive = false;
    };
  }, [slug]);
  return (
    <div style={{ maxWidth: 420 }}>
      <div>
        <Typography.Text strong>{name}</Typography.Text>{' '}
        <Typography.Text code className="mono" style={{ fontSize: 11 }}>{slug}</Typography.Text>
      </div>
      {routeDesc && (
        <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: 4, marginBottom: 0 }}>
          {routeDesc}
        </Typography.Paragraph>
      )}
      {!loaded && <div style={{ marginTop: 8 }}><Spin size="small" /></div>}
      {soul && (
        <>
          <Typography.Title level={5} style={{ marginTop: 10, marginBottom: 4 }}>平台灵魂（全专家共享纪律）</Typography.Title>
          <div className="mono" style={{ fontSize: 11, whiteSpace: 'pre-wrap', maxHeight: 180, overflowY: 'auto' }}>
            {soul.soul}
          </div>
          {soul.prompt && (
            <>
              <Typography.Title level={5} style={{ marginTop: 10, marginBottom: 4 }}>角色设定（该专家职责）</Typography.Title>
              <div className="mono" style={{ fontSize: 11, whiteSpace: 'pre-wrap', maxHeight: 240, overflowY: 'auto' }}>
                {soul.prompt}
              </div>
            </>
          )}
        </>
      )}
      {loaded && !soul && (
        <Typography.Paragraph type="secondary" style={{ fontSize: 11, marginTop: 8, marginBottom: 0 }}>
          灵魂与角色设定仅登录用户可见（分享视图不透出系统提示词）。
        </Typography.Paragraph>
      )}
      {!readonly && onEditInstruction && (
        <div style={{ marginTop: 10 }}>
          <Typography.Link style={{ fontSize: 12 }} onClick={onEditInstruction}>
            <SettingOutlined /> 为本会话写设定…
          </Typography.Link>
        </div>
      )}
    </div>
  );
}

// AnswererTag 头部答主卡：钉住专家=绑定语义（追问直派）；无钉=最近环节执行者（本轮答主）。
// 都没有（刚建的空会话）不渲染。点开 popover 看「在跟谁说话」：名册+灵魂+角色设定。
function AnswererTag({ session, readonly, onEditInstruction }: { session: SessionView; readonly?: boolean; onEditInstruction: () => void }) {
  const slug = useAnswererSlug(session);
  if (!slug) return null;
  const pinned = session.pinned_expert === slug;
  const label = pinned
    ? `${expertFallbackName(slug)}${['succeeded', 'failed', 'cancelled', 'timed_out'].includes(session.status) ? ' 已结束' : ' 处理中'}`
    : `答主 ${expertFallbackName(slug)}`;
  return (
    <Popover
      trigger="click"
      placement="bottomLeft"
      content={<AnswererPopover slug={slug} readonly={readonly} onEditInstruction={onEditInstruction} />}
    >
      <Tooltip title={pinned
        ? '会话绑定该专家：你的追问直接交给它处理（不再每轮重新分诊）；话题超出其领域时自动改派更合适的专家。点开看它的灵魂与角色设定'
        : '最近一个环节的执行专家（本轮答主；无钉住绑定时每轮可不同）。点开看它的灵魂与角色设定'}>
        <Tag icon={<RobotOutlined />} color="geekblue" style={{ cursor: 'pointer' }} className="mono">
          {label}
        </Tag>
      </Tooltip>
    </Popover>
  );
}

// InstructionTag 会话设定标签：设定非空才显形（常态零噪音——顶栏瘦身纪律）；点开看
// 原文，非只读可修改/清除。设定下一轮编排生效（进行中的轮按已读设定跑完）。
function InstructionTag({ session, readonly, onEdit }: { session: SessionView; readonly?: boolean; onEdit: () => void }) {
  const retryDetail = useSessionStore((s) => s.retryDetail);
  const { message } = AntApp.useApp();
  const text = session.custom_instruction || '';
  if (!text) return null;
  const clear = () => {
    void setSessionInstruction(session.session_id, '')
      .then(() => {
        message.success('已清除会话设定');
        retryDetail();
      })
      .catch((e) => message.error(errMsg(e, '清除失败')));
  };
  return (
    <Popover
      trigger="click"
      placement="bottomLeft"
      content={
        <div style={{ maxWidth: 380 }}>
          <div className="mono" style={{ fontSize: 11, whiteSpace: 'pre-wrap', maxHeight: 220, overflowY: 'auto' }}>
            {text}
          </div>
          {!readonly && (
            <div style={{ marginTop: 8, display: 'flex', gap: 12 }}>
              <Typography.Link style={{ fontSize: 12 }} onClick={onEdit}>修改</Typography.Link>
              <Popconfirm title="清除本会话的设定？" okText="清除" cancelText="取消" onConfirm={clear}>
                <Typography.Link type="danger" style={{ fontSize: 12 }}>清除</Typography.Link>
              </Popconfirm>
            </div>
          )}
        </div>
      }
    >
      <Tooltip title="会话级自定义设定：你的偏好与要求会注入本会话每个环节（下一轮生效）">
        <Tag icon={<SettingOutlined />} color="gold" style={{ cursor: 'pointer' }}>
          设定
        </Tag>
      </Tooltip>
    </Popover>
  );
}

// InstructionModal 设定编辑（创建后运行中可改，对标对话模式切换器的「下一轮生效」语义）。
function InstructionModal({ open, session, onClose }: { open: boolean; session: SessionView; onClose: () => void }) {
  const retryDetail = useSessionStore((s) => s.retryDetail);
  const { message } = AntApp.useApp();
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  // 打开时回填当前值（ onClose 不回写，取消无副作用）。
  useEffect(() => {
    if (open) setText(session.custom_instruction || '');
  }, [open, session.custom_instruction]);
  const save = () => {
    setBusy(true);
    void setSessionInstruction(session.session_id, text)
      .then(() => {
        message.success('已保存，下一轮生效');
        retryDetail();
        onClose();
      })
      .catch((e) => message.error(errMsg(e, '保存失败')))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      title="会话设定"
      open={open}
      onCancel={onClose}
      onOk={save}
      confirmLoading={busy}
      okText="保存"
      cancelText="取消"
    >
      <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: -4 }}>
        为本会话写自定义设定（答复口吻、侧重、禁忌等），会注入本会话每个环节的系统提示；
        不改变审批闸门与平台纪律。留空=清除。下一轮编排生效。
      </Typography.Paragraph>
      <Input.TextArea
        rows={5}
        value={text}
        onChange={(e) => setText(e.target.value)}
        maxLength={2000}
        showCount
        placeholder="例：结论先给一句话摘要；不要建议重启生产服务；引用日志保留原文。"
      />
    </Modal>
  );
}
