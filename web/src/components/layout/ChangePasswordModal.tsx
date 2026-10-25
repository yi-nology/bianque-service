// 改密弹窗（批次四百四十三：初始口令治理的前端出口）。
//
// ⭐ 为什么必须有它：此前**前端有 `changePassword` 客户端、却没有任何 UI 调用它**
// ⇒ 控制台里**改不了密码** ⇒ 顶栏那个「默认口令」红标是个**死路**（提示了却无法处置）。
// 而服务端一旦真正强制「初始口令必须改」，**没有这个弹窗就等于把管理员锁在门外**
// ⇒ 强制面与出口必须同批落地（先有路，再设卡）。
import { App as AntApp, Form, Input, Modal } from 'antd';
import { useState } from 'react';
import { errMsg, setToken } from '../../api/client';
import { changePassword } from '../../api/auth';
import { useAuthStore } from '../../store/authStore';

export function ChangePasswordModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { message } = AntApp.useApp();
  const setDefaultPassword = useAuthStore((s) => s.setDefaultPassword);
  const [form] = Form.useForm<{ old_password: string; new_password: string; confirm: string }>();
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    const v = await form.validateFields();
    setBusy(true);
    try {
      const res = await changePassword(v.old_password, v.new_password);
      // ⭐ **换上新 token**（批次四百四十四）：服务端在改密时递增令牌代次 ⇒ 本机这枚
      // 也作废了 ⇒ 不换就是「改完密码当场被登出」。
      if (res?.token) setToken(res.token);
      // 改密完成 ⇒ 解除「初始口令」标记（与服务端 ClearMustChangePassword 同语义；
      // 服务端还递增了令牌代次 ⇒ 其它设备的存量登录态一并作废）。
      setDefaultPassword(false);
      message.success('密码已修改（其它设备的登录态已一并失效）');
      form.resetFields();
      onClose();
    } catch (e) {
      message.error(errMsg(e, '改密失败'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title="修改密码"
      open={open}
      onCancel={onClose}
      onOk={() => void submit()}
      confirmLoading={busy}
      okText="保存"
      cancelText="取消"
      destroyOnClose
    >
      <Form form={form} layout="vertical" preserve={false}>
        <Form.Item name="old_password" label="当前密码" rules={[{ required: true, message: '请输入当前密码' }]}>
          <Input.Password placeholder="当前密码" autoComplete="current-password" />
        </Form.Item>
        <Form.Item
          name="new_password"
          label="新密码"
          rules={[
            { required: true, message: '请输入新密码' },
            { min: 8, message: '密码至少 8 位' },
            { max: 64, message: '密码最长 64 位' },
          ]}
        >
          <Input.Password placeholder="新密码（至少 8 位）" autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          name="confirm"
          label="确认新密码"
          dependencies={['new_password']}
          rules={[
            { required: true, message: '请再输入一次新密码' },
            ({ getFieldValue }) => ({
              validator: (_, value) =>
                !value || getFieldValue('new_password') === value
                  ? Promise.resolve()
                  : Promise.reject(new Error('两次输入不一致')),
            }),
          ]}
        >
          <Input.Password placeholder="再输入一次新密码" autoComplete="new-password" />
        </Form.Item>
      </Form>
    </Modal>
  );
}
