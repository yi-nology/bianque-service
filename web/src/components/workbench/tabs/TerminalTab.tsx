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
import { fetchTerminalCapability } from '../../../api/terminal';
import type { TerminalCapability, TerminalTarget } from '../../../api/terminal';

export function TerminalTab({ sessionId }: { sessionId: string }) {
  const host = useSessionStore((s) => s.session?.host ?? '');
  const term = useTerminalSession(sessionId);
  const [ready, setReady] = useState(false);
  const [target, setTarget] = useState<TerminalTarget>('local');
  const sinkRef = useRef<((text: string) => void) | null>(null);

  // 能力探测（批次四百七十一）：终端面**缺省硬关**，此前 UI 无从得知 ⇒ 展示一个
  // 可点的主按钮「连接」，用户点了才知没开，且状态显示误导性的「连接失败」
  // （服务端从未尝试连接，压根没开）。⇒ 先探测再渲染。
  // ⚠️ 探测失败（null）按「未知」处理：**不禁用**按钮——真连接失败会给出真实错误，
  //   探测只是增强不是闸门（否则探测接口一挂，终端就彻底不可用了）。
  const [cap, setCap] = useState<TerminalCapability | null>(null);
  useEffect(() => {
    let alive = true;
    void fetchTerminalCapability().then((c) => {
      if (alive) setCap(c);
    });
    return () => {
      alive = false;
    };
  }, []);

  // 渲染层就绪 → 把写出口交给会话层（会话层只管「收到 output 帧就写出去」）。
  // ⚠️ 依赖收窄到**稳定的 setSink**（批次四百七十一）：此前依赖整个 `term` 对象，
  //   而 hook 返回的是新对象字面量 ⇒ 每次渲染都重建 handleReady ⇒ 且下面的 cleanup
  //   每次渲染都执行 ⇒ **sink 被反复清空** ⇒ output 帧写不进 xterm（实弹：终端
  //   显示「已连接」但屏幕上一个字符都没有）。⇒ 依赖稳定的 setSink 回调本身。
  const setSink = term.setSink;
  const handleReady = useCallback(
    (write: (text: string) => void) => {
      sinkRef.current = write;
      setSink(write);
      setReady(true);
    },
    [setSink],
  );

  useEffect(() => {
    return () => setSink(null);
  }, [setSink]);

  const st = term.session.status;
  const running = st === 'connected' || st === 'connecting' || st === 'reconnecting';
  // 不可用（探测到未开或无权限）⇒ 禁用连接并说明原因。
  const blocked = cap !== null && !cap.usable;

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
          <Tooltip title={blocked ? (cap?.reason ?? '') : undefined}>
            <Button
              size="small"
              type={running ? 'default' : 'primary'}
              icon={running ? <DisconnectOutlined /> : <PlayCircleOutlined />}
              onClick={running ? term.disconnect : () => term.connect(target)}
              disabled={!ready || blocked}
            >
              {running ? '断开' : '连接'}
            </Button>
          </Tooltip>
          <span className={`terminal-status terminal-status-${st}`}>
            {blocked
              ? '不可用'
              : st === 'connected'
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
      {blocked && (
        <div className="terminal-error" role="alert">
          {cap?.reason}
        </div>
      )}
      {term.session.error && !blocked && (
        <div className="terminal-error" role="alert">
          {term.session.error}
        </div>
      )}
      <div className="terminal-body">
        {blocked ? (
          // 不可用时**不再渲染空黑区**（此前是一片无任何说明的空白）⇒ 给可行动说明。
          <div className="terminal-unavailable">
            <div className="terminal-unavailable-title">终端面不可用</div>
            <div className="terminal-unavailable-detail">{cap?.reason}</div>
            <div className="terminal-unavailable-hint">
              {cap?.enabled === false
                ? '终端面缺省关闭（开启即等于把服务端 shell 交给浏览器用户，判定权在管理员）。请在服务端配置 console.terminal.enabled 后重启平台。'
                : '当前身份没有终端面权限（能力词 console.terminal，通常仅 admin 角色具备）。'}
            </div>
          </div>
        ) : (
          <TerminalView onInput={term.sendInput} onResize={term.sendResize} onReady={handleReady} />
        )}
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
