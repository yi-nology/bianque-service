// 鉴权设置：JWT + 操作者显示名（D2）；保存后回调刷新（列表可能因鉴权而变）。
import { Form, Input, Modal, Space, Typography } from 'antd';
import { useEffect } from 'react';
import { operator as currentOperator, setOperator, setToken, token as currentToken } from '../../api/client';

export function AuthModal(props: { open: boolean; onClose: () => void; onSaved: () => void }) {
  const { open, onClose, onSaved } = props;
  const [form] = Form.useForm();

  useEffect(() => {
    if (open) {
      form.setFieldsValue({
        token: currentToken(),
        operator: currentOperator() === 'interactive-user' ? '' : currentOperator(),
      });
    }
  }, [open, form]);

  return (
    <Modal
      title="鉴权设置"
      open={open}
      onCancel={onClose}
      onOk={() => {
        const { token, operator } = form.getFieldsValue();
        setToken(token ?? '');
        setOperator(operator ?? '');
        onClose();
        onSaved();
      }}
      okText="保存并关闭"
      cancelText="取消"
    >
      <Form form={form} layout="vertical">
        <Space direction="vertical" style={{ width: '100%' }} size={4}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            Token 获取：`bianque -mint {'<user>'}`（开发便利）；生产由 passport 签发。留空 = 匿名（服务端关闭鉴权时可用）。
          </Typography.Text>
        </Space>
        <Form.Item name="token" style={{ marginBottom: 12 }}>
          <Input.TextArea rows={3} placeholder="粘贴 JWT（localStorage: bianque_token）" />
        </Form.Item>
        <Form.Item name="operator" style={{ marginBottom: 0 }}>
          <Input placeholder="操作者显示名（localStorage: bianque_operator）" />
        </Form.Item>
      </Form>
    </Modal>
  );
}
