// 设置页·平台段「治理」Tab（批次六百一十五重排）：审批超时 / 工作流执行 / 语义路由
// 三组卡片，保存动作统一收到底部粘性保存条（此前每组卡各挂一个「保存并生效」——
// 三个按钮提交的是同一份治理载荷，是纯冗余且制造「改到哪存到哪」的错觉）。
// form 实例与保存（saveGov）在壳——治理/通知两 Tab 共用同一 form store（未挂载 Tab
// 的字段值仍在 store，任一侧保存都是整份治理载荷）；本组件只做取值渲染。
//
// 三态控件（批次四百七十一）：清空/清选择=跟随文件基座（保存省略键=回落基座）；
// 显式值（含 0/false/''）=覆盖。文本留空=显式空=关闭（推送/检索的空是业务值），
// ↺ 链接回落基座（tri.tsx TriExtra）。
import { Col, Form, Input, InputNumber, Row, Select, Space, Tooltip, Typography } from 'antd';
import { QuestionCircleOutlined } from '@ant-design/icons';
import type { GovernanceSettingsView } from '../../../types/api';
import { FIELD_TIP, PLATFORM_FOOTNOTE, TRI_FIELDS } from './constants';
import { TriExtra, baseHint } from './tri';
import { SettingCard } from '../ui';

const RISK_OPTIONS = [
  { value: 1, label: 'L1 仅低危' },
  { value: 2, label: 'L2 低危+中危' },
  { value: 3, label: 'L3 中高危' },
  { value: 4, label: 'L4 全部（含高危删除）' },
];

// 布尔三态：清空=跟随基座（placeholder 显示当前生效值），开启/关闭=显式覆盖。
const TRI_BOOL_OPTIONS = [
  { value: true, label: '开启' },
  { value: false, label: '关闭' },
];

function boolHint(gov: GovernanceSettingsView | null, key: keyof GovernanceSettingsView): string {
  const v = gov?.[key];
  return `跟随基座（当前生效 ${v === undefined || v === null ? '—' : v ? '开' : '关'}）`;
}

export function GovernancePane({ gov, onDirty }: {
  gov: GovernanceSettingsView | null;
  onDirty?: () => void;
}) {
  // form 实例从壳的 <Form> context 取（Form.useFormInstance）：与通知 Tab 同一 store。
  const form = Form.useFormInstance();
  // 全部回落文件基座：所有三态字段置 null（=跟随基座），保存后生效。批量操作走
  // setFieldsValue（不触发 onValuesChange）⇒ 显式通知壳标记脏态。
  const resetAllToBase = () => {
    form.setFieldsValue(Object.fromEntries(TRI_FIELDS.map((k) => [k, null])));
    onDirty?.();
  };
  return (
    <>
      <SettingCard
        title="审批治理"
        desc="三道超时（会话墙钟 / 单环节 / 审批单）与审批分离、低风险快速通道。留空=跟随文件基座，显式 0=关闭该项限制。"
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
              extra={<TriExtra name="session_timeout_minutes" note="留空=跟随基座；显式 0=关闭墙钟" />}
            >
              <InputNumber min={0} max={10080} style={{ width: '100%' }}
                placeholder={baseHint(gov, 'session_timeout_minutes', '')} />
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
              extra={<TriExtra name="step_timeout_seconds" note="留空=跟随基座；显式 0=不限" />}
            >
              <InputNumber min={0} max={86400} style={{ width: '100%' }}
                placeholder={baseHint(gov, 'step_timeout_seconds', '')} />
            </Form.Item>
          </Col>
        </Row>
        <Row gutter={16}>
          <Col span={12}>
            <Form.Item
              name="approval_timeout_minutes"
              label="审批默认超时（分钟）"
              extra={
                <TriExtra name="approval_timeout_minutes"
                  note="留空=跟随基座；超时未决策=自动拒绝（deny by default），进行中单据不受影响" />
              }
            >
              <InputNumber min={1} max={1440} style={{ width: '100%' }}
                placeholder={baseHint(gov, 'approval_timeout_minutes', '')} />
            </Form.Item>
          </Col>
          <Col span={12}>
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
              extra={
                <TriExtra name="require_separate_approver"
                  note={gov?.require_separate_approver
                    ? '当前生效：开启（人为会话强制分离）。⚠️ 开启前确认部署里有第二个能批的人'
                    : '当前生效：关闭（自提自批允许，默认）'} />
              }
            >
              <Select allowClear options={TRI_BOOL_OPTIONS} placeholder={boolHint(gov, 'require_separate_approver')} />
            </Form.Item>
          </Col>
        </Row>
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
          extra={<TriExtra name="fast_track_enabled" note="留空=跟随基座" />}
        >
          <Select allowClear options={TRI_BOOL_OPTIONS} placeholder={boolHint(gov, 'fast_track_enabled')} />
        </Form.Item>
        <Form.Item noStyle shouldUpdate={(a, b) => a.fast_track_enabled !== b.fast_track_enabled}>
          {() =>
            // 生效开启 = 显式开启 ∨（跟随基座 ∧ 基座开启）
            (form.getFieldValue('fast_track_enabled') ?? gov?.fast_track_enabled) ? (
              <Row gutter={16}>
                <Col span={12}>
                  <Form.Item
                    name="fast_track_timeout_minutes"
                    label="快速档超时（分钟）"
                    extra={<TriExtra name="fast_track_timeout_minutes" note="留空=跟随基座；显式值 [1,1440] 分钟（缺省 5 分钟只属文件基座）" />}
                  >
                    <InputNumber min={1} max={1440} style={{ width: '100%' }}
                      placeholder={baseHint(gov, 'fast_track_timeout_minutes', '')} />
                  </Form.Item>
                </Col>
                <Col span={12}>
                  <Form.Item
                    name="fast_track_max_risk"
                    label="快速档最高风险等级"
                    extra={<TriExtra name="fast_track_max_risk" note="留空=跟随基座；低于等于该等级走快速档" />}
                  >
                    <Select allowClear options={RISK_OPTIONS}
                      placeholder={baseHint(gov, 'fast_track_max_risk', '')} />
                  </Form.Item>
                </Col>
              </Row>
            ) : null
          }
        </Form.Item>
      </SettingCard>

      <SettingCard
        title="工作流与结论合议"
        desc="链内 execute 节点是否真实执行命令，以及多专家结论是否交合议 Agent 裁决。"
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
          extra={
            <TriExtra name="chain_allow_execute"
              note={gov?.chain_allow_execute
                ? '当前生效：开闸（链内命令真实执行）'
                : '当前生效：关闸（链内 execute 降级留痕，生产缺省）'} />
          }
        >
          <Select allowClear options={TRI_BOOL_OPTIONS} placeholder={boolHint(gov, 'chain_allow_execute')} />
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
          extra={<TriExtra name="judge_enabled" note="留空=跟随基座" />}
        >
          <Select allowClear options={TRI_BOOL_OPTIONS} placeholder={boolHint(gov, 'judge_enabled')} />
        </Form.Item>
      </SettingCard>

      <SettingCard
        title="语义路由与公开检索"
        desc="embedding 语义快层（省一次分类 LLM）与 SearXNG 概念检索兜底。端点复用 rag.embedding 配置。"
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
          extra={
            <TriExtra name="semantic_enabled"
              note="留空=跟随基座；显式改动保存即重建语义面热生效（含候选批量向量化，约数秒）；embedding 端点/模型/维度改 rag.embedding 配置需重启" />
          }
        >
          <Select allowClear options={TRI_BOOL_OPTIONS} placeholder={boolHint(gov, 'semantic_enabled')} />
        </Form.Item>
        <Row gutter={16}>
          <Col span={12}>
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
              extra={<TriExtra name="semantic_min_score" note="留空=跟随基座；范围 [0,1)，0=全命中" />}
            >
              <InputNumber min={0} max={0.99} step={0.05} style={{ width: '100%' }}
                placeholder={baseHint(gov, 'semantic_min_score', '')} />
            </Form.Item>
          </Col>
          <Col span={12}>
            <Form.Item
              name="websearch_top_k"
              label="检索条数"
              extra={<TriExtra name="websearch_top_k" note="留空=跟随基座；显式值 [1,20]（缺省 5 只属文件基座）" />}
            >
              <InputNumber min={1} max={20} style={{ width: '100%' }}
                placeholder={baseHint(gov, 'websearch_top_k', '')} />
            </Form.Item>
          </Col>
        </Row>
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
          extra={<TriExtra name="websearch_base_url" note="留空=显式关闭；↺ 回落文件基座；保存即热生效（boot 期已启用前提下）" />}
        >
          <Input placeholder="http://searxng.internal:8888" maxLength={200} allowClear />
        </Form.Item>
      </SettingCard>

      <div className="settings-pane-note">
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {PLATFORM_FOOTNOTE}
        </Typography.Text>
        <Typography.Link style={{ fontSize: 12 }} onClick={resetAllToBase}>
          全部回落文件基座（保存后生效）
        </Typography.Link>
      </div>
    </>
  );
}