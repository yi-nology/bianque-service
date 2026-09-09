// 会话域唯一 store：REST 拉取与 SSE 事件在此汇流，视图组件只订阅自己需要的切片。
// applyEvent 是唯一的"事件→状态"翻译器：审批建卡、详情重拉、报告拉取都从这里触发。
import { create } from 'zustand';
import * as approvalsApi from '../api/approvals';
import * as reportsApi from '../api/reports';
import * as sessionsApi from '../api/sessions';
import type {
  ApprovalView,
  SessionDetail,
  SessionSummary,
  SessionView,
  StepView,
} from '../types/api';
import type { WireEvent } from '../types/domain';

// 事件累积上限：超出后丢最老的（回放场景防御长会话内存膨胀）。
const MAX_EVENTS = 1000;
// 详情重拉合并窗口：一批并发事件只触发一次 GET /sessions/:id。
const REFETCH_DEBOUNCE_MS = 200;

interface SessionState {
  sessions: SessionSummary[];
  selectedId: string | null;
  session: SessionView | null;
  steps: StepView[];
  events: WireEvent[]; // 按 id 升序去重累积
  approvals: Record<string, ApprovalView>;
  report: string | null; // null=未拉取/待重试（拉取失败也置回 null 以便下次重试）
  connected: boolean;

  setSessions(list: SessionSummary[]): void;
  refreshSessions(): void;
  selectSession(id: string | null): void;
  setConnected(v: boolean): void;
  upsertApproval(a: ApprovalView): void;
  setReport(md: string | null): void;
  applyEvent(ev: WireEvent): void;
}

// 详情重拉去抖（模块级：不参与渲染）。
let refetchTimer: ReturnType<typeof setTimeout> | null = null;

export const useSessionStore = create<SessionState>((set, get) => {
  // 详情落库 + 报告联动：succeeded 且有 case_id 时拉渲染版 Markdown。
  function applyDetail(d: SessionDetail): void {
    set({ session: d.session, steps: d.steps });
    if (d.session.status === 'succeeded' && d.session.case_id && get().report === null) {
      void fetchReport(d.session.case_id);
    }
  }

  async function fetchReport(caseId: string): Promise<void> {
    try {
      const md = await reportsApi.getCaseReport(caseId);
      if (get().session?.case_id === caseId) set({ report: md });
    } catch {
      // 置回 null（而非 ''）：保留"未拉取"语义，下次 applyDetail 可重试，避免终态会话永远拉不到报告
      if (get().session?.case_id === caseId) set({ report: null });
    }
  }

  function refetchDetail(): void {
    if (refetchTimer) return;
    refetchTimer = setTimeout(() => {
      refetchTimer = null;
      const id = get().selectedId;
      if (!id) return;
      sessionsApi
        .getSession(id)
        .then((d) => {
          if (get().selectedId === id) applyDetail(d);
        })
        .catch(() => {
          /* 会话可能已被删除/越权；由用户手动刷新兜底 */
        });
    }, REFETCH_DEBOUNCE_MS);
  }

  return {
    sessions: [],
    selectedId: null,
    session: null,
    steps: [],
    events: [],
    approvals: {},
    report: null,
    connected: false,

    setSessions: (sessions) => set({ sessions }),

    refreshSessions: () => {
      sessionsApi
        .listSessions()
        .then((r) => set({ sessions: r.sessions }))
        .catch(() => {
          /* 401 由全局回调处理；轮询失败静默 */
        });
    },

    // 切换会话：重置全部会话内切片，再拉详情（竞态防护：回包时校验选中态）。
    selectSession: (id) => {
      // 取消上一会话遗留的去抖重拉，避免旧会话详情回包串台
      if (refetchTimer) {
        clearTimeout(refetchTimer);
        refetchTimer = null;
      }
      set({ selectedId: id, session: null, steps: [], events: [], approvals: {}, report: null });
      if (!id) return;
      sessionsApi
        .getSession(id)
        .then((d) => {
          if (get().selectedId === id) applyDetail(d);
        })
        .catch(() => {
          /* 详情拉取失败留空态 */
        });
    },

    setConnected: (connected) => set({ connected }),

    upsertApproval: (a) => set((s) => ({ approvals: { ...s.approvals, [a.approval_id]: a } })),

    setReport: (report) => set({ report }),

    applyEvent: (ev) => {
      const prev = get().events;
      const last = prev[prev.length - 1];
      if (last && ev.id > last.id) {
        // 快路径：SSE 事件 id 单调递增，直接尾部追加，免去每帧线性去重 + 全量排序
        set({ events: [...prev, ev].slice(-MAX_EVENTS) });
      } else {
        // 慢路径兜底：重复帧/乱序回放才做线性去重 + 全量排序
        if (prev.some((x) => x.id === ev.id)) return;
        set({ events: [...prev, ev].sort((a, b) => a.id - b.id).slice(-MAX_EVENTS) });
      }

      switch (ev.type) {
        case 'approval_requested':
        case 'approval_decided':
        case 'approval_expired': {
          // payload 缺失或非字符串时不得以 '' 等假值为键建审批占位
          const raw = ev.payload?.approval_id;
          const aid = typeof raw === 'string' && raw !== '' ? raw : undefined;
          if (aid) {
            approvalsApi
              .getApproval(aid)
              .then((a) => {
                if (get().selectedId === ev.session_id) get().upsertApproval(a);
              })
              .catch(() => {
                /* 全量视图拉取失败时由 payload 占位卡兜底 */
              });
          }
          if (ev.type !== 'approval_requested') refetchDetail();
          break;
        }
        case 'step_started':
        case 'step_finished':
        case 'session_finished':
          refetchDetail();
          break;
        default:
          break;
      }
    },
  };
});
