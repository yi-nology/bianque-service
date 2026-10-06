// 事件源新建/编辑抽屉：表单 state、ENTRY/OP 选项与提交逻辑内聚；open/editing/onClose/onSaved 由主面传入，表单装载时序平移到抽屉侧。
import { App as AntApp, Button, Descriptions, Drawer, Form, Input, InputNumber, Select, Space, Switch, Typography } from 'antd';
import { CopyOutlined } from '@ant-design/icons';
import { useLayoutEffect } from 'react';
import { errMsg } from '../../api/client';
import {
  createWebhookSource, updateWebhookSource,
  type WebhookFilter, type WebhookSourceView,
} from '../../api/webhooks';
import { copyCurl, copyEndpoint, curlLive, endpointOf, secretModal } from './webhookHelpers';

const ENTRY_OPTIONS = [
  { value: 'incident', label: 'incident · 故障诊断' },
  { value: 'query', label: 'query · 快速咨询' },
  { value: 'patrol', label: 'patrol · 巡检' },
  { value: 'chain', label: 'chain · 工作流（专家 slug 填工作流 slug）' },
];

const OP_OPTIONS = [
  { value: 'eq', label: '等于' },
  { value: 'ne', label: '不等于' },
  { value: 'contains', label: '包含' },
  { value: 'exists', label: '字段存在' },
  { value: 'regex', label: '正则' },
];

interface SourceForm {
  name: string;
  entry: WebhookSourceView['entry'];
  expert_slug?: string;
  host?: string;
  cluster?: string;
  rows?: { path: string; op: WebhookFilter['op']; value?: string }[];
  template?: string;
  signature_required: boolean;
  rate_per_min?: number;
  enabled: boolean;
  team_id?: string;
  sink?: string;
}

interface WebhookSourceDrawerProps {
  open: boolean;
  editing: WebhookSourceView | null;
  onClose: () => void;
  /** 保存成功关抽屉后刷新主面列表（原 load） */
  onSaved: () => void | Promise<void>;
}

export function WebhookSourceDrawer({ open, editing, onClose, onSaved }: WebhookSourceDrawerProps) {
  const { message, modal } = AntApp.useApp();
  const [form] = Form.useForm<SourceForm>();

  // 打开即装载表单（原 openCreate/openEdit 的 setFieldsValue 时序平移；layout effect 消除旧值闪现）
  useLayoutEffect(() => {
    if (!open) return;
    if (editing) {
      let rows: SourceForm['rows'] = [];
      try {
        rows = editing.filters ? (JSON.parse(editing.filters) as WebhookFilter[]) : [];
      } catch {
        rows = [];
      }
      form.setFieldsValue({
        name: editing.name, entry: editing.entry, expert_slug: editing.expert_slug, host: editing.host, cluster: editing.cluster,
        rows, template: editing.template, signature_required: editing.signature_required,
        rate_per_min: editing.rate_per_min, enabled: editing.enabled, team_id: editing.team_id ?? undefined,
        sink: editing.sink ?? '',
      });
    } else {
      form.setFieldsValue({
        entry: 'incident', host: '', rows: [], template: '',
        signature_required: false, rate_per_min: 0, enabled: true, sink: '',
      });
    }
  }, [open, editing, form]);

  const filtersOf = (rows: SourceForm['rows']): string => {
    const fs = (rows ?? [])
      .filter((r) => r.path?.trim())
      .map((r) => ({ path: r.path.trim(), op: r.op, value: r.value ?? '' }));
    return fs.length ? JSON.stringify(fs) : '';
  };

  const submit = async () => {
    const v = form.getFieldsValue();
    const input = {
      entry: v.entry,
      expert_slug: v.expert_slug?.trim() || '',
      host: v.host?.trim() || '',
      cluster: v.cluster?.trim() || '',
      filters: filtersOf(v.rows),
      template: v.template ?? '',
      signature_required: v.signature_required ?? false,
      rate_per_min: v.rate_per_min ?? 0,
      enabled: v.enabled ?? true,
      sink: v.sink || '', // 空=建会话（缺省）；memory=事件转事实卡候选（needs_review，不建会话）
      team_id: v.team_id || '', // 空串=全局（admin）
    };
    try {
      if (editing) {
        await updateWebhookSource(editing.name, input);
        message.success('已保存');
        onClose();
      } else {
        const created = await createWebhookSource({ ...input, name: v.name.trim() });
        onClose();
        secretModal(modal, {
          title: '事件源已创建', name: created.name, secret: created.secret ?? '',
          signatureRequired: !!form.getFieldValue('signature_required'),
        });
      }
      await onSaved();
    } catch (e) {
      message.error(errMsg(e, '保存失败'));
    }
  };

  return (
    <Drawer
      title={editing ? `编辑事件源：${editing.name}` : '新建事件源'}
      width={560}
      open={open}
      onClose={onClose}
      extra={
        <Button type="primary" onClick={() => void submit()}>
          保存
        </Button>
      }
    >
      <Form form={form} layout="vertical">
        <Typography.Text strong style={{ display: 'block', marginBottom: 12 }}>基础</Typography.Text>
        <Form.Item name="name" label="源名（URL 段，创建后不可改）" rules={[{ required: true, pattern: /^[a-z0-9][a-z0-9-]{1,63}$/, message: '小写字母数字连字符，3-64 位' }]}>
          <Input disabled={!!editing} placeholder="如 prod-alerts" />
        </Form.Item>
        <Space size={12} style={{ display: 'flex' }}>
          <Form.Item name="entry" label="入口" style={{ width: 240 }} rules={[{ required: true }]}>
            <Select options={ENTRY_OPTIONS} />
          </Form.Item>
          <Form.Item name="rate_per_min" label="限频（次/分钟，0=不限）" style={{ width: 160 }}>
            <InputNumber min={0} max={10000} style={{ width: '100%' }} />
          </Form.Item>
        </Space>

        <Typography.Text strong style={{ display: 'block', margin: '8px 0 12px' }}>目标路由</Typography.Text>
        <Space size={12} style={{ display: 'flex' }}>
          <Form.Item name="host" label="诊断目标主机（可空=按事件识别）" style={{ width: 240 }}>
            <Input placeholder="localhost / IP / 主机名" />
          </Form.Item>
          <Form.Item name="cluster" label="K8s 集群（kubeconfig 凭证名）" style={{ width: 240 }}>
            <Input placeholder="如 106" />
          </Form.Item>
        </Space>
        <Form.Item
          name="sink"
          label="后续动作"
          extra="建会话=事件经模板走工作流（缺省）；转记忆事实卡=事件落 needs_review 事实卡候选（批次九十一），不建会话，需记忆面已装配且源配锚点"
        >
          <Select
            options={[
              { value: '', label: '建诊断会话（缺省）' },
              { value: 'memory', label: '转记忆事实卡候选' },
            ]}
          />
        </Form.Item>
        <Form.Item name="expert_slug" label="绑定专家/链 slug（可空=自动路由）">
          <Input placeholder="如 specialists/k8s-health（chain 入口填链 slug）" />
        </Form.Item>

        <Typography.Text strong style={{ display: 'block', margin: '8px 0 12px' }}>输入模板与过滤</Typography.Text>
        <Form.Item label="会话输入模板（{{path}} 取载荷字段；{{_raw}} 全文；空=载荷原文）">
          <Form.Item name="template" noStyle>
            <Input.TextArea rows={3} placeholder="如：生产环境 {{labels.ns}} 的 {{labels.job}} 触发 {{level}} 告警，请诊断" />
          </Form.Item>
        </Form.Item>
        <Form.Item label="过滤条件（全部命中才触发；不命中=送达但不动作）">
          <Form.List name="rows">
            {(fields, { add, remove }) => (
              <div style={{ display: 'grid', gap: 6 }}>
                {fields.map((f) => (
                  <Space key={f.key} size={6} style={{ display: 'flex' }}>
                    <Form.Item name={[f.name, 'path']} noStyle>
                      <Input placeholder="字段路径如 level" style={{ width: 180 }} />
                    </Form.Item>
                    <Form.Item name={[f.name, 'op']} noStyle initialValue="eq">
                      <Select options={OP_OPTIONS} style={{ width: 100 }} />
                    </Form.Item>
                    <Form.Item name={[f.name, 'value']} noStyle>
                      <Input placeholder="比较值" style={{ width: 160 }} />
                    </Form.Item>
                    <a onClick={() => remove(f.name)} style={{ color: '#cf1322' }}>
                      移除
                    </a>
                  </Space>
                ))}
                <Button size="small" type="dashed" onClick={() => add({ op: 'eq' })} style={{ width: 120 }}>
                  + 加过滤条件
                </Button>
              </div>
            )}
          </Form.List>
        </Form.Item>

        <Typography.Text strong style={{ display: 'block', margin: '8px 0 12px' }}>安全</Typography.Text>
        <Space size={24} style={{ display: 'flex' }}>
          <Form.Item name="signature_required" label="强制 HMAC 签名" valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item name="enabled" label="启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Space>
        <Descriptions column={1} size="small" style={{ marginTop: 4 }}>
          <Descriptions.Item label="鉴权形态">
            {form.getFieldValue('signature_required')
              ? 'X-Bianque-Signature: sha256=<HMAC(body)>（不收裸 token）'
              : 'Authorization: Bearer <secret> 或 X-Webhook-Token: <secret>'}
          </Descriptions.Item>
        </Descriptions>

        {/* 编辑态：接入示例常驻（新建态由创建后的密钥弹窗给出） */}
        {editing && (
          <div style={{ marginTop: 20, padding: '12px 14px', background: 'rgba(0,0,0,0.06)', borderRadius: 8 }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>接入端点（URL 右侧按钮复制，含站点origin）</Typography.Text>
              <Button size="small" type="text" icon={<CopyOutlined />} onClick={() => copyEndpoint(message, editing!.name)}>
                复制 URL
              </Button>
            </div>
            <code style={{ fontSize: 12 }}>POST {endpointOf(editing.name)}</code>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, marginTop: 10 }}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>curl 示例（secret 换成实际密钥）</Typography.Text>
              <Button size="small" type="text" icon={<CopyOutlined />} onClick={() => copyCurl(message, curlLive(editing!.name))}>
                复制
              </Button>
            </div>
            <pre style={{ margin: 0, fontSize: 12, overflowX: 'auto', userSelect: 'all' }}>{curlLive(editing.name)}</pre>
          </div>
        )}
      </Form>
    </Drawer>
  );
}
