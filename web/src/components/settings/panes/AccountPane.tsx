// 设置页·个人段「账户」Tab：当前身份展示 + 我的团队（首次给非 admin 用户团队可见性）。
import { useEffect, useState } from 'react';
import { Button, Card, Space, Tag, Typography } from 'antd';
import { myTeams } from '../../../api/teams';
import { useAuthStore } from '../../../store/authStore';

export function AccountPane() {
  const role = useAuthStore((s) => s.role);
  const identity = useAuthStore((s) => s.identity);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const [teams, setTeams] = useState<string[] | null>(null);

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

  return (
    <Card title="账户">
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <div>
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
            当前身份
          </Typography.Text>
          <Space size={8} style={{ marginTop: 4 }}>
            <Typography.Text strong style={{ fontSize: 14 }}>
              {identity}
            </Typography.Text>
            {role === 'admin' && <Tag color="gold">ADMIN</Tag>}
            {role === 'user' && <Tag>用户</Tag>}
          </Space>
        </div>
        {role === 'anonymous' ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            未登录：会话按浏览器匿名隔离且有每日额度限制。登录后不限次并可加入团队。
            <Button type="link" size="small" style={{ padding: 0 }} onClick={() => setLoginOpen(true)}>
              立即登录
            </Button>
          </Typography.Text>
        ) : (
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              我的团队
            </Typography.Text>
            <div style={{ marginTop: 4 }}>
              {teams === null ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  读取中…
                </Typography.Text>
              ) : teams.length === 0 ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  未加入任何团队（联系管理员添加成员）
                </Typography.Text>
              ) : (
                teams.map((t) => (
                  <Tag key={t} className="mono">
                    {t}
                  </Tag>
                ))
              )}
            </div>
            {role === 'admin' && (
              <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginTop: 8 }}>
                团队增删与成员管理在「设置 → 管理 → 团队」。
              </Typography.Text>
            )}
          </div>
        )}
      </Space>
    </Card>
  );
}
