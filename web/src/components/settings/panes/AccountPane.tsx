// 设置页·个人段「账户」Tab（批次六百一十五重设计）：身份 + 口令 + 我的团队。
// 此前只有「身份展示 + 团队标签」两块裸文本，改密入口只藏在侧栏用户菜单里——
// 账户页看不见「怎么改口令」是最典型的粗制形态。现在：身份卡带角色说明与改密按钮，
// 团队卡带空态引导与「团队管理」直达（team 页非 adminOnly，团队长可自助）。
import { useEffect, useState } from 'react';
import { Button, Descriptions, Space, Tag, Typography } from 'antd';
import { KeyOutlined } from '@ant-design/icons';
import { myTeams } from '../../../api/teams';
import { useAuthStore } from '../../../store/authStore';
import { ChangePasswordModal } from '../../layout/ChangePasswordModal';
import { SettingCard } from '../ui';

const ROLE_TEXT: Record<string, { tag: string; color?: string; desc: string }> = {
  admin: { tag: 'ADMIN', color: 'gold', desc: '平台管理：可进入设置页平台段（模型/治理/通知）与管理段全部资产。' },
  user: { tag: '用户', desc: '可创建工作流与会话、加入团队；平台配置与全局面板仅 admin 可见。' },
  anonymous: { tag: '匿名', desc: '会话按浏览器锚定、仅自己可见，每日提问有额度限制。' },
};

export function AccountPane() {
  const role = useAuthStore((s) => s.role);
  const identity = useAuthStore((s) => s.identity);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const [teams, setTeams] = useState<string[] | null>(null);
  const [pwdOpen, setPwdOpen] = useState(false);

  useEffect(() => {
    if (role === 'anonymous') return;
    let alive = true;
    void myTeams()
      .then((r) => alive && setTeams(r.slugs ?? []))
      .catch(() => alive && setTeams([]));
    return () => {
      alive = false;
    };
  }, [role]);

  const roleInfo = ROLE_TEXT[role] ?? ROLE_TEXT.user;
  return (
    <>
      <SettingCard
        title="身份与安全"
        desc="当前登录身份与角色权限范围；口令可在此自助修改。"
      >
        <Descriptions column={1} size="small" colon={false} styles={{ label: { width: 96, color: 'var(--fn-text-secondary)' } }}>
          <Descriptions.Item label="当前身份">
            <Space size={8}>
              <Typography.Text strong style={{ fontSize: 14 }}>{identity}</Typography.Text>
              <Tag color={roleInfo.color}>{roleInfo.tag}</Tag>
            </Space>
          </Descriptions.Item>
          <Descriptions.Item label="权限范围">
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>{roleInfo.desc}</Typography.Text>
          </Descriptions.Item>
        </Descriptions>
        {role === 'anonymous' ? (
          <div className="settings-pane-inline-actions">
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              未登录：登录后不限提问次数，并可加入团队共享资产。
            </Typography.Text>
            <Button type="primary" onClick={() => setLoginOpen(true)}>登录 / 注册</Button>
          </div>
        ) : (
          <div className="settings-pane-inline-actions">
            <Button icon={<KeyOutlined />} onClick={() => setPwdOpen(true)}>修改口令</Button>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              初始口令状态下服务端会强制先改密（其余 API 暂不可用）。
            </Typography.Text>
          </div>
        )}
        <ChangePasswordModal open={pwdOpen} onClose={() => setPwdOpen(false)} />
      </SettingCard>

      <SettingCard
        title="我的团队"
        desc="当前加入的团队（团队作用域决定可见的工作流、知识库与记忆档案）。"
        extra={
          role !== 'anonymous' ? (
            <Button size="small" onClick={() => { window.location.hash = '#/settings?tab=teams'; }}>
              团队管理
            </Button>
          ) : undefined
        }
      >
        {role === 'anonymous' ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            匿名身份不归属团队。登录后可接受团队邀请或由管理员加入团队。
          </Typography.Text>
        ) : teams === null ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>读取中…</Typography.Text>
        ) : teams.length === 0 ? (
          <div className="settings-pane-empty">
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              未加入任何团队。团队长可在「团队管理」里创建团队并添加成员。
            </Typography.Text>
          </div>
        ) : (
          <Space size={8} wrap>
            {teams.map((t) => (
              <Tag key={t} className="mono">{t}</Tag>
            ))}
          </Space>
        )}
      </SettingCard>
    </>
  );
}