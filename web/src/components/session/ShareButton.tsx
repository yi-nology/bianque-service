// 会话只读分享按钮（spec 2026-09-21 会话分享）：点击取或建活跃分享链接（复用同 token，
// 链接稳定）；弹窗内可复制链接/撤销分享。撤销后再次分享会换新 token，旧链接失效。
//
// 批次623：分享入口从会话头主行动收进「更多」菜单——逻辑抽成 useSessionShare（hook
// 持弹窗与状态），头部菜单只调 openShare，弹窗仍挂在会话头根节点（不放下拉内容里，
// 避免下拉收起把弹窗一起卸载）。
import { App as AntApp, Button, Input, Modal, Popconfirm, Space, Typography } from 'antd';
import { ShareAltOutlined } from '@ant-design/icons';
import { useState } from 'react';
import { createSessionShare, revokeSessionShare, type ShareView } from '../../api/sessions';
import type { SessionView } from '../../types/api';
import { errMsg } from '../../api/client';
import { copyText } from '../../utils/clipboard';

export function useSessionShare(session: SessionView) {
  const { message } = AntApp.useApp();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [revoking, setRevoking] = useState(false);
  const [share, setShare] = useState<ShareView | null>(null);
  const [revoked, setRevoked] = useState(false);

  const openShare = () => {
    setBusy(true);
    void createSessionShare(session.session_id)
      .then((r) => {
        setShare(r);
        setRevoked(false);
        setOpen(true);
      })
      .catch((e) => message.error(errMsg(e, '创建分享失败')))
      .finally(() => setBusy(false));
  };

  const doRevoke = () => {
    setRevoking(true);
    void revokeSessionShare(session.session_id)
      .then(() => {
        setRevoked(true);
        message.success('已撤销，分享链接失效');
      })
      .catch((e) => message.error(errMsg(e, '撤销失败')))
      .finally(() => setRevoking(false));
  };

  const link = share ? `${window.location.origin}/console#/share/${share.token}` : '';

  const modal = (
    <Modal
      title="只读分享"
      open={open}
      onCancel={() => setOpen(false)}
      footer={
        <Space>
          {share && !revoked && (
            <Popconfirm
              title="撤销该分享？"
              description="撤销后原链接立即失效；再次分享会生成新链接。"
              okText="撤销"
              cancelText="取消"
              onConfirm={doRevoke}
            >
              <Button danger loading={revoking}>撤销分享</Button>
            </Popconfirm>
          )}
          <Button
            type="primary"
            onClick={() => {
              void copyText(link).then(() => message.success('链接已复制'));
            }}
          >
            复制链接
          </Button>
        </Space>
      }
    >
      <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
        链接持有者可在控制台<b>只读</b>查看本会话（时间线/报告/工具审计），无法输入或操作。
      </Typography.Paragraph>
      <Input readOnly value={link} />
      {revoked && (
        <Typography.Text type="warning" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
          该分享已撤销，原链接已失效；可重新分享生成新链接。
        </Typography.Text>
      )}
    </Modal>
  );

  return { openShare, busy, modal };
}

export function ShareButton({ session }: { session: SessionView }) {
  const { openShare, busy } = useSessionShare(session);
  return (
    <Button size="small" icon={<ShareAltOutlined />} loading={busy} onClick={openShare}>
      分享
    </Button>
  );
}