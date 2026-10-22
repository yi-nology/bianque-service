// 时间线**状态指示**簇（从 EventTimeline.tsx 拆出，批次四百零四）。
//
// 本簇 = 「引擎正在干什么」的两块指示面：
//  ① 诊断等待屏（空态：一条内容都还没有时的插画 + 轮换阶段文案 + 等待计时）
//  ② 生成指示槽（octop .generatingSlot：有内容且会话在跑时的固定高度底部条）
//
// 拆出来的理由：这两块都**自持计时状态**（useState + setInterval），与「装配三视图」
// 的状态无关 ⇒ 同簇自洽、且单独可测（不必渲染整个时间线）。
import { Typography } from 'antd';
import type { TimelineItemProps } from 'antd';
import { useEffect, useState } from 'react';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { BianquePulse } from '../shared/BianqueMark';

// ── 诊断等待屏：会话已开跑但首个实质事件（意图路由/步骤）尚未到达的空窗期，
// 用品牌心电动画 + 轮换阶段文案 + 等待计时告诉用户"引擎在工作"，杜绝假死观感。
const DIAGNOSING_HINTS = [
  '正在分诊…',
  '意图路由中…',
  '正在编排诊断流程…',
  '专家即将就位，开始采集…',
];

function DiagnosingPane({ since }: { since: number }) {
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const t = setInterval(() => setTick((n) => n + 1), 2200);
    return () => clearInterval(t);
  }, []);
  const elapsed = Math.max(0, Math.round((Date.now() - since) / 1000));
  return (
    <div className="fade-up" style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', padding: '26px 0 10px' }}>
      <BianqueEmpty />
      <Typography.Text type="secondary" style={{ marginTop: 10, fontSize: 13 }}>
        {DIAGNOSING_HINTS[Math.floor(tick / 2) % DIAGNOSING_HINTS.length]}
      </Typography.Text>
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11, marginTop: 2 }}>
        已等待 {elapsed}s
      </Typography.Text>
    </div>
  );
}

// 等待屏节点（纯函数，不持状态——since 由调用方传入稳定基准，
// 计时/轮换状态在 DiagnosingPane 内部以真实组件身份渲染）。
export function diagnosingItem(since: number): TimelineItemProps {
  return { color: 'blue', children: <DiagnosingPane since={since} /> };
}

// 生成指示槽（octop .generatingSlot，chatMessages.partial.less:615-637）：固定高度
// 36px 的**底部**指示条——「有内容/无内容」切换不引起布局跳动（octop 特意做固定高度）。
//
// ⚠️ 扁鹊特色保留：octop 此处是**通用三点脉冲**，扁鹊一律用**心电跳**（我们的标识）——
// 对标是抹平形态，不是抹平标识。
// 空态（一条内容都还没有）仍走上面那张大等待屏（插画 + 轮换话术），那是扁鹊自己的面。
export function GeneratingSlot({ since }: { since: number }) {
  const [, setTick] = useState(0);
  useEffect(() => {
    const t = setInterval(() => setTick((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, []);
  const elapsed = Math.max(0, Math.round((Date.now() - since) / 1000));
  return (
    <div className="chat-generating-slot" role="status">
      <BianquePulse size={24} height={12} />
      <span className="chat-generating-text">正在诊断…</span>
      <span className="chat-generating-elapsed mono">{elapsed}s</span>
    </div>
  );
}
