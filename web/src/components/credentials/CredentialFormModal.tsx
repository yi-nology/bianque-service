// 凭证录入/编辑 Modal：按类型 schema 动态渲染字段（spec §4.1 kind 词表 → antd 控件映射）。
// 编辑态 secret 类字段留空 = 保持不变（提交时空串删除该键，后端 Update 同语义）。
import { Form, Input, InputNumber, Modal, Select, Switch, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type { CredentialTypeView, CredentialView, FieldDefView } from '../../types/api';
import { useAuthStore } from '../../store/authStore';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';

export interface CredentialFormValues {
  name: string;
  fields: Record<string, string>;
  labels: string[];
  scope: string;   // 作用域三档（批次九十四）：global|team|user；空=global
  team_id: string; // scope=team 必填（团队 slug）
}

interface Props {
  open: boolean;
  type: CredentialTypeView;
  initial?: CredentialView; // 有值 = 编辑态
  // NL 草稿预填（批次一百八十三）：只含非敏感字段；secret 类留白由用户粘贴。
  // 与 initial（编辑态掩码回填）互斥——prefill 仅新建态使用。
  prefill?: { name?: string; fields?: Record<string, string>; labels?: string[]; scope?: string };
  refOptions: CredentialView[]; // credential_ref 候选（同类型且 enabled，排除自身）
  submitting?: boolean;
  onOk: (values: CredentialFormValues) => void;
  onCancel: () => void;
}

export function CredentialFormModal({ open, type, initial, prefill, refOptions, submitting, onOk, onCancel }: Props) {
  const [form] = Form.useForm();
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const teams = useTeamInfos(open);
  const [fieldErrors, setFieldErrors] = useState<string[]>([]);
  const scopeValue = Form.useWatch('scope', form) ?? 'global';

  useEffect(() => {
    if (!open) return;
    setFieldErrors([]);
    const fields: Record<string, string> = {};
    for (const f of type.fields) {
      const current = initial?.masked?.[f.name];
      // 编辑态 masked 是掩码不能回填；初始只回填非密文字段与 default
      if (!isSecret(f) && current && current !== '******') fields[f.name] = current;
      else if (!isSecret(f) && prefill?.fields?.[f.name]) fields[f.name] = prefill.fields[f.name];
      else if (!isSecret(f) && f.default) fields[f.name] = f.default;
    }
    form.setFieldsValue({
      name: initial?.name ?? prefill?.name,
      fields,
      labels: initial?.labels ?? prefill?.labels ?? [],
      scope: initial?.scope || prefill?.scope || 'global',
      team_id: initial?.team_id ?? '',
    });
  }, [open, initial, prefill, type, form]);

  const handleOk = () => {
    form
      .validateFields()
      .then((values: { name: string; fields: Record<string, string>; labels?: string[] }) => {
        const fields: Record<string, string> = {};
        const missing: string[] = [];
        for (const f of type.fields) {
          const raw = values.fields?.[f.name];
          const v = raw == null ? '' : String(raw);
          if (isSecret(f) && initial && v === '') continue; // 留空=保持不变
          if (v === '' && f.default) {
            fields[f.name] = f.default;
            continue;
          }
          if (v === '' && f.required) {
            missing.push(f.title || f.name);
            continue;
          }
          if (v !== '') fields[f.name] = v;
        }
        if (missing.length > 0) {
          setFieldErrors(missing);
          return;
        }
        setFieldErrors([]);
        onOk({
          name: values.name.trim(),
          fields,
          labels: values.labels ?? [],
          scope: (values as { scope?: string }).scope ?? 'global',
          team_id: (values as { team_id?: string }).team_id ?? '',
        });
      })
      .catch(() => undefined);
  };

  return (
    <Modal
      title={(initial ? '编辑凭证 · ' : '新建凭证 · ') + type.title}
      open={open}
      onOk={handleOk}
      onCancel={onCancel}
      confirmLoading={submitting}
      okText={initial ? '保存' : '创建'}
      cancelText="取消"
      width={560}
      destroyOnHidden
    >
      <Form form={form} layout="vertical">
        <Form.Item
          name="name"
          label="实例名"
          tooltip="SSH 凭证的实例名必须与目标机在 ask-ops 侧的主机别名一致（会话 host 参数按此命中）"
          rules={[
            { required: true, message: '实例名必填' },
            {
              pattern: /^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$/,
              message: '仅允许字母数字与 . _ -',
            },
          ]}
        >
          <Input placeholder="如 kylin-39 / prod-cluster" disabled={!!initial} />
        </Form.Item>
        {type.fields.map((f) => (
          <Form.Item key={f.name} label={f.title + (f.required ? ' *' : '')} extra={f.help} name={['fields', f.name]} valuePropName={f.kind === 'bool' ? 'checked' : 'value'}>
            {renderField(f, initial, refOptions)}
          </Form.Item>
        ))}
        <Form.Item name="labels" label="标签（可选）">
          <Select mode="tags" open={false} placeholder="如 lab / 生产（回车添加）" />
        </Form.Item>
        <Form.Item
          name="scope"
          label="作用域"
          tooltip="global=全员可用（仅管理员）；team=本队共享（批次二百四十二写面下放：本队成员可建）；user=仅自己可见"
        >
          <Select
            options={[
              ...(isAdmin ? [{ value: 'global', label: 'global（全员）' }] : []),
              { value: 'team', label: 'team（指定团队）' },
              { value: 'user', label: 'user（仅自己）' },
            ]}
          />
        </Form.Item>
        {scopeValue === 'team' && (
          <Form.Item name="team_id" label="团队" rules={[{ required: true, message: 'scope=team 需选团队' }]}>
            {teams.length > 0 ? (
              <Select placeholder="选择本队" options={toTeamOptions(teams)} showSearch optionFilterProp="label" />
            ) : (
              <Input placeholder="团队 slug（团队页创建）" />
            )}
          </Form.Item>
        )}
        {fieldErrors.length > 0 && (
          <Typography.Text type="danger">必填字段未填：{fieldErrors.join('、')}</Typography.Text>
        )}
      </Form>
    </Modal>
  );
}

function isSecret(f: FieldDefView): boolean {
  return f.kind === 'secret' || f.kind === 'secret_multiline';
}

function renderField(f: FieldDefView, initial?: CredentialView, refOptions?: CredentialView[]) {
  const editing = !!initial;
  switch (f.kind) {
    case 'int':
      return <InputNumber style={{ width: '100%' }} placeholder={f.placeholder || (f.default ? `缺省 ${f.default}` : '')} />;
    case 'bool':
      return <Switch />;
    case 'enum':
      return (
        <Select options={(f.options ?? []).map((o) => ({ value: o, label: o }))} placeholder={f.placeholder} allowClear />
      );
    case 'secret':
      return <Input.Password placeholder={editing ? '留空 = 保持不变' : f.placeholder} autoComplete="new-password" />;
    case 'secret_multiline':
      return <Input.TextArea rows={8} placeholder={editing ? '留空 = 保持不变' : f.placeholder} />;
    case 'credential_ref':
      return (
        <Select
          allowClear
          placeholder="选择另一条凭证"
          options={(refOptions ?? [])
            .filter((c) => c.name !== initial?.name)
            .map((c) => ({ value: c.name, label: `${c.name}（${c.type}）` }))}
        />
      );
    default:
      return <Input placeholder={f.placeholder} />;
  }
}
