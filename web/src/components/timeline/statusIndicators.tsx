// 时间线**状态指示**簇（从 EventTimeline.tsx 拆出，批次四百零四）。
//
// 本簇 = 「引擎正在干什么」的指示面：
//  ① 诊断等待屏（空态：一条内容都还没有时的插画 + 轮换阶段文案 + 等待计时）
//  ② 会话活动条 / 流式卡（有内容且会话在跑时的底部唯一状态出口）
//
// 拆出来的理由：这些块都**自持计时状态**（useState + setInterval），与「装配三视图」
// 的状态无关 ⇒ 同簇自洽、且单独可测（不必渲染整个时间线）。
import { Button, Skeleton, Typography } from 'antd';
import { SyncOutlined } from '@ant-design/icons';
import type { TimelineItemProps } from 'antd';
import { useEffect, useState } from 'react';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { BianqueMark, BianquePulse } from '../shared/BianqueMark';
import { useElapsedText } from '../shared/useElapsedText';
import { useSessionStore } from '../../store/sessionStore';
import { livePhaseOf, LiveStreamPanel, useActiveLive } from './LiveOutputStream';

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

// ── 会话活动条（原 octop .generatingSlot，本次重做）──
//
// 缺陷本体（截图实弹）：底部同时出现两条状态——本条的「正在诊断… 164s」与流式卡的
// 「正在输出 · 10s」，同一会话两个相位词互相矛盾；且本条无容器、计时是裸秒数（164s），
// 跟消息轨也不同轴 ⇒ 视觉上像几行散字和一块空卡堆在时间线尾部。
//
// 现在：**会话级只有一个状态出口**（LiveActivity）——
//   · 有正在生成的正文/思考 ⇒ 流式卡（卡头承接相位词与计时，不再另起一条）；
//   · 还没有流式内容 ⇒ 活动胶囊条（心电跳 + 相位词 + 右对齐计时 chip），
//     与消息轨同轴、固定最小高度（有/无内容切换不引起布局跳动，octop 原意保留）。
// 树形视图内嵌的流式卡在环节卡里，底部条只播相位词（showPanel=false）不重复建卡。
export function ActivityBar({ phase, since }: { phase: string; since: number }) {
  const elapsed = useElapsedText(since);
  return (
    <div className="chat-activity" role="status" data-testid="chat-activity">
      <BianquePulse size={24} height={12} />
      <span className="chat-activity-phase">{phase}</span>
      <span className="chat-activity-elapsed mono">{elapsed}</span>
    </div>
  );
}

// 底部状态唯一出口：相位词与流式卡同源（livePhaseOf），杜绝双写。
// 计时口径两条（不同量，别合并）：活动条 = 会话已运行多久（since=会话起点，
// 与「卡住了吗」相关）；流式卡 = 这一路输出已生成多久（挂载计时，按桶键重挂载，
// 与「这次流卡住了吗」相关）。卡身换一路输出即重挂载 ⇒ 计时跟着归零。
export function LiveActivity({ since, showPanel }: { since: number; showPanel?: boolean }) {
  const running = useSessionStore((s) => s.session?.status);
  const live = useActiveLive();
  if (running !== 'running' && running !== 'created') return null;
  if (live && showPanel) return <LiveStreamPanel key={live.key} live={live} />;
  return <ActivityBar phase={live ? livePhaseOf(live) : '正在诊断'} since={since} />;
}

// ── 首屏历史同步（批次623）──
// 缺陷本体：快照只给 steps + 游标，事件面（用户气泡/意图/通知）靠补页与 SSE ——
// 到达前时间线是一整片纯白，用户不知道是在加载还是坏了。这里给「将要出现什么」
// 的骨架行（三行对话形状），比空态文案更接近真实落点。
export function TimelineSkeleton() {
  return (
    <div className="chat-timeline-skeleton" role="status" aria-label="正在同步会话历史">
      {[0, 1, 2].map((i) => (
        <div key={i} className="chat-msg-row chat-msg-row--engine">
          <div className="chat-msg-avatar" aria-hidden>
            <BianqueMark size={20} plain />
          </div>
          <div className="chat-msg-body">
            <Skeleton
              active
              title={false}
              paragraph={{ rows: i === 1 ? 2 : 1, width: i === 1 ? ['72%', '46%'] : ['58%'] }}
            />
          </div>
        </div>
      ))}
    </div>
  );
}

// 断连提示（批次623）：SSE 断开时头部有 ConnectionChip，但内容面没有任何「你可能在看
// 旧数据」的信号——长会话里用户会以为报告已经完结。此条只出现在「已有内容 + 断连」，
// 空内容时由骨架/等待屏接管，避免双提示。
export function StaleNote({ onReconnect }: { onReconnect: () => void }) {
  return (
    <div className="chat-stale-note" role="status">
      <SyncOutlined spin />
      <span>实时连接断开，内容可能不是最新</span>
      <Button size="small" type="link" onClick={onReconnect}>
        重新连接
      </Button>
    </div>
  );
}
