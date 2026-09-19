// 环节/专家组用量弱化展示（spec 2026-09-19-console-workbench-simplify 第二波）：
// 计量数字默认只占次级文本位，不再以 Tag 形态抢视觉权重；明细语义（prompt/completion
// 分列、成本）保留在文字内。
import { Typography } from 'antd';
import type { UsageDigest } from '../../types/domain';
import { formatTokens } from '../../utils/usage';

export function UsageMuted({ usage }: { usage: UsageDigest }) {
  if (usage.prompt <= 0 && usage.completion <= 0 && usage.calls <= 0) return null;
  return (
    <Typography.Text type="secondary" className="mono" style={{ fontSize: 11, whiteSpace: 'nowrap' }}>
      ⚡ {formatTokens(usage.prompt)}+{formatTokens(usage.completion)} tok · {usage.calls} 次调用
      {usage.costUsd !== undefined && usage.costUsd > 0 && ` · ≈$${usage.costUsd.toFixed(4)}`}
    </Typography.Text>
  );
}
