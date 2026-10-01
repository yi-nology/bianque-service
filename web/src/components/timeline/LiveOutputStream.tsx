// 实时输出流（真流式观测面）：会话运行中从增量桶读正在生成的文本——正文分片优先
// （模型正在作答/撰写报告），否则思考分片（正在推理）。流式/树形两视图尾部挂载；
// 权威整段事件到达时桶被 store 吸收，本组件随之让位给时间线常规节点，回放零渲染。
import { useEffect, useMemo, useRef } from 'react';
import { BianquePulse } from '../shared/BianqueMark';
import { useSessionStore } from '../../store/sessionStore';
import type { DeltaBucket } from '../../store/sessionStore';

// 取正在生成的桶：正文/思考各取最大 iteration（节流器按轮收口，通常至多各一）。
function activeBuckets(
  deltas: Record<string, DeltaBucket>,
): { text?: DeltaBucket; reasoning?: DeltaBucket } {
  let text: DeltaBucket | undefined;
  let reasoning: DeltaBucket | undefined;
  let textIt = -1;
  let reasoningIt = -1;
  for (const [key, b] of Object.entries(deltas)) {
    if (!b.text) continue;
    const it = Number(key.split(':')[2]) || 0;
    if (key.startsWith('text:') && it >= textIt) {
      text = b;
      textIt = it;
    } else if (key.startsWith('reasoning:') && it >= reasoningIt) {
      reasoning = b;
      reasoningIt = it;
    }
  }
  return { text, reasoning };
}

// 跟随视口：内容增长贴底（用户上滚暂停跟随，滚回底部恢复）——与 ThoughtCard 同款。
function useFollowBottom(dep: unknown) {
  const ref = useRef<HTMLDivElement | null>(null);
  const follow = useRef(true);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const onScroll = () => {
      follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    };
    el.addEventListener('scroll', onScroll);
    return () => el.removeEventListener('scroll', onScroll);
  }, []);
  useEffect(() => {
    const el = ref.current;
    if (el && follow.current) el.scrollTop = el.scrollHeight;
  }, [dep]);
  return ref;
}

export function LiveOutputStream() {
  const deltas = useSessionStore((s) => s.deltas);
  const running = useSessionStore((s) => s.session?.status);
  const { text, reasoning } = useMemo(() => activeBuckets(deltas), [deltas]);
  const active = text ?? reasoning;
  const bodyRef = useFollowBottom(active?.text);

  if (running !== 'running' && running !== 'created') return null;
  if (!active || !active.text) return null;
  const isText = text !== undefined;

  return (
    <div
      className="fade-up"
      data-testid="live-output"
      style={{
        marginTop: 8, padding: '8px 12px', borderRadius: 8,
        border: '1px solid var(--border)', borderLeft: `3px solid ${isText ? '#1677ff' : '#5b8ff6'}`,
        background: 'var(--chart-bg)',
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 4, fontSize: 12, color: 'var(--text-secondary)' }}>
        {isText ? (
          <>
            <BianquePulse />
            <span style={{ color: '#1677ff' }}>正在输出</span>
          </>
        ) : (
          <>
            <BianquePulse />
            <span style={{ color: '#5b8ff6' }}>正在思考</span>
          </>
        )}
        <span style={{ fontSize: 11 }}>实时生成中 · 完成后以结构化结果为准</span>
      </div>
      <div
        ref={bodyRef}
        style={{
          maxHeight: 240, overflowY: 'auto', whiteSpace: 'pre-wrap', wordBreak: 'break-word',
          fontSize: 12, lineHeight: '20px', color: 'var(--text-secondary)',
        }}
      >
        {active.text}
      </div>
    </div>
  );
}
