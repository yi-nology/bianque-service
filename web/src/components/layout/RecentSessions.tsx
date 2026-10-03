// 侧栏「最近会话」常驻块（批次一百零五侧栏信息架构重设计）：任何视图都能瞄到最近的
// 诊断动态（运行中脉冲点 / 待审批金点），点击跳会话页并选中——跨页盯诊断的缝隙收口。
// 数据零新拉取：sessions 列表由 App 级 useSessionPolling 全局轮询供养（10s，后台标签
// 页也拉），本组件只订阅 store 切片。仅非 sessions 视图渲染（会话页由完整 SessionHistory
// 顶替）；64px 折叠态由 SideNav 整块隐藏。
import { Badge } from 'antd';
import { RightOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import { useSessionStore } from '../../store/sessionStore';
import { useAssetNav } from '../../store/assetNavStore';

const RECENT_MAX = 6;

// 折叠持久化（组头点击收起，只留标题行）。
const COLLAPSED_KEY = 'bq.console.recentSessionsCollapsed';

function loadCollapsed(): boolean {
  try {
    return localStorage.getItem(COLLAPSED_KEY) === '1';
  } catch {
    return false;
  }
}

export function RecentSessions() {
  const sessions = useSessionStore((s) => s.sessions);
  const selectedId = useSessionStore((s) => s.selectedId);
  const openSession = useAssetNav((s) => s.openSession);
  const navigate = useAssetNav((s) => s.navigate);
  const [collapsed, setCollapsed] = useState(loadCollapsed);

  const recent = useMemo(
    () =>
      [...sessions]
        .sort((a, b) => (Date.parse(b.updated_at ?? '') || 0) - (Date.parse(a.updated_at ?? '') || 0))
        .slice(0, RECENT_MAX),
    [sessions],
  );

  // 无会话不占位（新实例/匿名首访：导航直接顶上来）
  if (recent.length === 0) return null;

  const toggle = () =>
    setCollapsed((c) => {
      try {
        localStorage.setItem(COLLAPSED_KEY, c ? '0' : '1');
      } catch {
        /* 隐私模式等存储不可用时静默降级为会话内状态 */
      }
      return !c;
    });

  return (
    <div className="recent-sessions">
      <div className="recent-sessions-head">
        <button
          type="button"
          className={`recent-sessions-toggle${collapsed ? ' collapsed' : ''}`}
          onClick={toggle}
          aria-expanded={!collapsed}
          aria-label={`${collapsed ? '展开' : '折叠'}最近会话`}
        >
          <RightOutlined className="recent-sessions-caret" />
          <span>最近会话</span>
          <span className="recent-sessions-count">{sessions.length}</span>
        </button>
        <button type="button" className="recent-sessions-all" onClick={() => navigate('sessions')}>
          查看全部
        </button>
      </div>
      {!collapsed && (
        <div className="recent-sessions-list">
          {recent.map((s) => (
            <button
              key={s.session_id}
              type="button"
              className={`recent-sessions-row${s.session_id === selectedId ? ' active' : ''}`}
              onClick={() => openSession(s.session_id)}
              title={s.title || s.case_id}
            >
              {s.status === 'running' && <span className="history-run-dot" aria-label="运行中" />}
              {s.status === 'waiting_approval' && <Badge color="gold" style={{ marginRight: 6 }} />}
              <span className="recent-sessions-title">{s.title || s.case_id}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
