// 实时输出流（真流式观测面）：会话运行中从增量桶读正在生成的文本——正文分片优先
// （模型正在作答/撰写报告），否则思考分片（正在推理）。流式视图挂时间线尾部、
// 树形视图内嵌运行环节卡片（stepId 过滤）；权威整段事件到达时桶被 store 吸收，
// 本组件随之让位给时间线常规节点，回放零渲染。
// 流式渲染升级（批次一百六十六）：思考分片接 @ant-design/x Think（可折叠思考块，
// 流式增长默认收起）；正文分片接 @ant-design/x-markdown XMarkdown 流式渲染
// （markdown 边生成边有格式+尾部光标，替代纯文本墙；chunk 走懒加载边界，
// 加载完成前回退原文展示）。报告撰写态仍是 JSON 本体，保持纯文本窄视口降噪；
// 终稿结构化渲染仍以终态报告卡为准（react-markdown 管线，净化器单源在 reportSanitize）。
import { Suspense, lazy, useEffect, useMemo, useRef, useState } from 'react';
import { Think } from '@ant-design/x';
import { useSessionStore } from '../../store/sessionStore';
import { isReportShaped } from '../../runtime/projections/mappers';
import { stabilizeStreamingMarkdown } from '../../utils/markdownStabilize';
import { BianquePulse } from '../shared/BianqueMark';
import type { DeltaBucket } from '../../store/sessionStore';

// XMarkdown 懒加载边界：与终态报告 Markdown.tsx 同纪律——流式渲染器不进首屏 chunk，
// 仅运行中会话首次出现正文流时拉取；加载完成前 Suspense 回退显示原文（无缝降级）。
const XMarkdown = lazy(() => import('@ant-design/x-markdown'));

// 取正在生成的桶：正文/思考各取最大 iteration（节流器按轮收口，通常至多各一），
// 连同桶的 step 归属（树形内嵌按环节过滤用）。
function activeBuckets(
  deltas: Record<string, DeltaBucket>,
): { text?: DeltaBucket; reasoning?: DeltaBucket; stepId?: number } {
  let text: DeltaBucket | undefined;
  let reasoning: DeltaBucket | undefined;
  let textIt = -1;
  let reasoningIt = -1;
  let stepId: number | undefined;
  for (const [key, b] of Object.entries(deltas)) {
    if (!b.text) continue;
    const parts = key.split(':');
    const it = Number(parts[2]) || 0;
    const sid = Number(parts[1]) || undefined;
    if (key.startsWith('text:') && it >= textIt) {
      text = b;
      textIt = it;
      stepId = sid;
    } else if (key.startsWith('reasoning:') && it >= reasoningIt) {
      reasoning = b;
      reasoningIt = it;
      stepId = sid;
    }
  }
  return { text, reasoning, stepId };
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

// ElapsedSec 流式耗时秒（octop ThinkingBubble「· Ns」形态）：挂载起计时，秒级刷新。
function ElapsedSec() {
  const [sec, setSec] = useState(0);
  useEffect(() => {
    const t = setInterval(() => setSec((s) => s + 1), 1000);
    return () => clearInterval(t);
  }, []);
  return <span style={{ fontSize: 11, color: 'var(--fn-text-tertiary)' }}> · {sec}s</span>;
}

export function LiveOutputStream({ stepId }: { stepId?: number }) {
  const deltas = useSessionStore((s) => s.deltas);
  const running = useSessionStore((s) => s.session?.status);
  const active = useMemo(() => activeBuckets(deltas), [deltas]);
  const { text, reasoning } = active;
  const bucket = text ?? reasoning;
  const bodyRef = useFollowBottom(bucket?.text);

  if (running !== 'running' && running !== 'created') return null;
  if (!bucket || !bucket.text) return null;
  if (stepId !== undefined && active.stepId !== stepId) return null; // 树形内嵌：只归运行环节
  const isText = text !== undefined;
  // 终稿轮的正文就是报告 JSON 本体（isReportShaped 同族判据）——语义是「撰写报告」，
  // 收窄视口降 JSON 噪音；结构化渲染仍以终态报告卡为准。
  const writing = isText && isReportShaped(bucket.text);

  return (
    <div
      className="fade-up chat-track"
      data-testid="live-output"
      style={{
        marginTop: 8, padding: '8px 12px',
        border: 'none', borderRadius: '4px 18px 18px 18px',
        background: 'var(--fn-bg-secondary)',
      }}
    >
      <div className="live-stream-head">
        {/* 扁鹊特色：正在生成位用心电跳（octop 此处是通用三点脉冲）——对标抹平形态，
            不抹平标识。 */}
        <BianquePulse size={24} height={12} />
        <span style={{ color: 'var(--fn-color-brand)' }}>
          {writing ? '正在撰写报告' : isText ? '正在输出' : '正在思考'}
          <ElapsedSec />
        </span>
        <span style={{ fontSize: 11, color: 'var(--fn-text-tertiary)' }}>实时生成中 · 完成后以结构化结果为准</span>
      </div>
      <div
        ref={bodyRef}
        style={{
          maxHeight: writing ? 120 : 240, overflowY: 'auto', fontSize: 12, lineHeight: '20px',
          color: 'var(--text-secondary)',
          ...(writing ? { opacity: 0.72, whiteSpace: 'pre-wrap' as const, wordBreak: 'break-all' as const } : {}),
        }}
      >
        {writing ? (
          bucket.text
        ) : isText ? (
          <Suspense fallback={<span style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{bucket.text}</span>}>
            <XMarkdown
              className="report-md live-stream-md"
              content={stabilizeStreamingMarkdown(bucket.text)}
              streaming={{ hasNextChunk: true, tail: true }}
              escapeRawHtml
              disableDefaultStyles
            />
          </Suspense>
        ) : (
          <Think title="思考过程" loading blink defaultExpanded={false}>
            <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: 12, lineHeight: '20px' }}>
              {bucket.text}
            </div>
          </Think>
        )}
      </div>
    </div>
  );
}
