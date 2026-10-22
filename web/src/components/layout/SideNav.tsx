// 左侧导航栏（ChatGPT/ZCode 式布局壳）：品牌 + 新会话 + 会话历史常驻块 + 工作台导航。
// 「新会话」直回欢迎台空态直发（二百一十三，openWelcome），不再弹新建表单——
// 发起类入口收敛为空态输入框一个面，表单弹窗只留给高级选项/专家粘性等显式绑定入口。
// 批次一百二十五信息架构重排：平台/管理十二项整体收编进「设置」页三段菜单
// （routes.ts group=settings 单源，旧深链经 assetNavStore 翻译），侧栏只留运维日常
// 工作台五项。会话列表全视图单源 SessionHistory（批次一百二十三）。可折叠为图标栏
// （折叠态靠 Tooltip 辨识，会话块随之隐藏）。待审批徽标与审批中心同源（pending 总数
// 10s 轮询，决策后即时归零）。导航结构唯一事实源在 routes.ts。
import { Badge, Button, Tooltip } from 'antd';
import { MenuFoldOutlined, MenuUnfoldOutlined, PlusOutlined, SwapOutlined } from '@ant-design/icons';
import { useEffect, useRef, useState } from 'react';
import { Layout } from 'antd';
import { listApprovals } from '../../api/approvals';
import { HIDDEN_NAV, ROUTES } from '../../routes';
import type { RouteGroup } from '../../routes';
import type { AssetView } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { lsGetString, lsSetString } from '../../utils/localStorage';
import { BianqueMark } from '../shared/BianqueMark';
import { SessionHistory } from './SessionList';
import { NAV_ICONS } from './navIcons';
import { UserMenu } from './UserMenu';

const BADGE_POLL_MS = 10_000;

// 折叠态持久化：刷新/重开保持用户偏好（ChatGPT 侧栏记忆行为）。
const COLLAPSE_KEY = 'bq.console.siderCollapsed';

// 拖宽（对标 ZCode 侧栏 ResizablePanel）：范围钳制 + 主区保底宽（拖不进红线，
// 等价 ZCode「主区过窄自动收侧栏」的防护语义），持久化到 localStorage。
// 默认宽 220 / 折叠宽 56 = octop 侧栏实测值（sidebarNav.tsx:26-27 EXPANDED_WIDTH/
// COLLAPSED_WIDTH）。octop 主侧栏**不可拖宽**，拖宽是扁鹊对标 ZCode 的既定决策，
// 保留但把默认档位对齐 octop——保留项与偏离项在 AGENTS.md 有登记。
const WIDTH_KEY = 'bq.console.siderWidth';
const WIDTH_DEFAULT = 220;
const WIDTH_MIN = 200;
const WIDTH_MAX = 420;
const MAIN_MIN_WIDTH = 640;

function clampSiderWidth(w: number): number {
  const byMain = window.innerWidth - MAIN_MIN_WIDTH;
  return Math.round(Math.max(WIDTH_MIN, Math.min(WIDTH_MAX, byMain, w)));
}

function loadSiderWidth(): number {
  // Number(null)=0 < WIDTH_MIN 自然落到默认宽（存储缺失/不可用同路）。
  const v = Number(lsGetString(WIDTH_KEY));
  if (Number.isFinite(v) && v >= WIDTH_MIN) return clampSiderWidth(v);
  return WIDTH_DEFAULT;
}

export function SideNav(props: {
  view: AssetView;
  onNavigate: (v: AssetView) => void;
  onCreate: () => void;
  onRefreshSessions: () => void;
  /** 会话历史是否驻留侧栏（octop 对标：会话视图下它独立成栏，见 chat history rail）。 */
  showHistory?: boolean;
  /** 会话历史栏开合（octop 侧栏「会话」项右侧的 ⇄ 开关）。 */
  onToggleRail?: () => void;
  railOpen?: boolean;
}) {
  const {
    view,
    onNavigate,
    onCreate,
    onRefreshSessions,
    showHistory = true,
    onToggleRail,
    railOpen = false,
  } = props;
  const [collapsed, setCollapsed] = useState(() => lsGetString(COLLAPSE_KEY) === '1');
  const toggleCollapsed = () =>
    setCollapsed((c) => {
      lsSetString(COLLAPSE_KEY, c ? '0' : '1');
      return !c;
    });
  // 拖宽状态：拖拽中 rAF 直写 DOM 宽度（不触发 React 渲染，ZCode 同款「松手才提交」），
  // 松手一次性落 state + localStorage；双击复位默认宽。
  const [width, setWidth] = useState(loadSiderWidth);
  const resizeHandleRef = useRef<HTMLDivElement | null>(null);
  const resetWidth = () => {
    setWidth(clampSiderWidth(WIDTH_DEFAULT));
    lsSetString(WIDTH_KEY, String(clampSiderWidth(WIDTH_DEFAULT)));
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
      lsSetString(WIDTH_KEY, String(nextW));
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  };
  const hasRunning = useSessionStore((s) => s.sessions.some((x) => x.status === 'running'));
  // 身份 / 主题 / 退出登录三件事已收进底部身份菜单（octop AvatarDropdown 形态），
  // 侧栏本体不再持有这三份状态——UserMenu 里各取一次，避免两处订阅漂移。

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

  // 组渲染：批次一百二十五后侧栏仅工作台组——adminOnly/匿名隐藏的权限分层随平台/
  // 管理组收编进 SettingsView 菜单（visibleSettingsTabs 同源规则），此处不再判角色。
  const renderGroup = (group: RouteGroup) =>
    ROUTES.filter((r) => r.group === group && !HIDDEN_NAV.includes(r.key)).map((r) => {
    const active = view === r.key;
    const isSessions = r.key === 'sessions';
    const item = (
      <button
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
    // 会话项右侧的 ⇄ 开关（octop Sidebar.tsx:234-248 的 chatRailExpandBtn）：
    // 切会话视图时开合「会话历史栏」（octop 的 chat history rail 独立竖栏）。
    // 侧栏折叠态：开关单独占一行（图标 + Tooltip）——否则「侧栏折叠 + 历史栏收起」
    // ⇒ 会话列表**两个入口都没有** ⇒ 用户被卡死在看不见会话的状态（octop 侧
    // 折叠态有 RailEdgeControl 同款边缘按钮兜底）。
    const railToggleBtn = (cls: string) => (
      <Button
        type="text"
        size="small"
        className={cls}
        icon={<SwapOutlined />}
        onClick={onToggleRail}
        aria-label={railOpen ? '收起会话历史栏' : '展开会话历史栏'}
      />
    );
    if (isSessions && onToggleRail) {
      if (collapsed) {
        return (
          <div key={r.key} className="nav-item-collapsed-wrap">
            <Tooltip title={r.label} placement="right">
              {item}
            </Tooltip>
            <Tooltip title={railOpen ? '收起会话历史栏' : '展开会话历史栏'} placement="right">
              {railToggleBtn('nav-rail-toggle nav-rail-toggle--collapsed')}
            </Tooltip>
          </div>
        );
      }
      return (
        <div key={r.key} className="nav-item-wrap">
          {item}
          <Tooltip title={railOpen ? '收起会话历史栏' : '展开会话历史栏'} placement="right">
            {railToggleBtn('nav-rail-toggle')}
          </Tooltip>
        </div>
      );
    }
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
      collapsedWidth={56}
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
          <Tooltip title="新会话" placement="right">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={onCreate}
              style={{ width: '100%' }}
              aria-label="新会话"
            />
          </Tooltip>
        ) : (
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={onCreate}
            style={{ width: '100%', justifyContent: 'flex-start' }}
          >
            新会话
          </Button>
        )}
      </div>

      <div className="side-body">
        {/* 会话历史常驻块：非会话视图时驻留侧栏（octop 的 minimal records 位置）；
            会话视图下它独立成栏（chat history rail）⇒ 此处让位，showHistory=false。 */}
        {showHistory && !collapsed && (
          <div className="side-history">
            <SessionHistory refresh={onRefreshSessions} />
          </div>
        )}
        <div className="side-scroll">
          {/* 平台/管理组已收编进设置页（批次一百二十五）：入口=底部齿轮 */}
          {!collapsed && <div className="side-section-label">工作台</div>}
          {renderGroup('workbench')}
        </div>
      </div>

      <div className="side-footer" style={{ alignItems: collapsed ? 'center' : 'stretch' }}>
        {/* 身份与设置/主题/退出全收进这一行菜单（octop AvatarDropdown 形态）：
            侧栏底部不再平铺身份文字 + 设置钮 + 主题钮三个元素。登录后展示头像与
            用户名；匿名态给一键登录入口（这里与顶栏动作槽是同一条通道）。 */}
        <UserMenu collapsed={collapsed} onOpenSettings={() => onNavigate('settings')} />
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
