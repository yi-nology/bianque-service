// 内置工作流卡（批次一百七十四挂账清偿）：fault/patrol 等引擎代码流以只读卡态在工作流
// 面显形——它们是会话入口自动路由的引擎编排（非画布链，不可编辑），如实标注防止
// 「为什么列表里没有巡检链」的误导。定时任务计数与跳转复用 automation 清单视图。
import { Button, Card, Col, Row, Space, Tag, Typography } from 'antd';
import { ClockCircleOutlined } from '@ant-design/icons';
import type { AutomationView } from '../../types/api';

export interface BuiltinFlowDef {
  entry: string;
  name: string;
  desc: string;
}

// 引擎内置流（三平面勘探在案：fault/patrol=代码流非链；编排定义在 scheduler，
// 无画布不可编辑）。query=轻量单问快答；healthcheck=主机/K8s 只读体检。
export const BUILT_IN_FLOWS: BuiltinFlowDef[] = [
  { entry: 'incident', name: '报障诊断', desc: '故障链：症状定位 → 证据采集 → 结论合议 → 处置建议，审批闸门全程生效' },
  { entry: 'patrol', name: '例行巡检', desc: '多域确定性检查 + 分析器结论；全域编排版见包链 workflow/system-patrol' },
  { entry: 'query', name: '快速查询', desc: '轻量单问快答，不出全域诊断报告' },
  { entry: 'healthcheck', name: '健康检查', desc: '主机 / K8s 集群只读体检' },
];

export function BuiltinFlowsStrip({
  automations,
  onOpenSchedules,
}: {
  automations: AutomationView[];
  onOpenSchedules: () => void;
}) {
  return (
    <Card
      size="small"
      title={
        <Typography.Text style={{ fontSize: 13 }}>
          内置工作流
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
            引擎代码流（非画布编排，随会话入口自动路由）——自定义画布工作流见下表
          </Typography.Text>
        </Typography.Text>
      }
    >
      <Row gutter={[8, 8]}>
        {BUILT_IN_FLOWS.map((f) => {
          const schedules = automations.filter((a) => a.entry === f.entry && a.enabled).length;
          return (
            <Col xs={12} md={6} key={f.entry}>
              <Card size="small" style={{ height: '100%' }}>
                <Space direction="vertical" size={4} style={{ width: '100%' }}>
                  <Space size={6}>
                    <b style={{ fontSize: 13 }}>{f.name}</b>
                    <Tag color="default" style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>内置 · 代码流</Tag>
                  </Space>
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>{f.desc}</Typography.Text>
                  <Button
                    size="small"
                    type="link"
                    style={{ padding: 0, height: 20 }}
                    icon={<ClockCircleOutlined />}
                    onClick={onOpenSchedules}
                  >
                    定时任务 {schedules} 个
                  </Button>
                </Space>
              </Card>
            </Col>
          );
        })}
      </Row>
    </Card>
  );
}
