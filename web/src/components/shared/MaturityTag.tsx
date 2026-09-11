// 成熟度徽标（解耦 MVP）：experimental ⚗ / stable / frozen ❄ / deprecated ⚠。
import { Tag, Tooltip } from 'antd';

const MATURITY_STYLE: Record<string, { color?: string; label: string; tip: string }> = {
  experimental: {
    color: 'orange',
    label: '⚗ experimental',
    tip: '试验中：任意 breaking，不保证兼容',
  },
  stable: {
    color: 'green',
    label: 'stable',
    tip: '生产可用：扩展兼容；breaking 须先弃用',
  },
  frozen: {
    color: 'cyan',
    label: '❄ frozen',
    tip: '冻结：只修缺陷与安全；_shared 共享资产缺省此级',
  },
  deprecated: {
    color: 'red',
    label: '⚠ deprecated',
    tip: '弃用窗口中：请按 replaced_by / remove_after 迁移',
  },
};

export function MaturityTag({
  maturity,
  removeAfter,
  replacedBy,
}: {
  maturity?: string;
  removeAfter?: string;
  replacedBy?: string;
}) {
  if (!maturity) return null;
  const meta = MATURITY_STYLE[maturity];
  if (!meta) return <Tag style={{ marginRight: 0 }}>{maturity}</Tag>;
  let tip = meta.tip;
  if (maturity === 'deprecated') {
    const parts: string[] = [];
    if (replacedBy) parts.push(`替代：${replacedBy}`);
    if (removeAfter) parts.push(`窗口至 ${removeAfter}`);
    if (parts.length) tip = `${tip}（${parts.join('；')}）`;
  }
  return (
    <Tooltip title={tip}>
      <Tag color={meta.color} style={{ marginRight: 0, fontSize: 11 }}>
        {meta.label}
      </Tag>
    </Tooltip>
  );
}
