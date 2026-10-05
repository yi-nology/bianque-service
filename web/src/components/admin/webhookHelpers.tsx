// WebhooksView 系共用工具：接入端点/curl 示例拼接、一键复制、创建/重置密钥的一次性展示弹窗（secret 仅创建/重置响应返回一次）。
import type { ReactNode } from 'react';
import { Typography } from 'antd';
import { copyText } from '../../utils/clipboard';

const HOOK_BASE = '/api/v1/hooks';

// antd App.useApp() 实例的结构化最小类型（避免深路径 import，实际实例天然满足）
type NoticeApi = { success: (content: string) => void };
type SuccessModalApi = {
  success: (config: { title?: ReactNode; width?: number; content?: ReactNode; okText?: string }) => unknown;
};

export const endpointOf = (name: string) => `${HOOK_BASE}/${name}`;

export const curlOf = (name: string) =>
  `curl -X POST <origin>${endpointOf(name)} \\\n  -H 'Authorization: Bearer <secret>' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"level":"critical","labels":{"ns":"prod","job":"api"},"summary":"OOMKilled"}'`;

export const curlLive = (name: string) => curlOf(name).replace('<origin>', window.location.origin);

export const copyEndpoint = (message: NoticeApi, name: string) =>
  void copyText(`${window.location.origin}${endpointOf(name)}`).then(() => message.success('接入 URL 已复制'));

export const copyCurl = (message: NoticeApi, text: string) =>
  void copyText(text).then(() => message.success('curl 示例已复制'));

// 一次性密钥展示弹窗：创建（源抽屉 submit）与重置（主面 resetSecret）两条路径共用；
// signatureRequired 由调用方传入（创建路径读表单、重置路径读源自身的签名开关）。
export const secretModal = (
  modal: SuccessModalApi,
  opts: { title: string; name: string; secret: string; signatureRequired?: boolean },
) => {
  modal.success({
    title: opts.title,
    width: 560,
    content: (
      <div style={{ marginTop: 8, display: 'grid', gap: 8 }}>
        <Typography.Text type="warning">接入密钥仅此一次展示，请立即复制保存：</Typography.Text>
        <code style={{ userSelect: 'all', wordBreak: 'break-all', background: 'rgba(0,0,0,0.06)', padding: '6px 10px', borderRadius: 6 }}>{opts.secret}</code>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          接入：<code>POST {HOOK_BASE}/{opts.name}</code>，头 <code>Authorization: Bearer &lt;secret&gt;</code>
          {opts.signatureRequired ? '，或 HMAC 签名 X-Bianque-Signature: sha256=&lt;hex(body)&gt;' : ''}
        </Typography.Text>
      </div>
    ),
    okText: '已复制备用',
  });
};
