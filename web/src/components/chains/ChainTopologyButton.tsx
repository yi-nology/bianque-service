// 会话页链运行时拓扑入口：entry=chain 的会话显示「链拓扑」按钮，抽屉内只读画布
// 按 chain_node 事件实况高亮执行路径（跑了哪些节点/命中哪条分支/卡在哪个闸门）。
// 抽屉本体抽到 ChainTopologyDrawer（链运行历史「拓扑」直达复用）；本组件只剩
// 按钮 + 开合状态。状态源 = sessionStore 事件账本（SSE 实况 + 回放同源），不另拉接口。
import { Button, Tooltip } from 'antd';
import { ApartmentOutlined } from '@ant-design/icons';
import { useState } from 'react';
import { chainSlugOf } from '../../utils/chainRuntime';
import { ChainTopologyDrawer } from './ChainTopologyDrawer';

export function ChainTopologyButton({ session }: { session: { entry?: string | null; pinned_expert?: string | null; session_id?: string } }) {
  const slug = chainSlugOf(session);
  const [open, setOpen] = useState(false);

  if (!slug) return null;
  return (
    <>
      <Tooltip title="本次会话由该工作流编排：画布按真实执行路径高亮（实况跟随）">
        <Button size="small" icon={<ApartmentOutlined />} onClick={() => setOpen(true)}>
          链拓扑
        </Button>
      </Tooltip>
      <ChainTopologyDrawer
        open={open}
        slug={slug}
        sessionId={session.session_id ?? ''}
        onClose={() => setOpen(false)}
      />
    </>
  );
}
