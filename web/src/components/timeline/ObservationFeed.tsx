// 执行过程观测流：思考气泡 / 中间答复 / 工具调用与返回 / 执行命令终端块。
// 由 StepNode（单步骤）与 SpecialistGroup（专家组合并流）共用。
// RoundFeed 是 DeepSeek 式"LLM 轮次"视图（思考→工具→答复为一轮），StepNode 专用。
// 行组件带值相等 memo：每条 SSE 事件都会全量重建时间线 VM（行对象引用全变），
// 按字段值比较跳过未变行——高频观测流下这是长会话渲染卡顿的主要缓解。
import { lazy, memo, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { Tag, Tooltip, Typography } from 'antd';
import { BulbOutlined, CodeOutlined, MessageOutlined, ToolOutlined } from '@ant-design/icons';
import type { ObservationVM, RoundVM } from '../../types/domain';
import { buildRounds } from '../../runtime/projections/observationRounds';
import { formatTokens } from '../../utils/usage';
import { SpillViewer } from './SpillViewer';
import { ArgsPre, OutputPre } from './toolCards/parts';
import { resolveToolCard } from './toolCards/registry';
import { JsonCard } from './toolCards/JsonCard';
import { classifyToolOutput } from '../../utils/toolResultDisplay';
import type { ToolCallObs, ToolResultObs } from './toolCards/cards';

// Markdown 渲染（与报告卡共用同一懒加载 chunk，不新增包体）：ObsBubble 展开态才挂载——
// 中间答复/思考常含命令、JSON、列表，纯文本展开后代码块与结构全糊成一行。
const Markdown = lazy(() => import('./Markdown'));

// 思考/答复气泡的色调对（容器左边框+底色成对出现，单源防漂移）。
const BUBBLE_TONE = {
  thought: { border: 'var(--fn-color-brand)', bg: 'color-mix(in srgb, var(--fn-color-brand) 6%, transparent)' },
  reply: { border: '#3fb950', bg: 'rgba(63,185,80,0.06)' },
} as const;

// ObsBubble 思考/中间答复气泡单源：容器样式 + N 行展开收起段落（三处消费的复制面）。
// 头部内容各视图语义各异（行内「agent·思考」标签 / agent+轮次+时钟的流式头），由调用方
// 以 icon+header 注入；muted=思考（斜体弱化），中间答复正色；rows=收起态行数
// （对标 ZCode reasoning 一行式：思考在观测流里默认收一行，专读思考流仍 6 行）。
// 展示层升级批次：折叠态保持纯文本（ellipsis 测量前提），展开态切 Markdown 渲染
// （受控 expanded——antd 收起按钮仍在，切回时恢复纯文本省渲染）。
export function ObsBubble({ tone, icon, header, text, muted, rows = 6, defaultExpanded = false }: {
  tone: keyof typeof BUBBLE_TONE;
  icon: React.ReactNode;
  header: React.ReactNode;
  text: string;
  muted?: boolean;
  rows?: number;
  defaultExpanded?: boolean; // 初始即展开（测试/深链用；日常交互走 antd 溢出检测的展开钮）
}) {
  const t = BUBBLE_TONE[tone];
  const [expanded, setExpanded] = useState(defaultExpanded);
  return (
    <div style={{ borderLeft: `3px solid ${t.border}`, padding: '4px 10px', background: t.bg, borderRadius: 4 }}>
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        {icon}
        {header}
      </Typography.Text>
      <Typography.Paragraph
        italic={muted && !expanded}
        type={muted ? 'secondary' : undefined}
        style={{ marginBottom: 0, fontSize: 12, whiteSpace: expanded ? 'normal' : 'pre-wrap' }}
        ellipsis={{
          rows,
          expandable: 'collapsible',
          expanded,
          onExpand: (_e, info) => setExpanded(info.expanded),
          symbol: (e) => (e ? '收起' : '展开'),
        }}
      >
        {expanded ? (
          // report-md 复用报告卡的全部 markdown 样式（代码块/表格/列表），obs-md 收字号
          <div className="report-md obs-md">
            <Suspense fallback={text}>
              <Markdown text={text} />
            </Suspense>
          </div>
        ) : (
          text
        )}
      </Typography.Paragraph>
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

function ToolCallRow({ obs }: { obs: ToolCallObs }) {
  const card = resolveToolCard(obs.tool);
  if (card.Call && (!card.callWhen || card.callWhen(obs))) {
    const Call = card.Call;
    return <Call obs={obs} />;
  }
  return (
    <div>
      <Typography.Text className="mono" style={{ fontSize: 12 }}>
        <ToolOutlined style={{ color: 'var(--fn-color-brand)', marginRight: 4 }} />
        {obs.tool || 'tool'}
        {obs.agent && <span style={{ color: 'var(--text-secondary)' }}> · {obs.agent}</span>}
      </Typography.Text>
      {obs.args && <ArgsPre args={obs.args} />}
    </div>
  );
}

function ToolResultRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-result' }> }) {
  const [viewerOpen, setViewerOpen] = useState(false);
  if (!obs.output) return null;
  return (
    <div>
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }}>
        ↳ {obs.tool || 'result'}
        {obs.latencyMs !== undefined && Number.isFinite(obs.latencyMs) && obs.latencyMs >= 0 && (
          <span> · {formatLatency(obs.latencyMs)}</span>
        )}
      </Typography.Text>
      {(() => {
        const { ResultAdorn } = resolveToolCard(obs.tool);
        return ResultAdorn ? <ResultAdorn obs={obs} /> : null;
      })()}
      {obs.spillTruncated && (
        // 溢出徽标（批次二百九十一，dsh spill 面消费端）：解释输出中段省略号从何而来；
        // 有定位符=read_spill 检索闭环在位（模型可自助取回），无定位符=存量落盘路径形态。
        // 取回面（批三百零一）：徽标点开控制台分页取回（与 read_spill 同净化/分页判据）。
        <Tooltip
          title={
            obs.spillLocator
              ? `输出超预算被截断：全文已存档（spill:${obs.spillLocator}），点击取回原文；模型亦可用 read_spill 分页取回`
              : '输出超预算被截断：全文已落盘服务器存档（截断提示含路径），中段为省略形态'
          }
        >
          <Tag
            color={obs.spillLocator ? 'blue' : 'default'}
            style={{ fontSize: 10, lineHeight: '14px', marginInlineStart: 6, padding: '0 4px', cursor: obs.spillLocator ? 'pointer' : undefined }}
            {...(obs.spillLocator
              ? { role: 'button', 'aria-label': '查看溢出存档', onClick: () => setViewerOpen(true) }
              : {})}
          >
            {obs.spillLocator ? '已存档' : '已截断'}
          </Tag>
        </Tooltip>
      )}
      {obs.spillLocator && <SpillViewer locator={obs.spillLocator} open={viewerOpen} onClose={() => setViewerOpen(false)} />}
      {(() => {
        const { ResultBody, resultWhen } = resolveToolCard(obs.tool);
        if (ResultBody && (!resultWhen || resultWhen(obs))) {
          const Body = ResultBody;
          return <div style={{ marginTop: 4 }}><Body obs={obs} /></div>;
        }
        return classifyToolOutput(obs.output) === 'json' ? <JsonCard text={obs.output} /> : <OutputPre text={obs.output} />;
      })()}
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

// 相邻工具调用聚组（对标 ZCode「相邻同类 ≥2 才升级父分组」）：连续 tool-call（含配对
// tool-result）≥2 折成一组；组头运行感=最新工具名换条淡入（轮播-lite，无需队列）。
// 单次调用保持原样——不制造只有一个孩子的「组」。
function ToolGroup({ pairs }: { pairs: { call: ObservationVM; result?: ObservationVM }[] }) {
  const [open, setOpen] = useState(false);
  const latest = pairs[pairs.length - 1].call as Extract<ObservationVM, { type: 'tool-call' }>;
  return (
    <div style={{ border: '1px solid var(--border)', borderRadius: 6, padding: '6px 10px' }}>
      <div
        style={{ display: 'flex', alignItems: 'center', gap: 8, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen((o) => !o)}
      >
        <ToolOutlined style={{ color: 'var(--fn-color-brand)', fontSize: 12 }} />
        <Typography.Text style={{ fontSize: 12 }}>
          工具调用 ×{pairs.length}
        </Typography.Text>
        {/* 最新工具换条：key 变化触发淡入（fade-up 复用），不打扰已读内容 */}
        <span key={latest.tool} className="fade-up" style={{ fontSize: 12, color: 'var(--text-secondary)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          最新 {latest.tool}
        </span>
        <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 'auto' }}>
          {open ? '收起' : '展开'}
        </Typography.Text>
      </div>
      {open && (
        <div style={{ marginTop: 6, display: 'flex', flexDirection: 'column', gap: 8 }}>
          {pairs.map((p, i) => (
            <FadeRow key={i}>
              <ObservationRowMemo obs={p.call} />
              {p.result && (
                <div style={{ marginTop: 4 }}>
                  <ObservationRowMemo obs={p.result} />
                </div>
              )}
            </FadeRow>
          ))}
        </div>
      )}
    </div>
  );
}

// 聚组扫描：tool-call 开run，配对 result（callId）归入当前对；连续 ≥2 对成组，否则散排。
function groupObservations(items: ObservationVM[]): React.ReactNode[] {
  const out: React.ReactNode[] = [];
  let run: { call: ObservationVM; result?: ObservationVM }[] = [];
  const flushRun = (): void => {
    if (run.length >= 2) {
      out.push(<ToolGroup key={`tg-${out.length}`} pairs={run} />);
    } else {
      run.forEach((p) => {
        out.push(
          <FadeRow key={`t-${out.length}`}>
            <ObservationRowMemo obs={p.call} />
            {p.result && (
              <div style={{ marginTop: 4 }}>
                <ObservationRowMemo obs={p.result} />
              </div>
            )}
          </FadeRow>,
        );
      });
    }
    run = [];
  };
  for (const o of items) {
    if (o.type === 'tool-call') {
      run.push({ call: o });
      continue;
    }
    if (o.type === 'tool-result' && run.length > 0) {
      const pending = run[run.length - 1];
      if (pending.result === undefined) {
        pending.result = o;
        continue;
      }
    }
    flushRun();
    out.push(
      <FadeRow key={`o-${out.length}`}>
        <ObservationRowMemo obs={o} />
      </FadeRow>,
    );
  }
  flushRun();
  return out;
}

export function ObservationFeed({ items }: { items: ObservationVM[] }) {
  return <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>{groupObservations(items)}</div>;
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
              <ToolOutlined style={{ color: 'var(--fn-color-brand)', marginRight: 4 }} />
              {c.tool}
              {c.latencyMs !== undefined && (
                <span style={{ color: 'var(--text-secondary)', fontSize: 11 }}> · {formatLatency(c.latencyMs)}</span>
              )}
            </Typography.Text>
            {(() => {
              const callObs = { type: 'tool-call', agent: '', tool: c.tool, args: c.args ?? '' } as ToolCallObs;
              const { Call, callWhen } = resolveToolCard(c.tool);
              if (Call && (!callWhen || callWhen(callObs))) {
                const CallCard = Call;
                return <CallCard obs={callObs} />;
              }
              return c.args ? <ArgsPre args={c.args} /> : null;
            })()}
            {c.output && (
              classifyToolOutput(c.output) === 'json' ? <JsonCard text={c.output} /> : <OutputPre text={c.output} />
            )}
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
