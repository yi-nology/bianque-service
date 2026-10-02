// IM 通道录入/编辑 Modal（批次九十三 DB 化）：lark 通道参数 + 凭证实例引用下拉。
// 编辑态 slug 禁用（进会话绑定键，建后不可改）；凭证下拉列 type=lark 启用实例，
// 无实例时空态引导去「凭证」页创建。
import { Alert, Form, Input, Modal, Select, Switch, Typography } from 'antd';
import { useEffect } from 'react';
import type { CredentialView } from '../../types/api';
import type { ImChannelStatus, ImChannelSaveInput } from '../../api/im';

export interface ImChannelFormValues extends ImChannelSaveInput {}

interface Props {
  open: boolean;
  initial?: ImChannelStatus; // 有值 = 编辑态
  credOptions: CredentialView[]; // type=lark 且启用的凭证实例
  submitting?: boolean;
  onOk: (values: ImChannelFormValues) => void;
  onCancel: () => void;
}

const ROUTING_OPTIONS = [
  { value: 'shared', label: '群共享（一个群一个会话）' },
  { value: 'member', label: '按成员（每成员各一会话）' },
];

export function ImChannelFormModal({ open, initial, credOptions, submitting, onOk, onCancel }: Props) {
  const [form] = Form.useForm();
  const editing = Boolean(initial);

  useEffect(() => {
    if (!open) return;
    form.setFieldsValue({
      slug: initial?.id ?? '',
      kind: 'lark',
      enabled: initial ? initial.enabled : true,
      expert: initial?.expert ?? '',
      entry: initial?.entry && initial.entry !== '' ? initial.entry : 'incident',
      host: initial?.host && initial.host !== '' ? initial.host : 'localhost',
      group_routing: initial?.group_routing && initial.group_routing !== '' ? initial.group_routing : 'shared',
      credential_ref: initial?.credential_ref ?? undefined,
    });
  }, [open, initial, form]);

  const handleOk = () => {
    form.validateFields().then((values: ImChannelFormValues) => {
      onOk({
        slug: values.slug,
        kind: 'lark',
        enabled: values.enabled,
        expert: (values.expert ?? '').trim(),
        entry: (values.entry ?? '').trim() || 'incident',
        host: (values.host ?? '').trim() || 'localhost',
        group_routing: values.group_routing ?? 'shared',
        credential_ref: values.credential_ref,
      });
    });
  };

  return (
    <Modal
      title={editing ? `编辑通道 ${initial?.id}` : '新建通道'}
      open={open}
      onOk={handleOk}
      onCancel={onCancel}
      confirmLoading={submitting}
      destroyOnHidden
      width={520}
    >
      <Form form={form} layout="vertical">
        <Form.Item
          name="slug"
          label="通道 ID（slug）"
          rules={[
            { required: true, message: '通道 ID 必填' },
            { pattern: /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/, message: '字母数字开头，1-64 位字母数字._-' },
          ]}
          extra={editing ? '建后不可改：它进会话绑定键，更名会使既有 IM 会话失联' : '唯一标识该通道（如 lark-main）'}
        >
          <Input disabled={editing} placeholder="lark-main" />
        </Form.Item>
        <Form.Item
          name="credential_ref"
          label="飞书凭证"
          rules={[{ required: true, message: '请选择飞书凭证实例' }]}
          extra={
            credOptions.length === 0 ? (
              <Typography.Text type="warning">
                暂无可用凭证：请先到「凭证」页创建 type=飞书自建应用 的实例（App ID + App Secret）
              </Typography.Text>
            ) : (
              '密钥密封存储，本页只选引用'
            )
          }
        >
          <Select
            placeholder="选择 type=lark 的凭证实例"
            options={credOptions.map((c) => ({ value: c.name, label: c.name }))}
          />
        </Form.Item>
        <Form.Item name="enabled" label="创建后立即启用" valuePropName="checked">
          <Switch />
        </Form.Item>
        <Form.Item name="expert" label="钉住专家（可选）" extra="留空=按输入自动路由专家">
          <Input placeholder="如 platform/ask-ops" />
        </Form.Item>
        <Form.Item name="entry" label="入口（可选）" extra="缺省 incident">
          <Input placeholder="incident" />
        </Form.Item>
        <Form.Item name="host" label="主机标识（可选）" extra="缺省 localhost；首轮建会话的 host 归属">
          <Input placeholder="localhost" />
        </Form.Item>
        <Form.Item name="group_routing" label="群聊路由">
          <Select options={ROUTING_OPTIONS} />
        </Form.Item>
      </Form>
      {editing && initial?.error ? (
        <Alert type="error" showIcon message={`最近启动失败：${initial.error}`} />
      ) : null}
    </Modal>
  );
}
