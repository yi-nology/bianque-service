// 终端渲染层（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §6.1）。
//
// ⭐ **本文件完全不知道 WebSocket 存在**——它只认三个回调：onInput/onResize/
// onReady。这是照 octop 最值得抄的一条分层纪律（它的 TerminalView 因此能被
// ADB shell 面板零成本复用）。传输层换成本机 PTY / 目标主机 SSH 时，本文件不动。
//
// ⭐ 两个必须做的 xterm 细节（都是实测踩过的坑）：
//   1. ResizeObserver 回调里**显式跳过宽高为 0**——父容器 display:none 时
//      fit 会把终端压成 1 行（面板在 tab 间 hidden 切换时必现）。
//   2. 激活时 **80ms 延迟重 fit**——display:none↔flex 切换后布局未稳就 fit 同样会错行。
import { useEffect, useRef } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';

export interface TerminalViewProps {
  /** 用户输入（按键序列）。 */
  onInput: (data: string) => void;
  /** 尺寸变化（列/行）。 */
  onResize: (cols: number, rows: number) => void;
  /** 实例就绪（可写输出）。 */
  onReady?: (write: (text: string) => void, reset: () => void) => void;
  /** 主题（明暗两套）。 */
  dark?: boolean;
  /** 字号。 */
  fontSize?: number;
}

const LIGHT_THEME = {
  background: '#ffffff',
  foreground: '#1f2328',
  cursor: '#1f2328',
  selectionBackground: 'rgba(232,93,117,0.25)',
};
const DARK_THEME = {
  background: '#16181d',
  foreground: '#e6e6e6',
  cursor: '#e6e6e6',
  selectionBackground: 'rgba(232,93,117,0.35)',
};

export function TerminalView({ onInput, onResize, onReady, dark = true, fontSize = 13 }: TerminalViewProps) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  // 回调走 ref：xterm 的监听器只注册一次，但要永远调最新版本。
  const cbRef = useRef({ onInput, onResize, onReady });
  cbRef.current = { onInput, onResize, onReady };

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    const term = new Terminal({
      fontFamily: '"JetBrains Mono", "Fira Code", Menlo, Consolas, monospace',
      fontSize,
      lineHeight: 1.3,
      scrollback: 5000,
      // PTY 常只发 LF：转成 CRLF，否则残留行会往上长一格。
      convertEol: true,
      theme: dark ? DARK_THEME : LIGHT_THEME,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    termRef.current = term;
    fitRef.current = fit;

    const disposeData = term.onData((d) => cbRef.current.onInput(d));
    const disposeResize = term.onResize(({ cols, rows }) => cbRef.current.onResize(cols, rows));

    const ro = new ResizeObserver(() => {
      // ⭐ 显式拒绝 0 尺寸：display:none 时 fit 会把终端压成 1 行。
      const r = host.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) return;
      try {
        fit.fit();
      } catch {
        // fit 在容器未布局时可能抛错——忽略（下次回调会再试）。
      }
    });
    ro.observe(host);

    // 首帧 fit：等一帧让容器有尺寸。
    const t = window.setTimeout(() => {
      try {
        fit.fit();
      } catch {
        /* 同上 */
      }
      cbRef.current.onReady?.(
        (text: string) => term.write(text),
        () => term.reset(),
      );
    }, 0);

    return () => {
      window.clearTimeout(t);
      ro.disconnect();
      disposeData.dispose();
      disposeResize.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
    // 主题/字号变更不重建实例（重建会丢 scrollback）——单独一个 effect 处理。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 主题热切换：只改 options，不重建实例（保住 scrollback）。
  useEffect(() => {
    const t = termRef.current;
    if (t) t.options.theme = dark ? DARK_THEME : LIGHT_THEME;
  }, [dark]);

  // 激活时延迟重 fit（display:none↔flex 切换的经典坑）。
  useEffect(() => {
    const t = window.setTimeout(() => {
      try {
        fitRef.current?.fit();
      } catch {
        /* 容器未布局时忽略 */
      }
    }, 80);
    return () => window.clearTimeout(t);
  }, []);

  return <div ref={hostRef} className="terminal-host" data-testid="terminal-host" />;
}
