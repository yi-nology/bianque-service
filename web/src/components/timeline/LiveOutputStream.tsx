// 实时输出流（真流式观测面）：会话运行中从增量桶读正在生成的文本——正文分片优先
// （模型正在作答/撰写报告），否则思考分片（正在推理）。流式视图挂时间线尾部、
// 树形视图内嵌运行环节卡片（stepId 过滤）；权威整段事件到达时桶被 store 吸收，
// 本组件随之让位给时间线常规节点，回放零渲染。
// 流式渲染升级（批次一百六十六）：思考分片接 @ant-design/x Think（可折叠思考块，
// 流式增长默认收起）；正文分片接 @ant-design/x-markdown XMarkdown 流式渲染
// （markdown 边生成边有格式+尾部光标，替代纯文本墙；chunk 走懒加载边界，
// 加载完成前回退原文展示）。报告撰写态仍是 JSON 本体，保持纯文本窄视口降噪；
// 终稿结构化渲染仍以终态报告卡为准（react-markdown 管线，净化器单源在 reportSanitize）。
//
// 视觉重做（缺陷本体）：
//   ① 卡头是「相位词 + · Ns + 一句长提示」挤在一个无分隔的 flex 行，提示语和计时
//      黏在一起（"正在输出 · 10s 实时生成中 · 完成后以结构化结果为准"），窄屏换行；
//   ② 卡身无边框、底色与页面几乎同色 ⇒ 视觉上像几行散字浮在时间线尾部；
//   ③ 空白分片也建卡 ⇒ 出现「有头无身」的空壳，整块空白（截图实弹）。
//   现在：卡身 1px 边 + 14px 圆角 + 头/身细分割线；相位词左、计时 chip 右、
//   解释性提示**只在撰写态**出现（正文流不需要解释「以结构化结果为准」）；
//   空白分片不建卡（`text.trim()` 判空）；计时走 formatElapsed（2m44s 而非 164s）。
import { Suspense, lazy, useEffect, useMemo, useRef, useState } from 'react';
import { Think } from '@ant-design/x';
import { useSessionStore } from '../../store/sessionStore';
import { isReportShaped } from '../../runtime/projections/mappers';
import { stabilizeStreamingMarkdown } from '../../utils/markdownStabilize';
import { BianquePulse } from '../shared/BianqueMark';
import { useElapsedText } from '../shared/useElapsedText';
import type { DeltaBucket } from '../../store/sessionStore';

// XMarkdown 懒加载边界：与终态报告 Markdown.tsx 同纪律——流式渲染器不进首屏 chunk，
// 仅运行中会话首次出现正文流时拉取；加载完成前 Suspense 回退显示原文（无缝降级）。
const XMarkdown = lazy(() => import('@ant-design/x-markdown'));

// 活桶（正在生成的那一路输出）。bucket = 实际要渲染的桶（正文优先）；
// stepId = 桶归属环节（树形内嵌按环节过滤用）；key = 桶的 delta 键（`kind:step:it`），
// 供卡面做 React key ⇒ 换一路输出（新 iteration / 思考转正文）时重挂载，
// 卡头计时归零为「这一路输出已生成多久」（会话总耗时在顶栏，别在卡头重复它）。
export interface ActiveLive {
  text?: DeltaBucket;
  reasoning?: DeltaBucket;
  stepId?: number;
  key: string;
  bucket: DeltaBucket;
  writing: boolean;
}

// 取正在生成的桶：正文/思考各取最大 iteration（节流器按轮收口，通常至多各一），
// 连同桶的 step 归属。stepId 取**胜出桶**的归属——旧实现边扫边覆盖，思考桶后到会
// 把正文桶的 step 归属冲掉（同轮两个桶必同 step，属潜伏错，顺手收紧）。
function activeBuckets(
  deltas: Record<string, DeltaBucket>,
): { text?: DeltaBucket; reasoning?: DeltaBucket; stepId?: number; key?: string } {
  let text: DeltaBucket | undefined;
  let reasoning: DeltaBucket | undefined;
  let textIt = -1;
  let reasoningIt = -1;
  let textStep: number | undefined;
  let reasoningStep: number | undefined;
  let textKey: string | undefined;
  let reasoningKey: string | undefined;
  for (const [key, b] of Object.entries(deltas)) {
    if (!b.text) continue;
    const parts = key.split(':');
    const it = Number(parts[2]) || 0;
    const sid = Number(parts[1]) || undefined;
    if (key.startsWith('text:') && it >= textIt) {
      text = b;
      textIt = it;
      textStep = sid;
      textKey = key;
    } else if (key.startsWith('reasoning:') && it >= reasoningIt) {
      reasoning = b;
      reasoningIt = it;
      reasoningStep = sid;
      reasoningKey = key;
    }
  }
  return text
    ? { text, reasoning, stepId: textStep, key: textKey }
    : { reasoning, stepId: reasoningStep, key: reasoningKey };
}

// 活桶选择单源：状态条（statusIndicators.LiveActivity）与流式卡
// （本文件）都要回答「现在在跑哪一路输出」——各自扫一遍 deltas 必然漂，
// 且会导致「正在诊断」与「正在输出」同屏双写（截图实弹）。
//
// 判空用 `text.trim()`：分片可能是纯空白（模型刚起头/只吐了换行）——那种时刻建卡
// 就是一个有头无身的空壳。空白期间状态条仍显示「正在诊断」，下一片有字即切相位词。
export function useActiveLive(): ActiveLive | null {
  const deltas = useSessionStore((s) => s.deltas);
  const status = useSessionStore((s) => s.session?.status);
  return useMemo(() => {
    if (status !== 'running' && status !== 'created') return null;
    const picked = activeBuckets(deltas);
    const bucket = picked.text ?? picked.reasoning;
    if (!bucket || !picked.key || !bucket.text.trim()) return null;
    return { ...picked, key: picked.key, bucket, writing: !!picked.text && isReportShaped(picked.text.text) };
  }, [deltas, status]);
}

// 相位词单源：状态条与卡头共用（两处各写一份 = 改一处忘一处）。
export function livePhaseOf(live: ActiveLive): string {
  if (!live.text) return '正在思考';
  return live.writing ? '正在撰写报告' : '正在输出';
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

// 流式卡（纯展示）：状态条与时间线共用。卡头计时 = 本卡挂载至今 ⇒ 调用方按桶键
// 设 React key（换一路输出即重挂载、计时归零），语义 = 「这一路输出已生成多久」。
export function LiveStreamPanel({ live }: { live: ActiveLive }) {
  const bucket = live.bucket;
  const elapsed = useElapsedText(Date.now());
  const bodyRef = useFollowBottom(bucket.text);
  const isText = live.text !== undefined;
  const writing = live.writing;

  return (
    <div
      className={`fade-up chat-track live-stream${writing ? ' live-stream--writing' : ''}`}
      data-testid="live-output"
    >
      <div className="live-stream-head">
        {/* 扁鹊特色：正在生成位用心电跳（octop 此处是通用三点脉冲）——对标抹平形态，
            不抹平标识。 */}
        <BianquePulse size={24} height={12} />
        <span className="live-stream-phase">{livePhaseOf(live)}</span>
        {/* 解释性提示只对撰写态有意义：此刻正文是报告 JSON 原文，终稿会换结构化渲染。
            正文/思考流的卡头不需要这句话（旧实现无条件常驻，纯噪音）。 */}
        {writing && <span className="live-stream-hint">JSON 原文 · 完成后渲染为报告</span>}
        <span className="live-stream-elapsed mono">{elapsed}</span>
      </div>
      <div className="live-stream-body" ref={bodyRef}>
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

export function LiveOutputStream({ stepId }: { stepId?: number }) {
  const live = useActiveLive();
  if (!live) return null;
  if (stepId !== undefined && live.stepId !== stepId) return null; // 树形内嵌：只归运行环节
  return <LiveStreamPanel key={live.key} live={live} />;
}
