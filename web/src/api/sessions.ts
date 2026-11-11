// 会话端点：列表 / 创建 / 详情 / 注入输入 / 取消。
//
// 请求体类型化（批次三百五十九）：post 的 body 此前是 `unknown`——字段名打错
// 编译不出来。本文件的请求体用 `satisfies Partial<XxxReq>` 约束，Req 类型是
// **IDL 生成件**（idl/session.thrift → make ts-gen），故判据面在生产者：
// IDL 改字段 → 本文件编译红，而不是上线后静默丢字段。
//
// 为什么是 Partial：IDL 的 Req 字段绝大多数标为非 optional（Go 侧零值=省略该键），
// 而前端实际就是「只传用得到的键、其余传 undefined」——直接用 Req 类型会要求
// 所有键都在，与真实语义不符。Partial 表达的是「键集与类型须落在 IDL 声明内」。
import type {
  // 请求体类型（IDL 生成件；批次三百五十九）——判据面在生产者。
  CancelGoalView,
  CancelSessionReq,
  CancelSessionView,
  CompactSessionReq,
  CompactSessionView,
  CreateSessionReq,
  CreateSessionView,
  ForkSessionReq,
  InjectInputReq,
  InjectInputView,
  ListSessionsView,
  ModelsView,
  PromoteQueueItemView,
  QueueItemReq,
  RenameSessionReq,
  SessionDetailView,
  SessionIDReq,
  SessionQueueView,
  SessionSnapshotView,
  SessionSpillsView,
  SetGoalReq,
  SetGoalView,
  SetModelReq,
  SetModelView,
  SetPolicyModeReq,
  SetPolicyModeView,
  SetSessionInstructionReq,
  SetSessionInstructionView,
  SetSessionModeReq,
  SetSessionModeView,
  SetSessionPinnedReq,
  SetSessionPinnedView,
  SetSessionTeamReq,
  SetSessionTeamView,
  SetThinkingReq,
  SetThinkingView,
  ShareResolveView,
  ShareView,
  SpillContentView,
} from '../types/api';
import { BASE, del, get, post } from './client';
import type { WireEvent } from '../types/domain';
import { normalizeWireEvent } from '../utils/wireEvent';

export function listSessions(team?: string): Promise<ListSessionsView> {
  // team=团队切片过滤（批次二百四十前端面；可见性服务端已收口，非本队团队=空集）
  const q = team ? `?team=${encodeURIComponent(team)}` : '';
  return get(`${BASE}/sessions${q}`);
}

export function createSession(
  input: string,
  host = '',
  entry = '',
  expertSlug?: string,
  policyMode?: string,
  cluster?: string,
  fileIds?: string[],
  customInstruction?: string,
): Promise<CreateSessionView> {
  // 意图驱动创建（2026-09-23）：控制台不再传 entry/host/cluster——业务类型由意图路由
  // 从文本决定，目标（本机/远程主机/K8s 集群）由系统识别或会话内反问（@target: 状态机）。
  // 参数保留兼容：host/cluster 显式传入=跳过目标反问；entry 仅机器路径（healthcheck/chain）需要。
  // expertSlug=显式绑定执行专家（专家粘性会话，出域自动改派）；空省略 = 自动路由。
  // policyMode=执行策略模式（confirm|auto|plan|full）；空省略 = 服务端缺省档。
  // cluster=K8s 诊断目标集群（=kubeconfig 凭证名；host 与 cluster 二选一）。
  // fileIds=随附附件（批次八十三先传后绑：先 api/files.uploadFile 拿 id）。
  // customInstruction=会话级自定义设定（批次二百三十五「灵魂设定」；空省略=未设置）。
  return post(`${BASE}/sessions`, {
    entry: entry || undefined,
    input,
    host,
    cluster: cluster ?? '',
    expert_slug: expertSlug || undefined,
    policy_mode: policyMode || undefined,
    file_ids: fileIds?.length ? fileIds : undefined,
    custom_instruction: customInstruction || undefined,
  } satisfies Partial<CreateSessionReq>);
}

export function getSession(sessionID: string): Promise<SessionDetailView> {
  return get(`${BASE}/sessions/${encodeURIComponent(sessionID)}`);
}

// 首屏快照（P2）：一次给齐 session/steps/approvals/事件游标，替代「详情 + 审批 + 报告」
// 三到四次往返；审批来自关系型事实，故**零事件回放也能出审批卡**。
// 走本客户端而非裸 fetch：archcheck web-fetch-client-only 只豁免两个 SSE hook。
export function getSessionSnapshot(sessionID: string): Promise<SessionSnapshotView> {
  return get(`${BASE}/sessions/${encodeURIComponent(sessionID)}/snapshot`);
}

// 事件窗「加载更早」向后翻页（批二百九十三 before= 数据面）：返回 id<before 的最近
// limit 条（升序）。规范化与回填同口径（id 数值化、非法 id 丢帧——NaN/Infinity 会
// 污染下游游标）；幂等去重与游标选择在 store 侧，这里只管取数。
export function listEventsBefore(sessionID: string, before: number, limit = 500): Promise<WireEvent[]> {
  return get<WireEvent[]>(
    `${BASE}/sessions/${encodeURIComponent(sessionID)}/events?format=json&before=${before}&limit=${limit}`,
  ).then((rows) => {
    const out: WireEvent[] = [];
    for (const e of rows ?? []) {
      const id = Number(e.id ?? 0);
      if (!Number.isFinite(id) || id <= 0) continue;
      out.push(normalizeWireEvent({ ...e, id }));
    }
    return out;
  });
}

export function injectInput(
  sessionID: string,
  text: string,
  opts?: { takeover?: boolean; fileIds?: string[] },
): Promise<InjectInputView> {
  // takeover=接管注入：中断当前轮，立即以本消息开新一轮（缺省=排队续跑）
  // fileIds=随附附件（批次八十三）：准入前绑定，下一轮编排消费注入
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/input`, {
    text,
    takeover: opts?.takeover || undefined,
    file_ids: opts?.fileIds?.length ? opts.fileIds : undefined,
  } satisfies Partial<InjectInputReq>);
}

export function cancelSession(sessionID: string): Promise<CancelSessionView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/cancel`, {} satisfies Partial<CancelSessionReq>);
}

// ── 排队输入管理面（P2-3 真队列）──

export function listSessionQueue(sessionID: string): Promise<SessionQueueView> {
  return get(`${BASE}/sessions/${encodeURIComponent(sessionID)}/queue`);
}

export function deleteQueueItem(sessionID: string, inputID: number): Promise<SessionQueueView> {
  return del(`${BASE}/sessions/${encodeURIComponent(sessionID)}/queue/${inputID}`);
}

export function promoteQueueItem(sessionID: string, inputID: number): Promise<PromoteQueueItemView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/queue/${inputID}/promote`, {} satisfies Partial<QueueItemReq>);
}

// ── spill 溢出存档取回面（批三百零一，控制台面与 read_spill 同净化/分页判据）──

export function listSessionSpills(sessionID: string): Promise<SessionSpillsView> {
  return get(`${BASE}/sessions/${encodeURIComponent(sessionID)}/spills`);
}

export function getSessionSpillContent(
  sessionID: string,
  name: string,
  offset = 0,
  limit = 8192,
): Promise<SpillContentView> {
  return get(
    `${BASE}/sessions/${encodeURIComponent(sessionID)}/spills/content?name=${encodeURIComponent(name)}&offset=${offset}&limit=${limit}`,
  );
}

// ── 会话目标驻留（P3-1）──

export function setSessionGoal(sessionID: string, objective: string): Promise<SetGoalView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/goal`, { objective } satisfies Partial<SetGoalReq>);
}

export function cancelSessionGoal(sessionID: string): Promise<CancelGoalView> {
  return del(`${BASE}/sessions/${encodeURIComponent(sessionID)}/goal`);
}

// ── 会话级思考档位（P2-4）──

export function setSessionThinking(sessionID: string, mode: 'auto' | 'on' | 'off'): Promise<SetThinkingView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/thinking`, { mode } satisfies Partial<SetThinkingReq>);
}

// 会话对话模式（批次三十九；auto=智能分诊 quick=快速咨询 deep=深度诊断；下一轮生效）
export function setSessionMode(sessionID: string, mode: 'auto' | 'quick' | 'deep' | 'general' | 'explore'): Promise<SetSessionModeView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/mode`, { mode } satisfies Partial<SetSessionModeReq>);
}

// 执行策略模式运行中切换（批次二百五十；confirm|auto|plan|full，下一轮生效。审批分离
// 开启时切 auto|full 服务端 403，前端把原因透出）
export function setSessionPolicyMode(sessionID: string, mode: 'confirm' | 'auto' | 'plan' | 'full'): Promise<SetPolicyModeView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/policy-mode`, { session_id: sessionID, mode } satisfies Partial<SetPolicyModeReq>);
}

// 会话级选模（批次二百五十二，全量开放）：profile=档案名（listModels 清单内）或空串
// =清除回落平台缺省；下一轮生效。悬空档案服务端 400 拒写并给可选清单指引。
export function setSessionModel(sessionID: string, profile: string): Promise<SetModelView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/model`, { session_id: sessionID, profile } satisfies Partial<SetModelReq>);
}

// 运行中钉/解钉专家（批次二百五十五，@提及通道）：slug 空=解钉回落自动路由；
// 存在性/团队派发闸服务端单源校验（与创建面同缝），非法 400 带原因。
export function setSessionPinned(sessionID: string, slug: string): Promise<SetSessionPinnedView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/pinned`, { session_id: sessionID, slug } satisfies Partial<SetSessionPinnedReq>);
}

// 可选模型档案清单（批次二百五十二用户面）：items=已装配档案；anon_locked=匿名强制缺省。
export function listModels(): Promise<ModelsView> {
  return get(`${BASE}/models`);
}

// 会话级自定义设定（批次二百三十五「灵魂设定」；自由文本 ≤2000 字，空串=清除；下一轮生效）
export function setSessionInstruction(sessionID: string, instruction: string): Promise<SetSessionInstructionView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/instruction`, {
    session_id: sessionID,
    instruction,
  } satisfies Partial<SetSessionInstructionReq>);
}

// 挂/摘团队（批次二百四十前端面；属主或 admin，非 admin 须本队成员；teamSlug 空串=摘除）
export function setSessionTeam(sessionID: string, teamSlug: string): Promise<SetSessionTeamView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/team`, {
    session_id: sessionID,
    team_slug: teamSlug,
  } satisfies Partial<SetSessionTeamReq>);
}

// 手动压缩跨轮记忆（批次三十六，对标 ZCode /compact）：无视压力阈值强制折叠一轮；
// running/waiting_approval 会 400。
export function compactSession(sessionID: string): Promise<CompactSessionView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/compact`, { session_id: sessionID } satisfies Partial<CompactSessionReq>);
}

// 会话标题重命名（任意状态；历史事件原文不动）。
export function renameSession(sessionId: string, title: string): Promise<void> {
  return post(`${BASE}/sessions/${sessionId}/rename`, { session_id: sessionId, title } satisfies Partial<RenameSessionReq>);
}

// 终态会话硬删（级联清事件/环节/审批；非终态 409）。
export function deleteSession(sessionId: string): Promise<void> {
  return post(`${BASE}/sessions/${sessionId}/delete`, { session_id: sessionId } satisfies Partial<SessionIDReq>);
}

// ── 会话分叉（批次五百五十六 A）──
// forkSession 会话分叉（后端：源读权限即可，产出归属操作者；分享 token 禁写）。
// 响应是 CreateSessionView{session_id, case_id}——IDL 里**没有** ForkSessionView
// 这个类型（生成件只有请求体 ForkSessionReq{session_id, input}）。
export function forkSession(sessionId: string, input = ''): Promise<CreateSessionView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionId)}/fork`, {
    session_id: sessionId,
    input,
  } satisfies Partial<ForkSessionReq>);
}

// ── 只读分享（token 制，可撤销）──
// 类型单源：IDL 生成件（types/api，idl/session.thrift ShareView/ShareResolveView）。
export type { ShareResolveView, ShareView };

// 取或建活跃分享（重复调用复用同 token，链接稳定）。
export function createSessionShare(sessionId: string): Promise<ShareView> {
  return post(`${BASE}/sessions/${sessionId}/share`, { session_id: sessionId } satisfies Partial<SessionIDReq>);
}

// 撤销分享（幂等；撤销后链接 404）。
export function revokeSessionShare(sessionId: string): Promise<void> {
  return post(`${BASE}/sessions/${sessionId}/share/revoke`, { session_id: sessionId } satisfies Partial<SessionIDReq>);
}

// 解析分享 → 会话 ID（撤销/不存在 404）。
export function resolveSessionShare(token: string): Promise<ShareResolveView> {
  return get(`${BASE}/shares/${encodeURIComponent(token)}`);
}
