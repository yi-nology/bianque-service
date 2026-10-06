// 登录/注册对话框（spec 2026-09-21-identity-isolation-accesslog）：登录态获取与
// 受控注册（邀请码闸门）双 tab；OIDC 实例加挂 SSO 入口（批次九十二，enabled 才渲染
// ——发起走全页 302 非 fetch，成功经 bootstrap ?token= 落库）。
// 品牌头（批次一百六十八）：葫芦标+一句话定位居中压在 tabs 上，首印象与欢迎台同源。
import { Button, Form, Input, Modal, Tabs, App as AntApp, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { clientId, errMsg } from '../../api/client';
import { oidcStatus } from '../../api/auth';
import { useAuthStore } from '../../store/authStore';
import { BianqueMark } from '../shared/BianqueMark';

export function LoginDialog() {
  const { message } = AntApp.useApp();
  const { loginOpen, setLoginOpen, setAnonEscaped, login, register } = useAuthStore();
  const [busy, setBusy] = useState(false);
  const [ssoEnabled, setSsoEnabled] = useState(false);

  // SSO 入口可用性：弹框打开时查一次（实例配置态；未配置即无按钮，本地形态零变化）。
  useEffect(() => {
    if (!loginOpen) return;
    oidcStatus().then((s) => setSsoEnabled(s.enabled)).catch(() => setSsoEnabled(false));
  }, [loginOpen]);

  const onLogin = async (values: { username: string; password: string }) => {
    setBusy(true);
    try {
      await login(values.username, values.password);
      message.success('已登录');
    } catch (e) {
      message.error(errMsg(e, '登录失败'));
    } finally {
      setBusy(false);
    }
  };

  const onRegister = async (values: { username: string; password: string; invite: string }) => {
    setBusy(true);
    try {
      await register(values.username, values.password, values.invite);
      message.success('注册成功，已登录');
    } catch (e) {
      message.error(errMsg(e, '注册失败'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={loginOpen}
      onCancel={() => {
        setAnonEscaped(true);
        setLoginOpen(false);
      }}
      footer={null}
      width={400}
      destroyOnClose
      title={null}
    >
      <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 4, margin: '2px 0 10px' }}>
        <BianqueMark size={40} />
        <Typography.Title level={4} style={{ margin: 0 }}>
          登录扁鹊
        </Typography.Title>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          智能运维诊断台 · 提问与管理功能需登录使用
        </Typography.Text>
      </div>
      <Tabs
        items={[
          {
            key: 'login',
            label: '登录',
            children: (
              <Form layout="vertical" onFinish={onLogin} disabled={busy}>
                <Form.Item name="username" rules={[{ required: true, message: '请输入用户名' }]}>
                  <Input placeholder="用户名" autoComplete="username" />
                </Form.Item>
                <Form.Item name="password" rules={[{ required: true, message: '请输入密码' }]}>
                  <Input.Password placeholder="密码" autoComplete="current-password" />
                </Form.Item>
                <Form.Item style={{ marginBottom: 4 }}>
                  <Button type="primary" htmlType="submit" block loading={busy}>
                    登录
                  </Button>
                </Form.Item>
                {ssoEnabled && (
                  <Form.Item style={{ marginBottom: 4 }}>
                    <Button
                      block
                      onClick={() => {
                        window.location.href = `/api/v1/auth/oidc/login?client_id=${encodeURIComponent(clientId())}`;
                      }}
                    >
                      企业账号登录（SSO）
                    </Button>
                  </Form.Item>
                )}
                <a
                  onClick={() => {
                    setAnonEscaped(true);
                    setLoginOpen(false);
                  }}
                  style={{ fontSize: 12, color: 'var(--text-tertiary, #999)' }}
                >
                  暂不登录（提问/管理功能需登录后使用）
                </a>
              </Form>
            ),
          },
          {
            key: 'register',
            label: '注册',
            children: (
              <Form layout="vertical" onFinish={onRegister} disabled={busy}>
                <Form.Item name="username" rules={[{ required: true, message: '请输入用户名' }, { min: 3, max: 32, message: '3-32 个字符' }]}>
                  <Input placeholder="用户名（3-32 字符）" autoComplete="username" />
                </Form.Item>
                <Form.Item name="password" rules={[{ required: true, message: '请输入密码' }, { min: 6, message: '至少 6 位' }]}>
                  <Input.Password placeholder="密码（至少 6 位）" autoComplete="new-password" />
                </Form.Item>
                <Form.Item name="invite" rules={[{ required: true, message: '请输入邀请码' }]}>
                  <Input placeholder="邀请码（向管理员索取）" />
                </Form.Item>
                <Form.Item style={{ marginBottom: 0 }}>
                  <Button type="primary" htmlType="submit" block loading={busy}>
                    注册并登录
                  </Button>
                </Form.Item>
              </Form>
            ),
          },
        ]}
      />
    </Modal>
  );
}
