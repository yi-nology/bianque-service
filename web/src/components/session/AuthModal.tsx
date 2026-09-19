// 鉴权设置：JWT + 操作者显示名（D2）；保存后回调刷新（列表可能因鉴权而变）。
// 内部细节（localStorage 键名、CLI 签发命令）收进「如何获取令牌？」折叠——
// 面向使用者的输入面只有两个框（spec 2026-09-19-console-workbench-simplify）。
import { Collapse, Form, Input, Modal } from 'antd';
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
        <Form.Item name="token" style={{ marginBottom: 12 }}>
          <Input.TextArea rows={3} placeholder="粘贴访问令牌（JWT）；留空 = 匿名（服务端关闭鉴权时可用）" />
        </Form.Item>
        <Form.Item name="operator" style={{ marginBottom: 0 }}>
          <Input placeholder="操作者显示名" />
        </Form.Item>
      </Form>
      <Collapse
        ghost
        size="small"
        items={[
          {
            key: 'how',
            label: '如何获取令牌？',
            children: (
              <Input.TextArea readOnly rows={2} value={`bianque -mint <user>   # 开发便利；生产由 passport 签发`} />
            ),
          },
        ]}
      />
    </Modal>
  );
}

