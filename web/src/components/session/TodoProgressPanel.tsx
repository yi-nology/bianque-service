// 执行进程胶囊（对标 ZCode 会话页进程面板）：从会话事件窗取最新 todo_updated，渲染
// 会话任务清单进度（完成/总数 + 步骤态：完成划线/进行中高亮/待办空心）。常驻时间线
// 切换条左端（收起=只读进度胶囊，展开=其下下拉清单）——旧的右上绝对定位浮层会盖住
// 首条用户气泡与思维流首卡时钟（三视图通病）。事件经 s.pub 落库，回放自水合——
// 打开历史会话同样重建当时清单。无清单（旧会话/未用 todo_plan）不渲染。
import { useEffect, useState } from 'react';
import { CheckCircleFilled, CaretRightFilled, DownOutlined } from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

interface TodoItem {
  content: string;
  status: string; // pending|in_progress|done（与 runner.Todo 同词表）
}

// latestTodos 最新清单（倒扫事件窗取最新一条 todo_updated；载荷非法视同无清单）。
function latestTodos(events: WireEvent[]): TodoItem[] | null {
  for (let i = events.length - 1; i >= 0; i--) {
    const ev = events[i];
    if (ev.type !== 'todo_updated') continue;
    const raw = ev.payload?.todos;
    if (!Array.isArray(raw)) return null;
    const out: TodoItem[] = [];
    for (const t of raw) {
      const o = t as { content?: unknown; status?: unknown };
      if (typeof o?.content === 'string' && o.content.trim() !== '' && typeof o?.status === 'string') {
        out.push({ content: o.content, status: o.status });
      }
    }
    return out;
  }
  return null;
}

// staleRound 沿用判定（批次一百三十四）：倒扫事件窗，最新一条 todo_updated 之后若出
// 现过 user_input（新轮已开、模型整轮没再调 todo_plan），旧清单是「上一轮的进度」而
// 非当前——面板降透明+标注，防旧清单伪装当前进度（2026-10-02 实弹：浮层挂轮 1 清单
// 整轮不动）。事件数组按 id 升序追加，位置即时序。
function staleRound(events: WireEvent[]): boolean {
  for (let i = events.length - 1; i >= 0; i--) {
    if (events[i].type === 'todo_updated') return false;
    if (events[i].type === 'user_input') {
      for (let j = i - 1; j >= 0; j--) {
        if (events[j].type === 'todo_updated') return true;
      }
      return false;
    }
  }
  return false;
}

export function TodoProgressPanel() {
  const events = useSessionStore((s) => s.events);
  const session = useSessionStore((s) => s.session);
  const sessionID = session?.session_id;
  const todos = latestTodos(events);
  const stale = staleRound(events);
  const [collapsed, setCollapsed] = useState(false);

  // 换会话复位折叠态（组件不随会话重挂，折叠偏好不跨会话漂移）；终态会话（回放/
  // 分享页常态）默认收起——清单是历史进度，不主动弹开；收起态胶囊的 n/n 与进度条仍可读。
  const terminal = !!session && ['succeeded', 'failed', 'cancelled', 'timed_out'].includes(session.status);
  useEffect(() => {
    setCollapsed(terminal);
  }, [sessionID, terminal]);

  if (!todos || todos.length === 0) return null;
  const done = todos.filter((t) => t.status === 'done').length;
  const pct = Math.round((done / todos.length) * 100);
  const bodyOpacity = stale ? 0.55 : 1;

  return (
    <div
      aria-label="执行进程"
      style={{ position: 'relative', flex: 'none', fontSize: 12, maxWidth: '100%' }}
    >
      {/* 头部胶囊：常驻切换条左端（不再是浮在时间线右上的绝对定位层——旧形态把首条
          用户气泡/思维流首卡时钟盖在下面，三视图通病）。收起=只读进度；展开=下拉清单。 */}
      <div
        onClick={() => setCollapsed((c) => !c)}
        role="button"
        aria-expanded={!collapsed}
        style={{
          display: 'flex', alignItems: 'center', gap: 6, padding: '5px 8px 7px',
          cursor: 'pointer', userSelect: 'none',
          background: 'var(--chart-bg)', border: '1px solid var(--border)', borderRadius: 8,
          boxShadow: '0 2px 8px rgba(0,0,0,0.08)', position: 'relative', overflow: 'hidden',
          maxWidth: 272,
        }}
      >
        <span style={{ flex: 'none', color: 'var(--text-strong)', fontWeight: 600 }}>执行进程</span>
        {stale && (
          <span
            title="本轮尚未更新清单，以下为上一轮进度"
            style={{
              fontSize: 10, padding: '0 6px', lineHeight: '16px', borderRadius: 8,
              color: 'var(--text-secondary)', border: '1px solid var(--border)', flex: 'none',
            }}
          >
            沿用上轮
          </span>
        )}
        <span className="mono" style={{ flex: 1, color: 'var(--text-secondary)' }}>
          {done}/{todos.length}
        </span>
        <DownOutlined
          style={{ color: 'var(--text-secondary)', fontSize: 10, flex: 'none', transition: 'transform 0.2s', transform: collapsed ? 'rotate(-90deg)' : 'none' }}
        />
        {/* 完成度进度条：贴胶囊底边，宽度过渡跟随 todo_updated 快照，收起态也保留 */}
        <div aria-hidden style={{ position: 'absolute', left: 0, right: 0, bottom: 0, height: 2, background: 'var(--bg-hover)' }}>
          <div
            style={{
              width: `${pct}%`, height: '100%',
              background: pct >= 100 ? '#52c41a' : 'var(--fn-color-brand)',
              transition: 'width 0.35s ease, background 0.2s',
            }}
          />
        </div>
      </div>
      {/* 展开清单：胶囊正下方下拉（只在用户点开时才覆盖内容，收起态零遮挡） */}
      {!collapsed && (
        <div
          style={{
            position: 'absolute', top: 'calc(100% + 6px)', left: 0, width: 272, maxHeight: '46vh',
            overflowY: 'auto', minHeight: 0, padding: '4px 10px 8px', opacity: bodyOpacity,
            background: 'var(--chart-bg)', border: '1px solid var(--border)', borderRadius: 8,
            boxShadow: '0 4px 12px rgba(0,0,0,0.12)', zIndex: 6,
          }}
        >
          {todos.map((t, i) => {
            const isDone = t.status === 'done';
            const isActive = t.status === 'in_progress';
            return (
              <div key={i} style={{ display: 'flex', alignItems: 'flex-start', gap: 6, padding: '3px 0', lineHeight: '18px' }}>
                {isDone ? (
                  <CheckCircleFilled style={{ color: '#52c41a', fontSize: 12, marginTop: 3, flex: 'none' }} />
                ) : isActive ? (
                  <CaretRightFilled style={{ color: 'var(--fn-color-brand)', fontSize: 12, marginTop: 3, flex: 'none' }} />
                ) : (
                  <span
                    style={{
                      width: 10, height: 10, margin: '4px 1px 0', flex: 'none', boxSizing: 'border-box',
                      border: '1.5px solid var(--text-secondary)', borderRadius: '50%', opacity: 0.55,
                    }}
                  />
                )}
                <span
                  style={{
                    flex: 1, wordBreak: 'break-word',
                    color: isActive ? 'var(--text-strong)' : 'var(--text-secondary)',
                    fontWeight: isActive ? 600 : 400,
                    textDecoration: isDone ? 'line-through' : 'none',
                    opacity: isDone ? 0.75 : 1,
                  }}
                >
                  {t.content}
                </span>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
