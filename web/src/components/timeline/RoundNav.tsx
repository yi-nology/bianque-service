// 轮次导航（批次628）：长会话里「跳到某一轮」此前只能滚——用户气泡已有 ev 锚点，
// 这里给一个紧凑下拉：第 N 轮 + 输入摘要 + 时间，点击滚到该轮并高亮。
// hover 预览（批次六百三十九，ZCode ConversationTurnNavigator HoverCard 对标）：
// 28 字摘要之外 hover 给完整轮次文本（前 240 字，whitespace 预折叠）——「第 3 轮问的
// 到底是啥」不用点进去滚了才知道。
import { Button, Dropdown, Tooltip } from 'antd';
import type { MenuProps } from 'antd';
import { DownOutlined, OrderedListOutlined } from '@ant-design/icons';
import { fmtClock } from '../../utils/datetime';

export interface RoundRef {
  evId: number;
  text: string;
  at?: string;
}

// hover 预览截断（ZCode turn navigator 预览同量级）：完整轮次文本前 240 字。
const PREVIEW_CAP = 240;

function previewOf(text: string): string {
  const flat = text.replace(/\s+/g, ' ').trim();
  return flat.length > PREVIEW_CAP ? `${flat.slice(0, PREVIEW_CAP)}…` : flat;
}

export function RoundNav({ rounds, onJump }: { rounds: RoundRef[]; onJump: (evId: number) => void }) {
  if (rounds.length < 2) return null;
  const current = rounds.length;
  const items: MenuProps['items'] = rounds.map((r, i) => ({
    key: String(r.evId),
    label: (
      <Tooltip
        title={
          <span style={{ whiteSpace: 'pre-wrap', display: 'block', maxWidth: 320 }}>
            {previewOf(r.text)}
            {r.at ? `\n${fmtClock(r.at)}` : ''}
            {/* 完整文本超出预览截断时给余量提示（不假装预览过全文） */}
            {r.text.replace(/\s+/g, ' ').trim().length > PREVIEW_CAP ? '\n…（hover 预览截至 240 字）' : ''}
          </span>
        }
      >
        <div className="round-nav-item">
          <span className="round-nav-n">
            第 {i + 1} 轮{i + 1 === current ? ' · 最新' : ''}
          </span>
          <span className="round-nav-text">{r.text.replace(/\s+/g, ' ').slice(0, 28)}</span>
          {r.at && <span className="round-nav-time mono">{fmtClock(r.at)}</span>}
        </div>
      </Tooltip>
    ),
  }));
  return (
    <Dropdown
      trigger={['click']}
      placement="bottomLeft"
      menu={{ items, onClick: ({ key }) => { onJump(Number(key)); } }}
    >
      <Button size="small" type="text" icon={<OrderedListOutlined />} aria-label="轮次导航">
        第 {current} 轮<DownOutlined style={{ fontSize: 9 }} />
      </Button>
    </Dropdown>
  );
}