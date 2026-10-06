// 只读分享页（#/share/<token>）：解析 token → 只读打开对应会话（时间线/报告/工具审计）。
// 无输入台、无操作面——链接持有者只能看。详情拉取/SSE 回放/时间线渲染与控制台同源复用，
// 仅去掉输入与操作能力；查看会覆盖查看者当前选中的会话（内网协作语义，可接受）。
import { Alert, Spin, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { resolveSessionShare } from '../../api/sessions';
import { errMsg, setToken, token as currentToken } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import { useSessionEvents } from '../../hooks/useSessionEvents';
import { SessionHeader } from './SessionHeader';
import { TargetPendingCard } from './TargetPendingCard';
import { EventTimeline } from '../timeline/EventTimeline';

export function ShareView({ token }: { token: string }) {
  const session = useSessionStore((s) => s.session);
  const selectSession = useSessionStore((s) => s.selectSession);
  const [sid, setSid] = useState<string | null>(null);
  const [resolveError, setResolveError] = useState('');
  useSessionEvents(sid);

  useEffect(() => {
    let alive = true;
    resolveSessionShare(token)
      .then((r) => {
        if (!alive) return;
        // auth.enabled 下匿名持有者无 Bearer：注入 resolve 签发的只读分享 JWT
        //（role=anonymous，仅在活跃分享豁免下可读本会话；撤销即失效）。已登录
        // 用户保留自己的 token 不覆盖。
        if (!currentToken() && r.share_token) setToken(r.share_token);
        setSid(r.session_id);
        void selectSession(r.session_id);
      })
      .catch((e) => alive && setResolveError(errMsg(e, '分享不存在或已撤销')));
    return () => {
      alive = false;
    };
  }, [token]); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div style={{ height: '100vh', display: 'flex', flexDirection: 'column', overflow: 'hidden' }}>
      {/* 单行紧凑横幅（批次一百五十七）：两行 description 版把对话首屏压掉 ~110px，
          只读语义一句话说得清 */}
      <Alert
        type="info"
        showIcon
        message="只读分享：可查看该会话的时间线与报告，无法输入或操作；链接由创建者撤销后失效。"
        style={{ flex: 'none', borderRadius: 0 }}
 />
      {resolveError ? (
        <Typography.Text type="danger" style={{ padding: 16 }}>{resolveError}</Typography.Text>
      ) : session ? (
        <>
          <SessionHeader session={session} readonly />
          <TargetPendingCard session={session} readonly />
          <EventTimeline readonly />
        </>
      ) : (
        <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
          <Spin size="large" />
        </div>
      )}
    </div>
  );
}
