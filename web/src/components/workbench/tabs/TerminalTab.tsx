// 终端面板（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §6）。
//
// ⭐ 渲染层（TerminalView）与会话层（useTerminalSession）分离：前者只认
// onInput/onResize/onReady，**不知道 WebSocket 存在**——传输层换成本机 PTY /
// 目标主机 SSH 时，渲染层零改动。
import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Space, Tooltip } from 'antd';
import { DisconnectOutlined, PlayCircleOutlined } from '@ant-design/icons';
import { TerminalView } from '../terminal/TerminalView';
import { useTerminalSession } from '../terminal/useTerminalSession';

export function TerminalTab({ sessionId }: { sessionId: string }) {
  const term = useTerminalSession();
  const [ready, setReady] = useState(false);
  const sinkRef = useRef<((text: string) => void) | null>(null);

  // 渲染层就绪 → 把写出口交给会话层（会话层只管「收到 output 帧就写出去」）。
  const handleReady = useCallback(
    (write: (text: string) => void) => {
      sinkRef.current = write;
      term.setSink(write);
      setReady(true);
    },
    [term],
  );

  useEffect(() => {
    return () => term.setSink(null);
  }, [term]);

  // 首次就绪即连（不自动连：用户没点「连接」就开 shell 是错的默认值）。
  useEffect(() => {
    if (!ready) return;
    term.connect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready]);

  const st = term.session.status;
  const running = st === 'connected' || st === 'connecting' || st === 'reconnecting';

  return (
    <div className="terminal-pane">
      <div className="terminal-bar">
        <Space size={6}>
          <Button
            size="small"
            type={running ? 'default' : 'primary'}
            icon={running ? <DisconnectOutlined /> : <PlayCircleOutlined />}
            onClick={running ? term.disconnect : term.connect}
            disabled={!ready}
          >
            {running ? '断开' : '连接'}
          </Button>
          <span className={`terminal-status terminal-status-${st}`}>
            {st === 'connected'
              ? '已连接'
              : st === 'connecting'
                ? '连接中…'
                : st === 'reconnecting'
                  ? '重连中…'
                  : st === 'error'
                    ? '连接失败'
                    : st === 'closed'
                      ? '已断开'
                      : '未连接'}
          </span>
          {term.session.exitCode !== null && (
            <span className="mono terminal-exit">退出码 {term.session.exitCode}</span>
          )}
        </Space>
        <span className="terminal-hint mono">
          {sessionId ? `会话 ${sessionId}` : '未选择会话'}
        </span>
      </div>
      {term.session.error && (
        <div className="terminal-error" role="alert">
          {term.session.error}
        </div>
      )}
      <div className="terminal-body">
        <TerminalView
          onInput={term.sendInput}
          onResize={term.sendResize}
          onReady={handleReady}
        />
      </div>
      <div className="terminal-foot">
        <Tooltip title="终端面缺省关闭，需在服务端配置 console.terminal.enabled 且以 admin 身份访问">
          <span className="mono">本机 PTY · admin 专属 · 缺省关闭</span>
        </Tooltip>
      </div>
    </div>
  );
}
