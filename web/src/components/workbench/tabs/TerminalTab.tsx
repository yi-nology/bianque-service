// 终端面板（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §6）。
//
// ⭐ 渲染层（TerminalView）与会话层（useTerminalSession）分离：前者只认
// onInput/onResize/onReady，**不知道 WebSocket 存在**——传输层换成本机 PTY /
// 目标主机 SSH 时，渲染层零改动（阶段四即靠这条）。
//
// ⭐ 目标二选一：**本机**（扁鹊服务端 shell）/ **目标主机**（会话诊断目标）。
// 目标主机的地址由**服务端从会话解析**（客户端只传「目标种类」）——客户端不能
// 指定任意主机，那��横向移动面。
import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Segmented, Space, Tooltip } from 'antd';
import { DisconnectOutlined, PlayCircleOutlined } from '@ant-design/icons';
import { TerminalView } from '../terminal/TerminalView';
import { useTerminalSession } from '../terminal/useTerminalSession';
import { useSessionStore } from '../../../store/sessionStore';
import type { TerminalTarget } from '../../../api/terminal';

export function TerminalTab({ sessionId }: { sessionId: string }) {
  const host = useSessionStore((s) => s.session?.host ?? '');
  const term = useTerminalSession(sessionId);
  const [ready, setReady] = useState(false);
  const [target, setTarget] = useState<TerminalTarget>('local');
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

  const st = term.session.status;
  const running = st === 'connected' || st === 'connecting' || st === 'reconnecting';

  return (
    <div className="terminal-pane">
      <div className="terminal-bar">
        <Space size={6}>
          <Segmented
            size="small"
            value={target}
            onChange={(v) => {
              const nt = v as TerminalTarget;
              if (nt === 'host' && !host) return;
              // 换目标 ⇒ 先断开（当前连接属于旧目标）。
              if (running) term.disconnect();
              setTarget(nt);
            }}
            options={[
              { label: '本机', value: 'local' },
              { label: '目标主机', value: 'host', disabled: !host },
            ]}
          />
          <Button
            size="small"
            type={running ? 'default' : 'primary'}
            icon={running ? <DisconnectOutlined /> : <PlayCircleOutlined />}
            onClick={running ? term.disconnect : () => term.connect(target)}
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
          {target === 'host' ? `目标 ${host}` : '本机'} · {sessionId ? `会话 ${sessionId}` : '未选择会话'}
        </span>
      </div>
      {term.session.error && (
        <div className="terminal-error" role="alert">
          {term.session.error}
        </div>
      )}
      <div className="terminal-body">
        <TerminalView onInput={term.sendInput} onResize={term.sendResize} onReady={handleReady} />
      </div>
      <div className="terminal-foot">
        <Tooltip title="终端面缺省关闭，需在服务端配置 console.terminal.enabled 且以 admin 身份访问">
          <span className="mono">
            {target === 'host' ? '目标主机 SSH 交互式 shell' : '本机 PTY'} · admin 专属 · 缺省关闭
          </span>
        </Tooltip>
      </div>
    </div>
  );
}
