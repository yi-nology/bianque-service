// 左侧导航栏（ChatGPT 式布局壳）：品牌 + 新建诊断 + 工作台/平台管理两级导航 +
// 会话历史（仅会话页展示）+ 底部身份/主题。可折叠为图标栏（折叠态靠 Tooltip 辨识）。
// 待审批徽标与审批中心同源（pending 总数 10s 轮询，决策后即时归零）——自 AppHeader 迁入。
import { Badge, Button, Divider, Tooltip } from 'antd';
import {
  ApartmentOutlined,
  ApiOutlined,
  AppstoreOutlined,
  AuditOutlined,
  BlockOutlined,
  BookOutlined,
  ClusterOutlined,
  CustomerServiceOutlined,
  DatabaseOutlined,
  ExclamationCircleFilled,
  GiftOutlined,
  KeyOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  MessageOutlined,
  MoonOutlined,
  PlusOutlined,
  ScheduleOutlined,
  SettingOutlined,
  SunOutlined,
  TeamOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import type { ReactNode } from 'react';
import { useEffect, useRef, useState } from 'react';
import { Layout } from 'antd';
import { listApprovals } from '../../api/approvals';
import { HIDDEN_NAV, ROUTES, isAdminOnly } from '../../routes';
import type { AssetView } from '../../store/assetNavStore';
import { useAuthStore } from '../../store/authStore';
import { useSessionStore } from '../../store/sessionStore';
import { useThemeStore } from '../../store/themeStore';
import { BianqueMark } from '../shared/BianqueMark';
import { SessionHistory } from './SessionList';

const BADGE_POLL_MS = 10_000;

// 折叠态持久化：刷新/重开保持用户偏好（ChatGPT 侧栏记忆行为）。
const COLLAPSE_KEY = 'bq.console.siderCollapsed';

// 拖宽（对标 ZCode 侧栏 ResizablePanel）：范围钳制 + 主区保底宽（拖不进红线，
// 等价 ZCode「主区过窄自动收侧栏」的防护语义），持久化到 localStorage。
const WIDTH_KEY = 'bq.console.siderWidth';
const WIDTH_DEFAULT = 264;
const WIDTH_MIN = 200;
const WIDTH_MAX = 420;
const MAIN_MIN_WIDTH = 640;

function clampSiderWidth(w: number): number {
  const byMain = window.innerWidth - MAIN_MIN_WIDTH;
  return Math.round(Math.max(WIDTH_MIN, Math.min(WIDTH_MAX, byMain, w)));
}

function loadSiderWidth(): number {
  try {
    const v = Number(localStorage.getItem(WIDTH_KEY));
    if (Number.isFinite(v) && v >= WIDTH_MIN) return clampSiderWidth(v);
  } catch {
    /* 隐私模式等存储不可用时用默认宽 */
  }
  return WIDTH_DEFAULT;
}

const NAV_ICONS: Record<string, ReactNode> = {
  overview: <AppstoreOutlined />,
  sessions: <MessageOutlined />,
  approvals: <ExclamationCircleFilled />,
  automation: <ScheduleOutlined />,
  knowledge: <BookOutlined />,
  experts: <TeamOutlined />,
  skills: <ThunderboltOutlined />,
  mcp: <ClusterOutlined />,
  plugins: <BlockOutlined />,
  chains: <ApartmentOutlined />,
  memory: <DatabaseOutlined />,
  im: <CustomerServiceOutlined />,
  credentials: <KeyOutlined />,
  accesslogs: <AuditOutlined />,
  invites: <GiftOutlined />,
  settings: <SettingOutlined />,
};

export function SideNav(props: {
  view: AssetView;
  onNavigate: (v: AssetView) => void;
  onCreate: () => void;
  onRefreshSessions: () => void;
}) {
  const { view, onNavigate, onCreate, onRefreshSessions } = props;
  const [collapsed, setCollapsed] = useState(() => {
    try {
      return localStorage.getItem(COLLAPSE_KEY) === '1';
    } catch {
      return false;
    }
  });
  const toggleCollapsed = () =>
    setCollapsed((c) => {
      try {
        localStorage.setItem(COLLAPSE_KEY, c ? '0' : '1');
      } catch {
        /* 隐私模式等存储不可用时静默降级为会话内状态 */
      }
      return !c;
    });
  // 拖宽状态：拖拽中 rAF 直写 DOM 宽度（不触发 React 渲染，ZCode 同款「松手才提交」），
  // 松手一次性落 state + localStorage；双击复位默认宽。
  const [width, setWidth] = useState(loadSiderWidth);
  const resizeHandleRef = useRef<HTMLDivElement | null>(null);
  const resetWidth = () => {
    setWidth(clampSiderWidth(WIDTH_DEFAULT));
    try {
      localStorage.setItem(WIDTH_KEY, String(clampSiderWidth(WIDTH_DEFAULT)));
    } catch {
      /* 同上静默 */
    }
  };
  const onResizePointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (collapsed) return;
    e.preventDefault();
    const sider = resizeHandleRef.current?.closest<HTMLElement>('.ant-layout-sider');
    const handle = resizeHandleRef.current;
    if (!sider || !handle) return;
    const startX = e.clientX;
    const startW = sider.offsetWidth;
    let nextW = startW;
    let raf = 0;
    handle.classList.add('dragging');
    document.body.classList.add('sider-resizing');
    const onMove = (ev: PointerEvent) => {
      nextW = clampSiderWidth(startW + (ev.clientX - startX));
      if (!raf) {
        raf = requestAnimationFrame(() => {
          raf = 0;
          sider.style.width = `${nextW}px`;
        });
      }
    };
    const onUp = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      if (raf) cancelAnimationFrame(raf);
      handle.classList.remove('dragging');
      document.body.classList.remove('sider-resizing');
      sider.style.width = ''; // 交还 React 受控样式（setWidth 与之同值，不闪跳）
      setWidth(nextW);
      try {
        localStorage.setItem(WIDTH_KEY, String(nextW));
      } catch {
        /* 同上静默 */
      }
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  };
  const hasRunning = useSessionStore((s) => s.sessions.some((x) => x.status === 'running'));
  const themeMode = useThemeStore((s) => s.mode);
  // 导航角色过滤（adminOnly / 未登录隐藏平台组）的唯一事实源
  const role = useAuthStore((s) => s.role);
  const identity = useAuthStore((s) => s.identity);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const toggleTheme = useThemeStore((s) => s.toggle);

  // 窄窗口自动折叠（<992px）：只收不扩、不写 localStorage——手动折叠的持久化语义不被
  // 媒体查询覆盖；宽屏恢复用户存储偏好。首帧 apply 一次（onBreakpoint 挂载即触发的坑由此规避）。
  useEffect(() => {
    const mq = window.matchMedia('(max-width: 992px)');
    const apply = () => {
      if (mq.matches) setCollapsed(true);
    };
    apply();
    const onChange = (e: MediaQueryListEvent) => {
      if (e.matches) setCollapsed(true);
    };
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);

  // 审批徽标：与审批中心同源轮询（原 AppHeader 逻辑整体迁入）
  const [waitingCount, setWaitingCount] = useState(0);
  useEffect(() => {
    let alive = true;
    const poll = () => {
      if (document.hidden) return;
      void listApprovals('pending', 1, 0)
        .then((r) => alive && setWaitingCount(r.total ?? 0))
        .catch(() => {});
    };
    poll();
    const timer = setInterval(poll, BADGE_POLL_MS);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, []);

  const renderGroup = (group: 'workbench' | 'platform') =>
    ROUTES.filter((r) => {
      if (r.group !== group || HIDDEN_NAV.includes(r.key)) return false;
      // 权限面（2026-09-29）：未登录不展示平台管理组（匿名点进去只会撞 401）；
      // adminOnly 页面（访问日志/邀请码/设置，API 全部 requireAdmin）对非 admin 隐藏。
      if (group === 'platform' && role === 'anonymous') return false;
      if (isAdminOnly(r) && role !== 'admin') return false;
      return true;
    }).map((r) => {
      const active = view === r.key;
      const item = (
        <button
          key={r.key}
          type="button"
          className={`nav-item${active ? ' active' : ''}`}
          onClick={() => onNavigate(r.key)}
          aria-current={active ? 'page' : undefined}
        >
          <span style={{ display: 'inline-flex', fontSize: 15 }}>
            {r.key === 'approvals' ? (
              <Badge count={waitingCount} size="small" offset={[2, -2]}>
                {NAV_ICONS[r.key]}
              </Badge>
            ) : (
              NAV_ICONS[r.key]
            )}
          </span>
          {!collapsed && <span className="nav-label">{r.label}</span>}
        </button>
      );
      return collapsed ? (
        <Tooltip key={r.key} title={r.label} placement="right">
          {item}
        </Tooltip>
      ) : (
        item
      );
    });

  return (
    <Layout.Sider
      className="console-sider"
      width={width}
      collapsedWidth={64}
      collapsed={collapsed}
      collapsible
      trigger={null}
      style={{ overflow: 'hidden' }}
    >
      <div className="side-head">
        <BianqueMark size={22} live={hasRunning} />
        {!collapsed && <span className="side-brand">扁鹊 · 智能运维</span>}
        <Tooltip title={collapsed ? '展开侧栏' : '收起侧栏'} placement={collapsed ? 'right' : 'bottom'}>
          <Button
            type="text"
            size="small"
            style={{ marginLeft: collapsed ? 0 : 'auto' }}
            icon={collapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
            onClick={toggleCollapsed}
            aria-label="收起或展开侧栏"
          />
        </Tooltip>
      </div>

      <div style={{ padding: collapsed ? '0 8px' : '0 8px 4px' }}>
        {collapsed ? (
          <Tooltip title="新建诊断" placement="right">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={onCreate}
              style={{ width: '100%' }}
              aria-label="新建诊断"
            />
          </Tooltip>
        ) : (
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={onCreate}
            style={{ width: '100%', justifyContent: 'flex-start' }}
          >
            新建诊断
          </Button>
        )}
      </div>

      <div className="side-body">
        <div className="side-scroll">
          {!collapsed && <div className="side-section-label">工作台</div>}
          {renderGroup('workbench')}
          {role !== 'anonymous' && (
            <>
              <Divider style={{ margin: '8px 0' }} />
              {!collapsed && <div className="side-section-label">平台管理</div>}
              {renderGroup('platform')}
            </>
          )}
        </div>

        {view === 'sessions' && (
          <div className="side-history" style={{ display: collapsed ? 'none' : undefined }}>
            <SessionHistory refresh={onRefreshSessions} />
          </div>
        )}
      </div>

      <div className="side-footer" style={{ alignItems: collapsed ? 'center' : 'stretch' }}>
        {/* 身份与 TopBar 徽标同源（authStore）：匿名态给一键登录入口（打开会话详情时
            TopBar 被隐藏，这里是唯一的常驻登录入口）；登录后展示用户名。D-2 时代的手工
            JWT「鉴权」弹窗已撤——token 只经登录/注册面签发（2026-10-01）。 */}
        {!collapsed &&
          (role === 'anonymous' ? (
            <Button type="text" size="small" onClick={() => setLoginOpen(true)}>
              未登录 · 点此登录
            </Button>
          ) : (
            <div className="side-operator">{identity}</div>
          ))}
        <div style={{ display: 'flex', gap: 4, justifyContent: collapsed ? 'center' : 'flex-end' }}>
          <Tooltip title={themeMode === 'dark' ? '切换为明亮模式' : '切换为暗黑模式'}>
            <Button
              type="text"
              size="small"
              icon={themeMode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
              onClick={toggleTheme}
              aria-label="切换主题"
            />
          </Tooltip>
        </div>
      </div>

      {!collapsed && (
        <div
          ref={resizeHandleRef}
          className="sider-resize-handle"
          onPointerDown={onResizePointerDown}
          onDoubleClick={resetWidth}
          role="separator"
          aria-orientation="vertical"
          aria-label="拖拽调整侧栏宽度，双击复位"
          title="拖拽调宽 · 双击复位"
        />
      )}
    </Layout.Sider>
  );
}
