// 执行过程观测流：思考气泡 / 中间答复 / 工具调用与返回 / 执行命令终端块。
// 由 StepNode（单步骤）与 SpecialistGroup（专家组合并流）共用。
// RoundFeed 是 DeepSeek 式"LLM 轮次"视图（思考→工具→答复为一轮），StepNode 专用。
// 行组件带值相等 memo：每条 SSE 事件都会全量重建时间线 VM（行对象引用全变），
// 按字段值比较跳过未变行——高频观测流下这是长会话渲染卡顿的主要缓解。
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import { Typography } from 'antd';
import { BulbOutlined, CodeOutlined, MessageOutlined, ToolOutlined } from '@ant-design/icons';
import { PRE_TEXT_STYLE } from '../../theme';
import type { ObservationVM, RoundVM } from '../../types/domain';
import { buildRounds } from '../../utils/rounds';
import { formatTokens } from '../../utils/usage';

const PRE_STYLE: React.CSSProperties = {
  margin: '4px 0 0',
  fontSize: 11,
  color: 'var(--text-secondary)',
  ...PRE_TEXT_STYLE,
};

// 思考/答复气泡的色调对（容器左边框+底色成对出现，单源防漂移）。
const BUBBLE_TONE = {
  thought: { border: '#5b8ff6', bg: 'rgba(91,143,246,0.06)' },
  reply: { border: '#3fb950', bg: 'rgba(63,185,80,0.06)' },
} as const;

// ObsBubble 思考/中间答复气泡单源：容器样式 + N 行展开收起段落（三处消费的复制面）。
// 头部内容各视图语义各异（行内「agent·思考」标签 / agent+轮次+时钟的流式头），由调用方
// 以 icon+header 注入；muted=思考（斜体弱化），中间答复正色；rows=收起态行数
// （对标 ZCode reasoning 一行式：思考在观测流里默认收一行，专读思考流仍 6 行）。
export function ObsBubble({ tone, icon, header, text, muted, rows = 6 }: {
  tone: keyof typeof BUBBLE_TONE;
  icon: React.ReactNode;
  header: React.ReactNode;
  text: string;
  muted?: boolean;
  rows?: number;
}) {
  const t = BUBBLE_TONE[tone];
  return (
    <div style={{ borderLeft: `3px solid ${t.border}`, padding: '4px 10px', background: t.bg, borderRadius: 4 }}>
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        {icon}
        {header}
      </Typography.Text>
      <Typography.Paragraph
        italic={muted}
        type={muted ? 'secondary' : undefined}
        style={{ marginBottom: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}
        ellipsis={{ rows, expandable: 'collapsible', symbol: (expanded) => (expanded ? '收起' : '展开') }}
      >
        {text}
      </Typography.Paragraph>
    </div>
  );
}

// args 是 JSON 串：能 parse 就美化，不能就原文
function prettyJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

// 输出视口（对标 ZCode ToolLayout 输出 5 行视口+吸底）：收起态限高、默认吸底显示
// 尾部（排障主证据=最后几行/错误），上滚脱离底部出现渐隐提示「下方还有」；展开看全文。
// 输出本体不截断——视口只是阅读面收敛，展开后全文原样在 DOM（可选中复制）。
function OutputPre({ text }: { text: string }) {
  const boxRef = useRef<HTMLDivElement | null>(null);
  const [open, setOpen] = useState(false);
  const [tail, setTail] = useState(true);
  useEffect(() => {
    const el = boxRef.current;
    if (el && !open) el.scrollTop = el.scrollHeight; // 收起态永远先看尾部
  }, [text, open]);
  const onScroll = () => {
    const el = boxRef.current;
    if (!el) return;
    // 跟随权语义（同 useAutoScroll）：贴底=尾部视图无渐隐；上滚脱离=渐隐提示下方还有
    setTail(el.scrollHeight - el.scrollTop - el.clientHeight < 24);
  };
  return (
    <div>
      <div
        ref={boxRef}
        className={`obs-output${open ? ' open' : ''}${!open && !tail ? ' fade' : ''}`}
        onScroll={onScroll}
      >
        <pre className="mono" style={PRE_STYLE}>{text}</pre>
      </div>
      <Typography.Text
        type="secondary"
        style={{ fontSize: 11, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen((o) => !o)}
      >
        {open ? '收起输出' : '展开全文'}
      </Typography.Text>
    </div>
  );
}

// args 默认收起为一行摘要（spec 2026-09-20-workbench-round2 M3）：参数体是排障细节
// 而非阅读主路径，常驻 pre 会把观测流撑成长卷；点击展开完整 JSON，再点收起。
// tool-result 输出与执行终端块不收（那是排障主证据），只收调用侧参数。
function ArgsPre({ args }: { args: string }) {
  const [open, setOpen] = useState(false);
  const summary = useMemo(() => {
    const flat = prettyJson(args).replace(/\s+/g, ' ').trim();
    return flat.length > 110 ? `${flat.slice(0, 110)}…` : flat;
  }, [args]);
  if (!open) {
    return (
      <Typography.Text
        className="mono"
        style={{ fontSize: 11, color: 'var(--text-arg)', cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen(true)}
      >
        <span style={{ color: 'var(--text-secondary)' }}>args </span>
        {summary}
        <span style={{ color: 'var(--text-secondary)' }}> · 展开</span>
      </Typography.Text>
    );
  }
  return (
    <div>
      <pre className="mono" style={{ ...PRE_STYLE, color: 'var(--text-arg)' }}>{prettyJson(args)}</pre>
      <Typography.Text
        type="secondary"
        style={{ fontSize: 11, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen(false)}
      >
        收起参数
      </Typography.Text>
    </div>
  );
}

function ThoughtRow({ obs }: { obs: Extract<ObservationVM, { type: 'thought' }> }) {
  return (
    <ObsBubble
      tone="thought"
      icon={<BulbOutlined style={{ marginRight: 4 }} />}
      header={<>{obs.agent ? `${obs.agent} · ` : ''}思考</>}
      text={obs.text}
      muted
      rows={1}
    />
  );
}

function ReplyRow({ obs }: { obs: Extract<ObservationVM, { type: 'reply' }> }) {
  return (
    <ObsBubble
      tone="reply"
      icon={<MessageOutlined style={{ marginRight: 4 }} />}
      header={<>{obs.agent ? `${obs.agent} · ` : ''}中间答复</>}
      text={obs.text}
    />
  );
}

function ToolCallRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-call' }> }) {
  return (
    <div>
      <Typography.Text className="mono" style={{ fontSize: 12 }}>
        <ToolOutlined style={{ color: '#5b8ff6', marginRight: 4 }} />
        {obs.tool || 'tool'}
        {obs.agent && <span style={{ color: 'var(--text-secondary)' }}> · {obs.agent}</span>}
      </Typography.Text>
      {obs.args && <ArgsPre args={obs.args} />}
    </div>
  );
}

function ToolResultRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-result' }> }) {
  if (!obs.output) return null;
  return (
    <div>
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }}>
        ↳ {obs.tool || 'result'}
      </Typography.Text>
      <OutputPre text={obs.output} />
    </div>
  );
}

function ExecutionRow({ obs }: { obs: Extract<ObservationVM, { type: 'execution' }> }) {
  return (
    <div style={{ background: 'var(--bg-terminal)', border: '1px solid var(--border)', borderRadius: 6, padding: '6px 10px' }}>
      <div className="mono" style={{ fontSize: 12 }}>
        <CodeOutlined style={{ color: '#3fb950', marginRight: 6 }} />
        <span style={{ color: '#3fb950' }}>$</span> {obs.cmd}
        {obs.host && (
          <span style={{ color: '#d48806' }}> @ {obs.host}</span>
        )}
        {obs.seq > 0 && <span style={{ color: 'var(--text-secondary)' }}> · 第 {obs.seq} 步</span>}
      </div>
      {obs.output && <OutputPre text={obs.output} />}
      {obs.error && (
        <Typography.Text type="danger" style={{ fontSize: 11 }}>
          ✘ {obs.error}
        </Typography.Text>
      )}
    </div>
  );
}

function ObservationRow({ obs }: { obs: ObservationVM }) {
  switch (obs.type) {
    case 'thought':
      return <ThoughtRow obs={obs} />;
    case 'reply':
      return <ReplyRow obs={obs} />;
    case 'tool-call':
      return <ToolCallRow obs={obs} />;
    case 'tool-result':
      return <ToolResultRow obs={obs} />;
    case 'execution':
      return <ExecutionRow obs={obs} />;
  }
}

// 值相等判定：VM 每次重建引用全变，按展示字段的值比较才能真正跳过未变行。
export function obsEqual(x: ObservationVM, y: ObservationVM): boolean {
  if (x.type !== y.type) return false;
  switch (x.type) {
    case 'thought':
    case 'reply':
      return y.type === x.type && x.text === y.text && x.iteration === y.iteration;
    case 'tool-call':
      return y.type === x.type && x.tool === y.tool && x.args === y.args && x.callId === y.callId;
    case 'tool-result':
      return y.type === x.type && x.output === y.output && x.callId === y.callId;
    case 'execution':
      return (
        y.type === x.type && x.seq === y.seq && x.cmd === y.cmd &&
        x.output === y.output && x.error === y.error && x.host === y.host
      );
  }
  return false;
}

const ObservationRowMemo = memo(ObservationRow, (a, b) => obsEqual(a.obs, b.obs));

// 观测行入场：SSE 新行挂载时淡入一次（历史回放首次渲染整批淡入，250ms 内完成不拖沓）。
function FadeRow({ children }: { children: React.ReactNode }) {
  return <div className="fade-up">{children}</div>;
}

export function ObservationFeed({ items }: { items: ObservationVM[] }) {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      {items.map((o, i) => (
        <FadeRow key={i}>
          <ObservationRowMemo obs={o} />
        </FadeRow>
      ))}
    </div>
  );
}

// ── 轮次视图（DeepSeek 思维链形态）：思考 → 工具调用/返回 → 中间答复 为一轮 ──

function formatLatency(ms?: number): string | null {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return null;
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

function RoundBlock({ round }: { round: RoundVM }) {
  return (
    <div style={{ border: '1px solid var(--border)', borderRadius: 6, padding: '8px 10px' }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: round.thought || round.calls.length > 0 || round.reply ? 6 : 0 }}>
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          第 {round.iteration} 轮
        </Typography.Text>
        {round.calls.length > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            <ToolOutlined style={{ marginRight: 2 }} />
            {round.calls.length} 次工具
          </Typography.Text>
        )}
        {round.usage && (
          <Typography.Text type="secondary" style={{ fontSize: 11 }} className="mono">
            {formatTokens(round.usage.prompt)}+{formatTokens(round.usage.completion)} tok
            {round.usage.costUsd !== undefined && round.usage.costUsd > 0 && ` · ≈$${round.usage.costUsd.toFixed(4)}`}
          </Typography.Text>
        )}
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        {round.thought && <ThoughtRow obs={{ type: 'thought', agent: '', text: round.thought }} />}
        {round.calls.map((c, i) => (
          <div key={i}>
            <Typography.Text className="mono" style={{ fontSize: 12 }}>
              <ToolOutlined style={{ color: '#5b8ff6', marginRight: 4 }} />
              {c.tool}
              {c.latencyMs !== undefined && (
                <span style={{ color: 'var(--text-secondary)', fontSize: 11 }}> · {formatLatency(c.latencyMs)}</span>
              )}
            </Typography.Text>
            {c.args && <ArgsPre args={c.args} />}
            {c.output && <OutputPre text={c.output} />}
          </div>
        ))}
        {round.reply && <ReplyRow obs={{ type: 'reply', agent: '', text: round.reply }} />}
      </div>
    </div>
  );
}

export function RoundFeed({
  items,
  roundUsage,
}: {
  items: ObservationVM[];
  roundUsage?: Record<number, { prompt: number; completion: number; calls: number }>;
}) {
  const { rounds, others } = useMemo(() => buildRounds(items, roundUsage), [items, roundUsage]);
  if (rounds.length === 0) {
    // 无轮次语义（纯执行器观测/老事件）：退回平铺流
    return <ObservationFeed items={items} />;
  }
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      {rounds.map((r) => (
        <RoundBlock key={r.iteration} round={r} />
      ))}
      {others.length > 0 && <ObservationFeed items={others} />}
    </div>
  );
}
