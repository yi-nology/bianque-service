// 侧栏底部身份菜单（octop AvatarDropdown 形态，AvatarDropdown.tsx / .module.less:142-175）：
// 一行「头像 + 用户名 + 下拉箭头」点击弹 260px 菜单——设置 / 明暗切换 / 退出登录全收进
// 菜单里，侧栏底部不再平铺图标按钮（octop 侧栏底部没有独立设置钮与主题钮）。
// 匿名态没有身份可展开：给一个直白的「登录 / 注册」入口（与顶栏动作槽同一条通道）。
import { LogoutOutlined, MoonOutlined, SettingOutlined, SunOutlined } from '@ant-design/icons';
import { Button, Popover, Tag } from 'antd';
import type { ReactNode } from 'react';
import { useAuthStore } from '../../store/authStore';
import { useThemeStore } from '../../store/themeStore';

export function UserMenu({
  collapsed,
  onOpenSettings,
}: {
  collapsed: boolean;
  onOpenSettings: () => void;
}) {
  const identity = useAuthStore((s) => s.identity);
  const role = useAuthStore((s) => s.role);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const logout = useAuthStore((s) => s.logout);
  const mode = useThemeStore((s) => s.mode);
  const toggle = useThemeStore((s) => s.toggle);
  const loggedIn = role === 'admin' || role === 'user';

  if (!loggedIn) {
    return (
      <div className="side-user">
        <Button type="text" size="small" onClick={() => setLoginOpen(true)}>
          未登录 · 点此登录
        </Button>
      </div>
    );
  }

  const roleLabel = role === 'admin' ? '管理员' : '成员';
  const menu: ReactNode = (
    <div className="user-menu">
      <div className="user-menu-head">
        <div className="user-menu-name">{identity}</div>
        <Tag color={role === 'admin' ? 'gold' : 'default'} style={{ fontSize: 12, borderRadius: 6 }}>
          {roleLabel}
        </Tag>
      </div>
      <div className="user-menu-sep" />
      <button type="button" className="user-menu-item" onClick={onOpenSettings}>
        <SettingOutlined />
        <span>设置</span>
      </button>
      <button type="button" className="user-menu-item" onClick={() => toggle()}>
        {mode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
        <span>{mode === 'dark' ? '切换为明亮模式' : '切换为暗黑模式'}</span>
      </button>
      <div className="user-menu-sep" />
      <button type="button" className="user-menu-item user-menu-item--danger" onClick={() => void logout()}>
        <LogoutOutlined />
        <span>退出登录</span>
      </button>
    </div>
  );

  const trigger = (
    <button type="button" className="side-user-trigger" aria-label="账户菜单" title={collapsed ? identity : undefined}>
      <span className="side-user-avatar" aria-hidden>
        {(identity || '?').slice(0, 1).toUpperCase()}
      </span>
      {!collapsed && (
        <>
          <span className="side-user-name">{identity}</span>
          <span className="side-user-caret" aria-hidden>
            ⌄
          </span>
        </>
      )}
    </button>
  );

  // 折叠态只留头像：Popover 触发器必须能接 ref（Tooltip 包一层会断链），
  // 折叠态的辨识靠按钮 title。
  return (
    <Popover content={menu} placement="topLeft" trigger="click">
      {trigger}
    </Popover>
  );
}
