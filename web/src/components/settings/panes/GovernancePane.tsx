// 设置页·平台段「治理」Tab：审批治理 + 工作流/结论合议两卡表单。form 实例与保存
// （saveGov）在壳——治理/通知两 Tab 共用同一 form store（未挂载 Tab 的字段值仍在
// store，任一侧保存都是整份治理载荷）；本组件只做取值渲染，风险等级选项随行。
import { Button, Card, Col, Form, Input, InputNumber, Row, Select, Space, Switch, Tooltip, Typography } from 'antd';
import { QuestionCircleOutlined, SaveOutlined } from '@ant-design/icons';
import type { GovernanceSettingsView } from '../../../types/api';
import { FIELD_TIP, PLATFORM_FOOTNOTE } from './constants';

const RISK_OPTIONS = [
  { value: 1, label: 'L1 仅低危' },
  { value: 2, label: 'L2 低危+中危' },
  { value: 3, label: 'L3 中高危' },
  { value: 4, label: 'L4 全部（含高危删除）' },
];

export function GovernancePane({ gov, saving, onSave }: {
  gov: GovernanceSettingsView | null;
  saving: boolean;
  onSave: () => void;
}) {
  // form 实例从壳的 <Form> context 取（Form.useFormInstance）：与通知 Tab 同一 store。
  const form = Form.useFormInstance();
  return (
    <>
      <Card
        title="审批治理"
        extra={
          <Button type="primary" icon={<SaveOutlined />} loading={saving} onClick={onSave}>
            保存并生效
          </Button>
        }
      >
        <Row gutter={16}>
          <Col span={12}>
            <Form.Item
              name="session_timeout_minutes"
              label={
                <Space size={4}>
                  会话墙钟上限（分钟）
                  <Tooltip title="单次编排任务总时长上限，到点强制 timed_out 收敛；0=关闭。保存后新会话即生效。">
                    <QuestionCircleOutlined style={FIELD_TIP} />
                  </Tooltip>
                </Space>
              }
              extra="0=关闭"
            >
              <InputNumber min={0} max={10080} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
          <Col span={12}>
            <Form.Item
              name="step_timeout_seconds"
              label={
                <Space size={4}>
                  单环节上限（秒）
                  <Tooltip title="单环节 LLM 运行上限，到点环节强制失败；0=不限。">
                    <QuestionCircleOutlined style={FIELD_TIP} />
                  </Tooltip>
                </Space>
              }
              extra="0=不限"
            >
              <InputNumber min={0} max={86400} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item name="approval_timeout_minutes" label="审批默认超时（分钟）" extra="超时未决策=自动拒绝（deny by default）；进行中单据不受影响">
          <InputNumber min={1} max={1440} style={{ width: 200 }} />
        </Form.Item>
        <Form.Item
          name="require_separate_approver"
          label={
            <Space size={8}>
              审批人≠提审人
              <Tooltip title="开启后人为会话的审批不得由发起人本人决策（防自提自批）；拒绝恒允许；L4 双确认不受影响。">
                <QuestionCircleOutlined style={FIELD_TIP} />
              </Tooltip>
            </Space>
          }
          valuePropName="checked"
          extra={gov?.require_separate_approver ? '当前：开启（人为会话强制分离）' : '当前：关闭（自提自批允许，默认）'}
        >
          <Switch />
        </Form.Item>
        <Form.Item
          name="fast_track_enabled"
          label={
            <Space size={8}>
              快速通道（低风险短超时档）
              <Tooltip title="风险等级≤上限的审批单走更短超时档，加速低危变更；关闭时全部走默认超时。">
                <QuestionCircleOutlined style={FIELD_TIP} />
              </Tooltip>
            </Space>
          }
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
        <Form.Item noStyle shouldUpdate={(a, b) => a.fast_track_enabled !== b.fast_track_enabled}>
          {() =>
            form.getFieldValue('fast_track_enabled') ? (
              <Row gutter={16}>
                <Col span={12}>
                  <Form.Item name="fast_track_timeout_minutes" label="快速档超时（分钟）" extra="0=默认 5 分钟">
                    <InputNumber min={0} max={1440} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col span={12}>
                  <Form.Item name="fast_track_max_risk" label="快速档最高风险等级" extra="低于等于该等级走快速档">
                    <Select options={RISK_OPTIONS} />
                  </Form.Item>
                </Col>
              </Row>
            ) : null
          }
        </Form.Item>
      </Card>

      <Card
        title="工作流与结论合议"
        extra={
          <Button type="primary" icon={<SaveOutlined />} loading={saving} onClick={onSave}>
            保存并生效
          </Button>
        }
      >
        <Form.Item
          name="chain_allow_execute"
          label={
            <Space size={8}>
              链内执行节点总闸（allow_execute）
              <Tooltip title="工作流的 execute 节点实际执行命令的总开关。关闭时节点降级为留痕（不执行不阻塞）；生产环境缺省关。">
                <QuestionCircleOutlined style={FIELD_TIP} />
              </Tooltip>
            </Space>
          }
          valuePropName="checked"
          extra={gov?.chain_allow_execute ? '当前：开闸（链内命令真实执行）' : '当前：关闸（链内 execute 降级留痕，生产缺省）'}
        >
          <Switch />
        </Form.Item>
        <Form.Item
          name="judge_enabled"
          label={
            <Space size={8}>
              结论合议
              <Tooltip title="多专家结论由合议 Agent 逐份裁决+校准置信度+综合总结（按流门控：fault_chain/pack_chain/patrol/healthcheck）。">
                <QuestionCircleOutlined style={FIELD_TIP} />
              </Tooltip>
            </Space>
          }
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
      </Card>

      <Card
        title="语义路由与公开检索"
        extra={
          <Button type="primary" icon={<SaveOutlined />} loading={saving} onClick={onSave}>
            保存并生效
          </Button>
        }
      >
        <Form.Item
          name="semantic_enabled"
          label={
            <Space size={8}>
              语义路由层
              <Tooltip title="embedding 语义快层：路由描述向量化预计算，用户输入近邻匹配过线即路由（省一次 LLM 分类，同义改写不依赖词表）。端点复用 rag.embedding 配置；embedding 未配置时实际旁路。">
                <QuestionCircleOutlined style={FIELD_TIP} />
              </Tooltip>
            </Space>
          }
          valuePropName="checked"
          extra="保存即重建语义面热生效（含候选批量向量化，约数秒）；embedding 端点/模型/维度改 rag.embedding 配置需重启"
        >
          <Switch />
        </Form.Item>
        <Form.Item
          name="semantic_min_score"
          label={
            <Space size={8}>
              语义命中下限（cosine）
              <Tooltip title="低于该分数不接管、落后续路由层。宁缺勿滥：误派进错专家烧一轮 LLM，漏派只多一次分类。阈值校准可用 bq-routecheck 扫 golden 路由集。">
                <QuestionCircleOutlined style={FIELD_TIP} />
              </Tooltip>
            </Space>
          }
          extra="0=缺省 0.5；范围 [0,1)"
        >
          <InputNumber min={0} max={0.99} step={0.05} style={{ width: 160 }} />
        </Form.Item>
        <Form.Item
          name="websearch_base_url"
          label={
            <Space size={8}>
              SearXNG 实例地址
              <Tooltip title="公开资料检索（概念类问题兜底调研）。需实例开启 format=json。空=关闭（概念类走引导话术；boot 期关闭时本字段热更不可达，需改 conf 重启）。">
                <QuestionCircleOutlined style={FIELD_TIP} />
              </Tooltip>
            </Space>
          }
          extra="空=关闭；保存即热生效（boot 期已启用前提下）"
        >
          <Input placeholder="http://searxng.internal:8888" maxLength={200} />
        </Form.Item>
        <Form.Item name="websearch_top_k" label="检索条数" extra="0=缺省 5">
          <InputNumber min={0} max={20} style={{ width: 160 }} />
        </Form.Item>
      </Card>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {PLATFORM_FOOTNOTE}
      </Typography.Text>
    </>
  );
}
