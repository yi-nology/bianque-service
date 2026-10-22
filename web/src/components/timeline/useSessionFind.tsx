// 会话内查找簇（从 EventTimeline.tsx 拆出，批次四百零四）。
//
// # 本簇是什么
//
// 会话内全文查找（⌘F）：多词 AND 匹配 + 1/N 计数 + Enter/Shift+Enter 循环定位 +
// 命中闪烁 + 视图切换时游标归零。对标 ZCode TaskFindDialog 的 1/N 计数与 Enter 循环。
//
// # 为什么拆
//
// 查找面**自成一域**（一套状态 + 一条定位链 + 一块浮条 UI），此前与「装配三视图」
// 挤在同一文件里：改三视图的渲染要小心别碰查找的游标语义，反之亦然。
// 拆出后查找面可以**单独测**（不必渲染整条时间线）。
import { Button } from 'antd';
import { ArrowDownOutlined, ArrowUpOutlined, CloseOutlined, SearchOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useMemo, useState } from 'react';

export interface SessionFind {
  query: string;
  cursor: number;
  matches: number[];
  setQuery: (q: string) => void;
  /** 循环定位（dir=1 下一处 / -1 上一处）。 */
  step: (dir: 1 | -1) => void;
  /** 切视图=整批匹配集换血：游标回零，否则 3/7 的游标会停在新集合之外。 */
  resetCursor: () => void;
}

/**
 * useSessionFind 会话内查找状态与定位链。
 *
 * texts：当前视图的可查找文本源（流式/树形/思维流三视图各自给一份——**索引与渲染严格同序**，
 * 见 EventTimeline 的 treeFind/thoughtFind/flat.texts）。
 * scrollRef：消息滚动容器的 ref（命中锚点 [data-find="i"] 在其内）。
 */
export function useSessionFind(props: { texts: string[]; scrollRef: React.RefObject<HTMLElement | null> }): SessionFind {
  const { texts, scrollRef } = props;
  const [query, setQueryState] = useState('');
  const [cursor, setCursor] = useState(0);

  // 查找匹配（多词 AND）
  const matches = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return [] as number[];
    const words = q.split(/\s+/);
    const idx: number[] = [];
    texts.forEach((t, i) => {
      const hay = t.toLowerCase();
      if (words.every((w) => hay.includes(w))) idx.push(i);
    });
    return idx;
  }, [texts, query]);

  const scrollToMatch = useCallback(
    (idx: number) => {
      const el = scrollRef.current?.querySelector(`[data-find="${idx}"]`);
      if (!el) return;
      el.scrollIntoView({ block: 'center', behavior: 'smooth' });
      el.classList.add('find-flash');
      setTimeout(() => el.classList.remove('find-flash'), 1200);
    },
    [scrollRef],
  );

  useEffect(() => {
    const idx = matches[cursor];
    if (idx === undefined) return;
    const raf = requestAnimationFrame(() => scrollToMatch(idx));
    return () => cancelAnimationFrame(raf);
  }, [cursor, matches, scrollToMatch]);

  const setQuery = useCallback((q: string) => {
    setQueryState(q);
    setCursor(0);
  }, []);

  const step = useCallback(
    (dir: 1 | -1) => {
      if (matches.length === 0) return;
      const next = (cursor + dir + matches.length) % matches.length;
      setCursor(next);
    },
    [matches.length, cursor],
  );

  const resetCursor = useCallback(() => setCursor(0), []);

  return { query, cursor, matches, setQuery, step, resetCursor };
}

/** 查找浮条（右上角）：输入 + 1/N 计数 + 上/下一处 + 关闭。 */
export function SessionFindBar(props: {
  query: string;
  cursor: number;
  matchCount: number;
  onQueryChange: (q: string) => void;
  onStep: (dir: 1 | -1) => void;
  onClose: () => void;
}) {
  const { query, cursor, matchCount, onQueryChange, onStep, onClose } = props;
  return (
    <div
      style={{
        position: 'absolute', top: 40, right: 16, zIndex: 6,
        display: 'flex', alignItems: 'center', gap: 4, padding: '4px 6px',
        background: 'var(--chart-bg)', border: '1px solid var(--border)',
        borderRadius: 8, boxShadow: '0 4px 12px rgba(0,0,0,0.12)',
      }}
    >
      <SearchOutlined style={{ color: 'var(--text-secondary)', fontSize: 12 }} />
      <input
        autoFocus
        value={query}
        onChange={(e) => onQueryChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            onStep(e.shiftKey ? -1 : 1);
          } else if (e.key === 'Escape') {
            onClose();
          }
        }}
        placeholder="会话内查找…"
        style={{ width: 180, fontSize: 12, border: 'none', outline: 'none', background: 'transparent', color: 'var(--text-strong)' }}
      />
      <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', whiteSpace: 'nowrap' }}>
        {query.trim() ? (matchCount ? `${cursor + 1}/${matchCount}` : '无匹配') : ''}
      </span>
      <Button size="small" type="text" icon={<ArrowUpOutlined />} disabled={!matchCount} onClick={() => onStep(-1)} aria-label="上一处" />
      <Button size="small" type="text" icon={<ArrowDownOutlined />} disabled={!matchCount} onClick={() => onStep(1)} aria-label="下一处" />
      <Button size="small" type="text" icon={<CloseOutlined />} onClick={onClose} aria-label="关闭查找" />
    </div>
  );
}
