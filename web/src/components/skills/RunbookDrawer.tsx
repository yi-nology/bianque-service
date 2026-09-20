// Runbook 提炼/新建抽屉（双入口共用）：会话头「提炼 Runbook」传入 draft（LLM 草稿预填），
// 技能页「新建技能」传 draft=null（空白表单）。确认后 POST /skills 落盘并热生效。
import { App as AntApp, Alert, AutoComplete, Button, Drawer, Form, Input, Space, Tag } from 'antd';
import { useEffect, useState } from 'react';
import { createSkill, type SkillDraftResult } from '../../api/inventory';
import { errMsg } from '../../api/client';

const { TextArea } = Input;

// 落包候选：内置包 + 平台级 _shared（服务端会校验存在性，此处仅提示常用项，允许自由输入）。
const PACK_OPTIONS = ['os-basics', '_shared'].map((v) => ({ value: v }));

interface FormValues {
  pack: string;
  name: string;
  description: string;
  content: string;
}

export function RunbookDrawer({
  open,
  draft,
  onClose,
  onCreated,
}: {
  open: boolean;
  draft: SkillDraftResult | null;
  onClose: () => void;
  onCreated?: (name: string) => void;
}) {
  const { message } = AntApp.useApp();
  const [submitting, setSubmitting] = useState(false);
  const [form] = Form.useForm<FormValues>();

  useEffect(() => {
    if (!open) return;
    form.setFieldsValue({
      pack: draft?.pack || 'os-basics',
      name: draft?.name || '',
      description: draft?.description || '',
      content: draft?.content || '',
    });
  }, [open, draft, form]);

  const submit = (v: FormValues) => {
    setSubmitting(true);
    void createSkill(v)
      .then((r) => {
        message.success(`技能「${r.name}」已创建并热生效`);
        onCreated?.(r.name);
        onClose();
      })
      .catch((e) => message.error(errMsg(e, '创建失败')))
      .finally(() => setSubmitting(false));
  };

  return (
    <Drawer
      title={draft ? '提炼 Runbook（确认入库）' : '新建技能'}
      width={760}
      open={open}
      onClose={onClose}
      destroyOnClose
      extra={
        <Button type="primary" size="small" loading={submitting} onClick={() => form.submit()}>
          创建并生效
        </Button>
      }
    >
      <Space direction="vertical" style={{ width: '100%' }} size={10}>
        {draft?.mock && (
          <Alert
            type="warning"
            showIcon
            message="mock 模式草稿"
            description="当前服务为 mock LLM：以下内容是最终报告的占位归档，入库前请人工改写方法论正文。"
          />
        )}
        <Form form={form} layout="vertical" onFinish={submit}>
          <Space size={8} style={{ display: 'flex' }}>
            <Form.Item name="pack" label="归属领域包" rules={[{ required: true, message: '必填' }]}>
              <AutoComplete options={PACK_OPTIONS} style={{ width: 180 }} placeholder="os-basics" />
            </Form.Item>
            <Form.Item
              name="name"
              label="技能名"
              rules={[
                { required: true, message: '必填' },
                { pattern: /^[a-z][a-z0-9-]{1,63}$/, message: '小写字母开头，仅小写字母/数字/连字符' },
              ]}
            >
              <Input style={{ width: 260 }} placeholder="io-triage" />
            </Form.Item>
          </Space>
          <Form.Item name="description" label="描述（frontmatter description，50 字内）">
            <Input placeholder="适用症状一句话概括" />
          </Form.Item>
          <Form.Item
            name="content"
            label="SKILL.md 全文（frontmatter + 正文）"
            rules={[{ required: true, message: '必填' }]}
          >
            <TextArea rows={20} style={{ fontFamily: 'monospace', fontSize: 12 }} />
          </Form.Item>
        </Form>
        <Space size={6}>
          <Tag>保存后自动 reload 热生效</Tag>
          <Tag>新技能默认 experimental，可在技能页切换注入模式</Tag>
        </Space>
      </Space>
    </Drawer>
  );
}
