// 新建会话：报障/巡检/查询入口；成功后回调 onCreated(session_id)。
import { App as AntApp, Form, Input, Modal, Select } from 'antd';
import { useState } from 'react';
import { ApiError } from '../../api/client';
import { createSession } from '../../api/sessions';

export function CreateSessionModal(props: {
  open: boolean;
  onClose: () => void;
  onCreated: (sessionId: string) => void;
}) {
  const { open, onClose, onCreated } = props;
  const { message } = AntApp.useApp();
  const [form] = Form.useForm();
  const [busy, setBusy] = useState(false);

  const submit = () => {
    form
      .validateFields()
      .then((v) => {
        setBusy(true);
        return createSession(v.input, v.host ?? '', v.entry).then((r) => {
          form.resetFields();
          onClose();
          onCreated(r.session_id);
        });
      })
      .catch((e) => {
        if (e instanceof ApiError) message.error(e.message);
        // 表单校验错误留在表单上
      })
      .finally(() => setBusy(false));
  };

  return (
    <Modal
      title="新建会话"
      open={open}
      onCancel={onClose}
      onOk={submit}
      confirmLoading={busy}
      okText="创建"
      cancelText="取消"
    >
      <Form form={form} layout="vertical" initialValues={{ entry: 'incident' }}>
        <Form.Item name="entry" label="入口" rules={[{ required: true }]}>
          <Select
            options={[
              { value: 'incident', label: '报障（incident）' },
              { value: 'patrol', label: '巡检（patrol）' },
              { value: 'query', label: '查询（query）' },
            ]}
          />
        </Form.Item>
        <Form.Item name="host" label="目标主机（可选）">
          <Input placeholder="hostgroup / IP / 主机名" />
        </Form.Item>
        <Form.Item
          name="input"
          label="问题描述"
          rules={[{ required: true, message: '请描述故障现象或巡检诉求' }]}
        >
          <Input.TextArea rows={4} placeholder="例：web-3 机器 load 飙高，SSH 变慢，请排查" />
        </Form.Item>
      </Form>
    </Modal>
  );
}
