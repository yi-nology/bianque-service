// 轮次导航（批次628）：长会话里「跳到某一轮」此前只能滚——用户气泡已有 ev 锚点，
// 这里给一个紧凑下拉：第 N 轮 + 输入摘要 + 时间，点击滚到该轮并高亮。
import { Button, Dropdown } from 'antd';
import type { MenuProps } from 'antd';
import { DownOutlined, OrderedListOutlined } from '@ant-design/icons';
import { fmtClock } from '../../utils/datetime';

export interface RoundRef {
  evId: number;
  text: string;
  at?: string;
}

export function RoundNav({ rounds, onJump }: { rounds: RoundRef[]; onJump: (evId: number) => void }) {
  if (rounds.length < 2) return null;
  const current = rounds.length;
  const items: MenuProps['items'] = rounds.map((r, i) => ({
    key: String(r.evId),
    label: (
      <div className="round-nav-item">
        <span className="round-nav-n">
          第 {i + 1} 轮{i + 1 === current ? ' · 最新' : ''}
        </span>
        <span className="round-nav-text">{r.text.replace(/\s+/g, ' ').slice(0, 28)}</span>
        {r.at && <span className="round-nav-time mono">{fmtClock(r.at)}</span>}
      </div>
    ),
  }));
  return (
    <Dropdown
      trigger={['click']}
      placement="bottomLeft"
      menu={{ items, onClick: ({ key }) => onJump(Number(key)) }}
    >
      <Button size="small" type="text" icon={<OrderedListOutlined />} aria-label="轮次导航">
        第 {current} 轮<DownOutlined style={{ fontSize: 9 }} />
      </Button>
    </Dropdown>
  );
}