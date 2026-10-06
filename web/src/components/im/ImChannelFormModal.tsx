// IM 通道录入/编辑 Modal（批次九十三 DB 化）：通道 kind + 凭证实例引用下拉。
// 编辑态 slug 禁用（进会话绑定键，建后不可改）；凭证下拉按所选 kind 过滤启用实例
//（批次一百四十三起支持 lark/dingtalk/wecom/qq 四 kind，切换 kind 即清凭证引用），
// 无实例时空态引导去「凭证」页创建。批次一百零四团队作用域：admin 可留空=全局，
// 成员须挂本队（产出会话随入口落团）。
import { Alert, Form, Input, Modal, Select, Switch, Typography } from 'antd';
import { useEffect } from 'react';
import type { CredentialView } from '../../types/api';
import type { ImChannelStatusView, ImChannelSaveReq } from '../../api/im';

export type ImChannelFormValues = ImChannelSaveReq;

export interface TeamOption {
  slug: string;
  name: string;
}

interface Props {
  open: boolean;
  initial?: ImChannelStatusView; // 有值 = 编辑态
  credOptions: CredentialView[]; // 四 kind 的启用凭证实例（按 kind 过滤在本组件内）
  teamOptions: TeamOption[]; // 可挂团队（admin=全量团队；成员=本队）
  isAdmin: boolean; // admin 可建全局通道（团队留空）
  submitting?: boolean;
  onOk: (values: ImChannelFormValues) => void;
  onCancel: () => void;
}

const ROUTING_OPTIONS = [
  { value: 'shared', label: '群共享（一个群一个会话）' },
  { value: 'member', label: '按成员（每成员各一会话）' },
];

// kind 与凭证 type 同名同构（后端 channelKindRegistry 单源；此处为展示层镜像）。
const KIND_OPTIONS = [
  { value: 'lark', label: '飞书（自建应用）' },
  { value: 'dingtalk', label: '钉钉（企业内部应用）' },
  { value: 'wecom', label: '企业微信（自建应用）' },
  { value: 'qq', label: 'QQ 开放平台机器人' },
  { value: 'wecom_aibot', label: '企业微信智能机器人' },
];

const KIND_CRED_HINT: Record<string, string> = {
  lark: '飞书自建应用（App ID + App Secret）',
  dingtalk: '钉钉企业内部应用（Client ID + Client Secret）',
  wecom: '企业微信自建应用（回调两件 + corp 三件）',
  qq: 'QQ 开放平台机器人（AppID + AppSecret）',
  wecom_aibot: '企业微信智能机器人（BotID + BotSecret）',
};

export function ImChannelFormModal({ open, initial, credOptions, teamOptions, isAdmin, submitting, onOk, onCancel }: Props) {
  const [form] = Form.useForm();
  const editing = Boolean(initial);
  const kind = Form.useWatch('kind', form) ?? 'lark';
  const kindCreds = credOptions.filter((c) => c.type === kind && c.enabled);

  useEffect(() => {
    if (!open) return;
    form.setFieldsValue({
      slug: initial?.id ?? '',
      kind: initial?.kind && initial.kind !== 'loopback' ? initial.kind : 'lark',
      enabled: initial ? initial.enabled : true,
      expert: initial?.expert ?? '',
      entry: initial?.entry && initial.entry !== '' ? initial.entry : 'incident',
      host: initial?.host && initial.host !== '' ? initial.host : 'localhost',
      group_routing: initial?.group_routing && initial.group_routing !== '' ? initial.group_routing : 'shared',
      credential_ref: initial?.credential_ref ?? undefined,
      team_id: initial?.team_id ?? undefined,
    });
  }, [open, initial, form]);

  const handleOk = () => {
    form.validateFields().then((values: ImChannelFormValues) => {
      onOk({
        slug: values.slug,
        kind: values.kind,
        enabled: values.enabled,
        expert: (values.expert ?? '').trim(),
        entry: (values.entry ?? '').trim() || 'incident',
        host: (values.host ?? '').trim() || 'localhost',
        group_routing: values.group_routing ?? 'shared',
        credential_ref: values.credential_ref,
        team_id: values.team_id,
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
        <Form.Item name="kind" label="通道类型" extra={KIND_CRED_HINT[kind]}>
          <Select
            options={KIND_OPTIONS}
            onChange={() => form.setFieldValue('credential_ref', undefined)}
          />
        </Form.Item>
        <Form.Item
          name="credential_ref"
          label="凭证实例"
          rules={[{ required: true, message: '请选择凭证实例' }]}
          extra={
            kindCreds.length === 0 ? (
              <Typography.Text type="warning">
                暂无该类型可用凭证：请先到「凭证」页创建 {KIND_CRED_HINT[kind] ?? kind} 类型的实例
              </Typography.Text>
            ) : (
              '密钥密封存储，本页只选引用'
            )
          }
        >
          <Select
            placeholder={`选择 type=${kind} 的凭证实例`}
            options={kindCreds.map((c) => ({ value: c.name, label: c.name }))}
          />
        </Form.Item>
        <Form.Item
          name="team_id"
          label="所属团队"
          rules={isAdmin ? [] : [{ required: true, message: '成员建通道须挂本队' }]}
          extra={
            isAdmin
              ? '留空=全局通道（仅管理员可管）；挂团队后成员可管理本队通道，IM 产出的会话归属该团队'
              : '成员建通道须挂本队：IM 产出的会话归属该团队（本队成员可见）'
          }
        >
          <Select
            allowClear={isAdmin}
            placeholder={isAdmin ? '留空=全局通道' : '选择本队（必选）'}
            options={teamOptions.map((t) => ({ value: t.slug, label: t.name ? `${t.name}（${t.slug}）` : t.slug }))}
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
