// 总览系统状态紧凑条：只在异常（mock 链路/资产聚合降级）时渲染的警示行。
import { Tooltip, Typography } from 'antd';

// 系统状态紧凑条：只在异常时渲染；详情进 Tooltip（原两条 Alert 横幅的替代）。
export function SystemStatusLine(props: { mock: boolean; model?: string; degraded: string[] }) {
  const { mock, model, degraded } = props;
  if (!mock && degraded.length === 0) return null;
  return (
    <div style={{ marginBottom: 12, display: 'flex', flexWrap: 'wrap', gap: 16, alignItems: 'center' }}>
      {mock && (
        <Tooltip title={`LLM 未配置（缺 API key）或显式 BQ_LLM_MOCK=1（模型 ${model ?? 'mock-model'}）：报告为占位数据，不代表真实诊断。配置 llm.api_key_env 对应环境变量后重启即为真实模式。`}>
          <Typography.Text type="warning" style={{ fontSize: 12, cursor: 'default' }}>
            ● 模拟模式（报告为占位数据）
          </Typography.Text>
        </Tooltip>
      )}
      {degraded.length > 0 && (
        <Tooltip title="对应资产面读取失败，其余数据不受影响；恢复后自动刷新。">
          <Typography.Text type="warning" style={{ fontSize: 12, cursor: 'default' }}>
            ● 资产聚合降级：{degraded.join('、')}（计 0）
          </Typography.Text>
        </Tooltip>
      )}
    </div>
  );
}
