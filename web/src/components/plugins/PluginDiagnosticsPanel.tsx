// 插件对账诊断的三形态呈现（批597 前端第二步，对标 ZCode PluginDiagnosticCode 呈现面）：
// - chips：卡片内行内 Tag 组（warning=orange；informational=default 带「已自愈」前缀）；
// - section：详情抽屉分节（strong 标题 + chips）；
// - banner：页级 Alert（聚合摘要来自 store 的 selectDiagnosticsSummary，无 warning 返回 null）。
// 词面纪律：code 是服务端封闭词表（internal/service/plugin/reconcile.go DiagCodes 互指），
// 前端不做中文映射表——code 原样呈现 + detail 进 tooltip，词表漂移在前端可见而非被掩盖。
import { useMemo } from 'react';
import { Alert, Space, Tag, Tooltip, Typography } from 'antd';
import { usePluginManagementStore, selectDiagnosticsSummary } from '../../store/pluginManagementStore';
import type { DiagnosticsSummaryRow } from '../../store/pluginManagementStore';
import type { PluginDiagnosticView } from '../../types/api';

export type DiagnosticsPanelVariant = 'chips' | 'section' | 'banner';

export interface PluginDiagnosticsPanelProps {
  variant: DiagnosticsPanelVariant;
  // chips/section 形态的数据源（单包 diagnostics）；banner 形态忽略此 prop、直接读 store 聚合。
  diagnostics?: PluginDiagnosticView[];
  // section 形态的标题（默认「诊断」）。
  title?: string;
}

function DiagChips({ diagnostics }: { diagnostics: PluginDiagnosticView[] }) {
  return (
    <Space size={4} wrap>
      {diagnostics.map((d, i) => (
        <Tooltip key={`${d.code}:${i}`} title={d.detail}>
          <Tag color={d.severity === 'warning' ? 'orange' : 'default'} style={{ marginRight: 0 }}>
            {d.severity === 'warning' ? d.code : `已自愈 ${d.code}`}
          </Tag>
        </Tooltip>
      ))}
    </Space>
  );
}

export function PluginDiagnosticsPanel({ variant, diagnostics, title = '诊断' }: PluginDiagnosticsPanelProps) {
  // banner 形态：从 store 聚合 warning 摘要。zustand v5 不能把 selectDiagnosticsSummary
  // 直接当 useStore selector（每次返回新数组 ⇒ getSnapshot 未缓存告警/重渲染环），故选
  // plugins 原片（引用稳定）后在 useMemo 里经 getState() 计算摘要（该 selector 只读 s.plugins）。
  const plugins = usePluginManagementStore((s) => s.plugins);
  const summary: DiagnosticsSummaryRow[] = useMemo(
    () => (variant === 'banner' ? selectDiagnosticsSummary(usePluginManagementStore.getState()) : []),
    [variant, plugins],
  );

  if (variant === 'banner') {
    if (summary.length === 0) return null;
    return (
      <Alert
        type="warning"
        showIcon
        style={{ marginBottom: 16 }}
        message="部分插件登记与 experts/ 实盘不一致（需人工处理）"
        description={summary.map((row) => `${row.code} ×${row.count}`).join('、')}
      />
    );
  }

  const items = diagnostics ?? [];
  if (items.length === 0) return null;

  if (variant === 'section') {
    return (
      <div>
        <Typography.Text strong style={{ display: 'block', marginBottom: 4 }}>
          {title}
        </Typography.Text>
        <DiagChips diagnostics={items} />
      </div>
    );
  }

  return (
    <div style={{ marginTop: 6 }}>
      <DiagChips diagnostics={items} />
    </div>
  );
}
