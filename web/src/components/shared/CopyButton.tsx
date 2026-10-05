// 复制按钮单源：copyText（http 内网 execCommand 降级）+ 图标两态反馈（复制→已复制，
// 2s 回落）。适用场景=图标小钮的即点即复；主行动钮（ShareButton 复制链接）、菜单触发
// （WebhooksView）、嵌套 Tooltip（StepNode 错误钮）与 CSS 类强耦合浮动钮（Markdown
// 代码块）保留各自形态，逻辑仍走 utils/clipboard 单源。
import { Button, Tooltip } from 'antd';
import { CheckOutlined, CopyOutlined } from '@ant-design/icons';
import { useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { copyText } from '../../utils/clipboard';
import { TONE } from '../../theme';

export function CopyButton(props: {
  text: string;
  children?: ReactNode;
  /** 悬浮提示，缺省「复制」；已复制态固定显示「已复制」 */
  tip?: string;
  size?: 'small' | 'middle';
}) {
  const { text, children, tip = '复制', size = 'small' } = props;
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current);
    },
    [],
  );
  return (
    <Tooltip title={copied ? '已复制' : tip}>
      <Button
        size={size}
        type="text"
        icon={copied ? <CheckOutlined style={{ color: TONE.success }} /> : <CopyOutlined />}
        onClick={async () => {
          await copyText(text);
          setCopied(true);
          if (timer.current) clearTimeout(timer.current);
          timer.current = setTimeout(() => setCopied(false), 2000);
        }}
      >
        {children}
      </Button>
    </Tooltip>
  );
}
