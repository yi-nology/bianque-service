// 页面标题行（octop PageShell 标题行契约，PageShell.tsx:77-92 / :139-172）：
// 桌面端**没有全局顶栏**——页头是每个页面自己的标题行：主标题 20px/600 + 副标题
// 13px 次级色（距标题 4px），右侧是动作槽（身份徽标 / 退出 / 登录）。
// 会话选中态不渲染本行——SessionHeader 即该视图的页头（标题+元信息一体，不重复占行），
// SSE 断连指示随选中会话挂在 SessionHeader；此处只在无选中场景兜底展示资产页断连。
import { Button, Tag, Tooltip } from 'antd';
import { useEffect, useState } from 'react';
import { routeLabel, SETTINGS_TAB_KEYS, VIEW_SUBTITLES, visibleSettingsTabs } from '../../routes';
import { useAuthStore } from '../../store/authStore';
import { usePageHeaderStore } from '../../store/pageHeaderStore';
import { ConnectionChip } from '../shared/ConnectionChip';
import { ChangePasswordModal } from './ChangePasswordModal';
import type { AssetView } from '../../store/assetNavStore';

// 设置页资产段标题（批次一百二十五）：资产 Tab 只变 hash 不变 view（assetNav 停在
// settings），标题要跟随 tab——本组件自听 hashchange 读 ?tab= 换算标签。
function readSettingsTabLabel(): string | null {
  const m = window.location.hash.match(/[?&]tab=([a-z]+)/);
  const k = m?.[1];
  return k && (SETTINGS_TAB_KEYS as readonly string[]).includes(k) ? routeLabel(k as AssetView) : null;
}

export function TopBar({ view, showDisconnect }: { view: AssetView; showDisconnect: boolean }) {
  const identity = useAuthStore((s) => s.identity);
  const role = useAuthStore((s) => s.role);
  const remaining = useAuthStore((s) => s.remaining);
  const defaultPassword = useAuthStore((s) => s.defaultPassword);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const logout = useAuthStore((s) => s.logout);
  const loggedIn = role === 'admin' || role === 'user';
  const headerActions = usePageHeaderStore((s) => s.actions);
  const [rawTab, setRawTab] = useState<string | null>(readSettingsTabLabel);
  // 改密弹窗（批次四百四十三）：初始口令治理的前端出口——服务端强制改密时，**没有这个
  // 弹窗就等于把用户锁在门外**（除改密面外一律 403）。
  const [pwdOpen, setPwdOpen] = useState(false);
  useEffect(() => {
    const onHash = () => setRawTab(readSettingsTabLabel());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);
  // 角色钳制与 useSettingsTab 同源（visibleSettingsTabs）：深链到当前角色**不可见**的
  // 资产段时，设置页内容会回落「外观」，而标题若照 hash 写就会与内容打架
  // （标题「设置 · 记忆档案」/ 内容「外观」——实弹）。
  const settingsTabLabel = rawTab && visibleSettingsTabs(role).includes(rawTab as AssetView) ? rawTab : null;
  const title =
    view === 'sessions'
      ? '会话'
      : view === 'settings' && settingsTabLabel
        ? `设置 · ${routeLabel(settingsTabLabel as AssetView)}`
        : routeLabel(view);
  const subtitle = view === 'settings' && settingsTabLabel ? '平台配置' : VIEW_SUBTITLES[view];

  return (
    <div className="page-title-row">
      <div className="page-title-block">
        <div className="page-title-head">
          <h1 className="page-title">{title}</h1>
          {showDisconnect && <ConnectionChip />}
        </div>
        {subtitle && <div className="page-subtitle">{subtitle}</div>}
      </div>
      <div className="page-title-actions">
        {/* 视图发布的标题行动作（octop PageShell 的 pathTabs/actions 槽）：工作流页的
            Tab 切换器等在这里渲染——octop 桌面端的页头就是「标题 + 右侧动作」一行。 */}
        {headerActions}
        {loggedIn ? (
          <>
            {role === 'admin' && <Tag color="gold">ADMIN</Tag>}
            {defaultPassword && (
              <Tooltip title="当前为初始口令，服务端已强制改密（其余 API 暂不可用）——点这里改">
                <Tag color="red" style={{ cursor: 'pointer' }} onClick={() => setPwdOpen(true)}>
                  默认口令
                </Tag>
              </Tooltip>
            )}
            <span className="page-title-identity">{identity}</span>
            <Button size="small" onClick={() => setPwdOpen(true)}>
              修改密码
            </Button>
            <Button size="small" onClick={() => logout()}>
              退出
            </Button>
          </>
        ) : (
          <>
            <Tooltip title="匿名身份按浏览器锚定，会话仅自己可见；每日提问有额度限制，登录后不限">
              <Tag color={remaining === 0 ? 'red' : 'default'}>
                匿名{remaining >= 0 ? `·还可问 ${remaining} 次` : ''}
              </Tag>
            </Tooltip>
            <Button size="small" type="primary" onClick={() => setLoginOpen(true)}>
              登录 / 注册
            </Button>
          </>
        )}
      </div>
      {/* 改密弹窗（批次四百四十三）：初始口令治理的前端出口。 */}
      <ChangePasswordModal open={pwdOpen} onClose={() => setPwdOpen(false)} />
    </div>
  );
}
