// 设置页·平台段「模型」Tab：模型档案行编辑 + 角色分配 + 成本定价 + 模型策略卡，取数/保存/
// 连通性探测自包含。保存写 DB 覆盖层并触发模型链按角色热重建（fast 切片 / deep 深度思考 /
// judge 裁决）；API Key 写-only，留空保持现有；探测直打目标端点，不受 BQ_LLM_MOCK 影响。
import { App as AntApp, Alert, Button, Card, Col, Input, InputNumber, Popconfirm, Row, Select, Space, Tooltip, Typography } from 'antd';
import { ApiOutlined, PlusOutlined, QuestionCircleOutlined, SaveOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import {
  getLLMSettings,
  testLLMSettings,
  updateLLMSettings,
  type LLMProfileReq,
} from '../../../api/settings';
import type { TestLLMView, LLMRolesView, LLMSettingsView } from '../../../types/api';
import { errMsg } from '../../../api/client';
import { ModelPolicyCard } from '../ModelPolicyCard';
import { FIELD_TIP, PLATFORM_FOOTNOTE } from './constants';

// 档案编辑行：提交载荷 + 掩码态 + 新建标记（新档桉名可填，既有档案名=ID 禁改）。
// 行 key 用模块级递增 _id 而非数组下标：可删行列表用 index 作 key 时，删中间行后
// 受控输入的 DOM 复用错位（中文输入法合成态/焦点串行）。
let nextRowSeq = 1;
const nextRowId = () => nextRowSeq++;

type ProfileRow = LLMProfileReq & {
  api_key_set: boolean; api_key_masked: string;
  api_key_env_set: boolean; api_key_source: string; // 遮蔽态显性化（批次三百二十二）
  isNew: boolean; _id: number;
};
type PriceRow = { name: string; input_per_m: number; output_per_m: number; _id: number };

function toProfileRow(p: {
  name: string; base_url: string; api_key_env: string; model: string; fallback_model: string;
  timeout_seconds: number; context_tokens: number; max_output_tokens: number;
  api_key_set: boolean; api_key_masked: string; api_key_env_set: boolean; api_key_source: string;
}): ProfileRow {
  return { ...p, api_key: '', revoke_key: false, isNew: false, _id: nextRowId() };
}

function emptyProfile(): ProfileRow {
  return {
    name: '', base_url: '', api_key_env: 'OPENAI_API_KEY', model: '', fallback_model: '',
    timeout_seconds: 0, context_tokens: 0, max_output_tokens: 0,
    api_key: '', revoke_key: false, api_key_set: false, api_key_masked: '',
    api_key_env_set: false, api_key_source: 'none', isNew: true, _id: nextRowId(),
  };
}

// 探测所用密钥来源标注（批次三百二十二）：「测试」按钮带输入框明文时测的是未保存的
// 新钥匙，与生效钥匙（env/密封）区分——消除「测试过了保存没生效」的割裂假象。
const KEY_SOURCE_LABEL: Record<string, string> = {
  submitted: '探测使用：输入框新密钥（尚未保存）',
  env: '探测使用：当前生效密钥（环境变量供钥）',
  sealed: '探测使用：当前生效密钥（平台密封值）',
  none: '探测使用：无密钥',
};

const ROLE_LABELS: { key: keyof LLMRolesView; label: string; hint: string; extra: string }[] = [
  { key: 'fast', label: '快速模型（切片）', hint: '意图分诊/日常问答/报告聚合——高频低延迟，走轻量快档', extra: '必选：引擎全部分诊与聚合走该档' },
  { key: 'deep', label: '深度思考模型', hint: '诊疗方案/安全审计等治理敏感链（强链前缀）', extra: '留空=与快速模型同档不分档' },
  { key: 'judge', label: '裁决模型（结论合议）', hint: '多专家结论逐份仲裁+校准置信度', extra: '留空=回落快速模型' },
];

export function LlmPane() {
  const { message } = AntApp.useApp();
  const [llm, setLlm] = useState<LLMSettingsView | null>(null);
  const [rows, setRows] = useState<ProfileRow[]>([]);
  const [roles, setRoles] = useState<LLMRolesView>({ fast: '', deep: '', judge: '' });
  const [priceRows, setPriceRows] = useState<PriceRow[]>([]);
  const [saveBusy, setSaveBusy] = useState(false);
  const [testBusy, setTestBusy] = useState<number | null>(null); // 正在探测的档案下标
  const [probe, setProbe] = useState<{ idx: number; result: TestLLMView } | null>(null);

  // 取数随本 pane：挂载即拉模型设置（本 pane 仅在 admin +「模型」Tab 挂载；bootstrap
  // 异步恢复 admin 身份后随挂载补拉）。
  useEffect(() => {
    void getLLMSettings()
      .then((s) => {
        setLlm(s);
        setRows(s.profiles.map(toProfileRow));
        setRoles(s.roles);
        setPriceRows(
          Object.entries(s.pricing ?? {}).map(([name, e]) => ({
            name, input_per_m: e.input_per_m, output_per_m: e.output_per_m, _id: nextRowId(),
          })),
        );
      })
      .catch((e) => message.error(errMsg(e, '读取模型设置失败')));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const patchRow = (idx: number, patch: Partial<ProfileRow>) =>
    setRows((rs) => rs.map((r, i) => (i === idx ? { ...r, ...patch } : r)));

  const removeRow = (idx: number) => setRows((rs) => rs.filter((_, i) => i !== idx));

  const addRow = () => setRows((rs) => [...rs, emptyProfile()]);

  const saveLLM = () => {
    if (rows.length === 0) {
      message.error('至少保留一个模型档案');
      return;
    }
    if (rows.some((r) => !r.name.trim())) {
      message.error('存在未命名的模型档案');
      return;
    }
    if (!roles.fast || !rows.some((r) => r.name === roles.fast)) {
      message.error('请为「快速模型（切片）」选择有效档案');
      return;
    }
    setSaveBusy(true);
    void updateLLMSettings({
      profiles: rows.map(({ api_key_set: _s, api_key_masked: _m, api_key_env_set: _e, api_key_source: _k, isNew: _n, ...p }) => p),
      roles,
      pricing: Object.fromEntries(priceRows.map((r) => [r.name, { input_per_m: r.input_per_m, output_per_m: r.output_per_m }])),
      pricing_set: true,
    })
      .then((r) => {
        setLlm(r.settings);
        setRows(r.settings.profiles.map(toProfileRow));
        setRoles(r.settings.roles);
        setPriceRows(
          Object.entries(r.settings.pricing ?? {}).map(([name, e]) => ({
            name, input_per_m: e.input_per_m, output_per_m: e.output_per_m, _id: nextRowId(),
          })),
        );
        setProbe(null);
        message.success(r.settings.mock ? '已保存（当前仍为 mock：缺 Key/模型或 BQ_LLM_MOCK=1）' : '已保存，模型链已按角色热切换');
      })
      .catch((e) => message.error(errMsg(e, '保存失败')))
      .finally(() => setSaveBusy(false));
  };

  // 每档案独立连通性探测（直打该档案端点；不经 mock 桩）。
  const testProfile = (idx: number) => {
    const r = rows[idx];
    setTestBusy(idx);
    setProbe(null);
    void testLLMSettings({
      base_url: r.base_url, model: r.model, api_key: r.api_key, timeout_seconds: r.timeout_seconds,
    })
      .then((result) => setProbe({ idx, result }))
      .catch((e) => setProbe({ idx, result: { ok: false, latency_ms: 0, reply: '', error: errMsg(e, '探测请求失败'), key_source: '' } }))
      .finally(() => setTestBusy(null));
  };

  const fastProfile = llm?.profiles.find((p) => p.name === llm.roles.fast) ?? llm?.profiles[0];
  const mockAlert = llm?.mock ? (
    <Alert
      type="warning"
      showIcon
      message="当前为 mock 模式"
      description={`引擎返回占位报告（${fastProfile?.api_key_set ? 'BQ_LLM_MOCK=1 强制' : '快速档未配置 API Key 或模型名'}）。为「快速模型」档案配置真实端点与 Key 后「保存并生效」即热切换为真实模型。`}
    />
  ) : (
    <Alert type="success" showIcon message="真实模型链运行中" description="配置修改保存后立即热生效，无需重启。" />
  );

  const roleOptions = rows.map((r) => ({ value: r.name, label: r.name }));

  return (
    <>
      {mockAlert}
      <Card
        title="模型档案与角色分配"
        extra={
          <Button type="primary" icon={<SaveOutlined />} loading={saveBusy} onClick={saveLLM}>
            保存并生效
          </Button>
        }
      >
        {rows.map((row, idx) => (
          <div
            key={row._id}
            style={{ border: '1px solid var(--border)', borderRadius: 10, padding: '12px 14px', marginBottom: 12 }}
          >
            <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 8 }}>
              <Space size={8}>
                <Typography.Text strong>档案 {idx + 1}</Typography.Text>
                {row.api_key_set && <Typography.Text type="secondary">密钥 {row.api_key_masked}</Typography.Text>}
                {row.api_key_env_set && (
                  <Typography.Text type="warning" style={{ fontSize: 11 }}>
                    环境变量 {row.api_key_env} 供钥中
                  </Typography.Text>
                )}
                {roles.fast === row.name && (
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                    （快速模型）
                  </Typography.Text>
                )}
                {roles.deep === row.name && roles.deep !== roles.fast && (
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                    （深度思考）
                  </Typography.Text>
                )}
                {roles.judge === row.name && roles.judge !== roles.fast && roles.judge !== roles.deep && (
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                    （裁决）
                  </Typography.Text>
                )}
              </Space>
              <Space size={4}>
                <Button size="small" icon={<ApiOutlined />} loading={testBusy === idx} onClick={() => testProfile(idx)}>
                  测试
                </Button>
                {row.api_key_set && !row.revoke_key && (
                  <Popconfirm
                    title="吊销该档案的密封密钥？"
                    description="删除数据库密封行；该档案 Key 环境变量通道仍在。保存后生效。"
                    okText="吊销"
                    cancelText="取消"
                    onConfirm={() => patchRow(idx, { revoke_key: true })}
                  >
                    <Button danger size="small" type="text">
                      吊销密钥
                    </Button>
                  </Popconfirm>
                )}
                {row.revoke_key && (
                  <Typography.Text type="warning" style={{ fontSize: 11 }}>
                    将吊销（保存后生效）
                  </Typography.Text>
                )}
                {rows.length > 1 && (
                  <Button danger type="text" size="small" onClick={() => removeRow(idx)}>
                    删除档案
                  </Button>
                )}
              </Space>
            </Space>
            {probe?.idx === idx && (
              <Alert
                style={{ marginBottom: 10 }}
                type={probe.result.ok ? 'success' : 'error'}
                showIcon
                message={probe.result.ok ? `连通正常（${probe.result.latency_ms}ms）` : `连通失败（${probe.result.latency_ms}ms）`}
                description={[
                  KEY_SOURCE_LABEL[probe.result.key_source] ?? '',
                  probe.result.ok ? `模型回复：${probe.result.reply || '（空）'}` : probe.result.error,
                ].filter(Boolean).join(' · ')}
              />
            )}
            <Row gutter={12}>
              <Col span={8}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>档案名（角色分配的引用名）</Typography.Text>
                <Input
                  value={row.name}
                  placeholder="如 deepseek-main"
                  disabled={!row.isNew}
                  onChange={(e) => patchRow(idx, { name: e.target.value })}
                  style={{ marginTop: 4 }}
                />
              </Col>
              <Col span={16}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>接口地址（OpenAI 兼容）</Typography.Text>
                <Input
                  value={row.base_url}
                  placeholder="https://dashscope.aliyuncs.com/compatible-mode/v1"
                  onChange={(e) => patchRow(idx, { base_url: e.target.value })}
                  style={{ marginTop: 4 }}
                />
              </Col>
            </Row>
            <Row gutter={12} style={{ marginTop: 10 }}>
              <Col span={12}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>模型名</Typography.Text>
                <Input
                  value={row.model}
                  placeholder="如 qwen-plus / deepseek-r1"
                  onChange={(e) => patchRow(idx, { model: e.target.value })}
                  style={{ marginTop: 4 }}
                />
              </Col>
              <Col span={12}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  API Key（写-only）
                </Typography.Text>
                <Input.Password
                  value={row.api_key}
                  placeholder={row.api_key_set ? `••••••••${row.api_key_masked.replace('••••••••', '')}（留空保持）` : 'sk-...'}
                  autoComplete="new-password"
                  onChange={(e) => patchRow(idx, { api_key: e.target.value })}
                  style={{ marginTop: 4 }}
                />
                {row.api_key_env_set && row.api_key.trim() !== '' && (
                  <Alert
                    type="warning"
                    showIcon
                    style={{ marginTop: 6 }}
                    message={`环境变量 ${row.api_key_env} 已设置，生效优先级高于此处输入——本次保存将被拒绝。如需改用平台密封密钥，请先清空「Key 环境变量名」字段再保存。`}
                  />
                )}
              </Col>
            </Row>
            <Row gutter={12} style={{ marginTop: 10 }}>
              <Col span={12}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  <Space size={4}>
                    Key 环境变量名
                    <Tooltip title="部署侧主通道：该档案优先从该环境变量读 Key。env 已设置时，此处提交的新密钥会被保存拒绝（防静默遮蔽）；env 未设时平台密封值生效。">
                      <QuestionCircleOutlined style={FIELD_TIP} />
                    </Tooltip>
                  </Space>
                </Typography.Text>
                <Input
                  value={row.api_key_env}
                  placeholder="OPENAI_API_KEY"
                  onChange={(e) => patchRow(idx, { api_key_env: e.target.value })}
                  style={{ marginTop: 4 }}
                />
              </Col>
              <Col span={12}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>备份模型（同端点 failover，可空）</Typography.Text>
                <Input
                  value={row.fallback_model}
                  placeholder="留空=不启用 failover"
                  onChange={(e) => patchRow(idx, { fallback_model: e.target.value })}
                  style={{ marginTop: 4 }}
                />
              </Col>
            </Row>
          </div>
        ))}
        <Button icon={<PlusOutlined />} onClick={addRow} style={{ marginBottom: 4 }}>
          添加模型档案
        </Button>

        <div style={{ borderTop: '1px solid var(--border)', margin: '12px 0', paddingTop: 12 }}>
          <Typography.Text strong>角色分配</Typography.Text>
          {ROLE_LABELS.map((r) => (
            <Row key={r.key} gutter={12} style={{ marginTop: 10 }} align="middle">
              <Col span={9}>
                <Space size={4}>
                  <Typography.Text style={{ fontSize: 13 }}>{r.label}</Typography.Text>
                  <Tooltip title={r.hint}>
                    <QuestionCircleOutlined style={FIELD_TIP} />
                  </Tooltip>
                </Space>
                <div>
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>{r.extra}</Typography.Text>
                </div>
              </Col>
              <Col span={15}>
                <Select
                  style={{ width: '100%' }}
                  placeholder="选择档案"
                  allowClear={r.key !== 'fast'}
                  value={roles[r.key] || undefined}
                  options={roleOptions}
                  onChange={(v) => setRoles((old) => ({ ...old, [r.key]: v ?? '' }))}
                />
              </Col>
            </Row>
          ))}
        </div>
      </Card>

      <ModelPolicyCard />

      <Card
        title="成本定价（USD / 1M tokens）"
        extra={
          <Button type="primary" icon={<SaveOutlined />} loading={saveBusy} onClick={saveLLM}>
            保存并生效
          </Button>
        }
      >
        <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 10 }}>
          键=模型名精确匹配（与档案模型名一致才计价）；未配价的调用成本记 0。清空全部行=回落文件基座定价。
        </Typography.Text>
        {priceRows.map((r, i) => (
          <Row key={r._id} gutter={8} style={{ marginBottom: 8 }} align="middle">
            <Col span={10}>
              <Input
                value={r.name}
                placeholder="模型名（精确匹配）"
                onChange={(e) =>
                  setPriceRows((rs) => rs.map((x, k) => (k === i ? { ...x, name: e.target.value } : x)))
                }
              />
            </Col>
            <Col span={6}>
              <InputNumber
                style={{ width: '100%' }}
                min={0}
                step={0.1}
                value={r.input_per_m}
                placeholder="输入价"
                onChange={(v) => setPriceRows((rs) => rs.map((x, k) => (k === i ? { ...x, input_per_m: v ?? 0 } : x)))}
              />
            </Col>
            <Col span={6}>
              <InputNumber
                style={{ width: '100%' }}
                min={0}
                step={0.1}
                value={r.output_per_m}
                placeholder="输出价"
                onChange={(v) => setPriceRows((rs) => rs.map((x, k) => (k === i ? { ...x, output_per_m: v ?? 0 } : x)))}
              />
            </Col>
            <Col span={2}>
              <Button danger type="text" size="small" onClick={() => setPriceRows((rs) => rs.filter((_, k) => k !== i))}>
                删
              </Button>
            </Col>
          </Row>
        ))}
        <Button
          size="small"
          icon={<PlusOutlined />}
          onClick={() => setPriceRows((rs) => [...rs, { name: '', input_per_m: 0, output_per_m: 0, _id: nextRowId() }])}
        >
          添加模型定价
        </Button>
      </Card>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {PLATFORM_FOOTNOTE}
      </Typography.Text>
    </>
  );
}
