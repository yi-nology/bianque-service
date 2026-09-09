// 扁鹊控制台布局壳：顶栏 / 会话列表 / 元信息条 / 事件时间线 / 输入条。
// 业务状态全部在 store，本文件只做组装与全局副作用（深链、401 回调）。
import { App as AntApp, Button, Empty, Layout, Spin } from 'antd';
import { useEffect, useState } from 'react';
import { PlusOutlined } from '@ant-design/icons';
import { getApproval } from './api/approvals';
import { setUnauthorizedHandler } from './api/client';
import { injectInput } from './api/sessions';
import { AppHeader } from './components/layout/AppHeader';
import { SessionList } from './components/layout/SessionList';
import { AuthModal } from './components/session/AuthModal';
import { Composer } from './components/session/Composer';
import { CreateSessionModal } from './components/session/CreateSessionModal';
import { SessionHeader } from './components/session/SessionHeader';
import { ErrorBoundary } from './components/shared/ErrorBoundary';
import { EventTimeline } from './components/timeline/EventTimeline';
import { useSessionEvents } from './hooks/useSessionEvents';
import { useSessionPolling } from './hooks/useSessionPolling';
import { useSessionStore } from './store/sessionStore';

const { Sider, Content } = Layout;

export default function App() {
  const { message } = AntApp.useApp();
  const selectedId = useSessionStore((s) => s.selectedId);
  const session = useSessionStore((s) => s.session);
  const selectSession = useSessionStore((s) => s.selectSession);
  const refreshSessions = useSessionStore((s) => s.refreshSessions);
  const [authOpen, setAuthOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);

  useSessionEvents(selectedId);
  const { refresh } = useSessionPolling();

  // 401 全局解耦：任意请求未鉴权时弹鉴权框
  useEffect(() => {
    setUnauthorizedHandler(() => setAuthOpen(true));
  }, []);

  // IM 卡片决策回链：/console#approval=<id> 深链直达对应会话
  useEffect(() => {
    const m = window.location.hash.match(/approval=([A-Za-z0-9_-]+)/);
    if (!m) return;
    getApproval(m[1])
      .then((a) => {
        if (a.session_id) selectSession(a.session_id);
      })
      .catch(() => {});
    history.replaceState(null, '', window.location.pathname);
  }, [selectSession]);

  const submitInput = async (text: string) => {
    if (!selectedId || !text.trim()) return;
    try {
      await injectInput(selectedId, text.trim());
      message.success('已注入，等待编排');
    } catch (e) {
      message.error(e instanceof Error ? e.message : '注入失败');
    }
  };

  return (
    <Layout style={{ height: '100vh' }}>
      <AppHeader onOpenAuth={() => setAuthOpen(true)} />
      <Layout>
        <Sider width={300} style={{ overflowY: 'auto' }}>
          <SessionList refresh={refresh} onCreate={() => setCreateOpen(true)} />
        </Sider>
        <Content style={{ display: 'flex', flexDirection: 'column', overflow: 'hidden' }}>
          {!selectedId ? (
            <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
              <Empty
                description={
                  <span>
                    左侧选择会话，或
                    <Button type="link" size="small" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
                      新建
                    </Button>
                    报障/巡检
                  </span>
                }
              />
            </div>
          ) : !session ? (
            <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
              <Spin tip="加载会话详情…" />
            </div>
          ) : (
            <>
              <SessionHeader session={session} />
              <ErrorBoundary>
                <EventTimeline />
              </ErrorBoundary>
              <Composer
                terminal={['succeeded', 'failed', 'timed_out', 'cancelled'].includes(session.status)}
                onSubmit={(t) => void submitInput(t)}
              />
            </>
          )}
        </Content>
      </Layout>

      <AuthModal
        open={authOpen}
        onClose={() => setAuthOpen(false)}
        onSaved={() => refreshSessions()}
      />
      <CreateSessionModal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        onCreated={(id) => {
          refreshSessions();
          selectSession(id);
          message.success('会话已创建，等待编排');
        }}
      />
    </Layout>
  );
}
