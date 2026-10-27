// 工作流「外部嵌入」弹窗（批次四百五十四）：把**这一条**工作流以可嵌入小气泡的形态
// 交给外部程序——片段、试一试、治理口径一次给全。
//
// # 为什么入口长在工作流旁边，而不是只放一个设置页
//
// 被嵌入的**就是这条工作流** ⇒ 「哪条工作流、给谁、怎么嵌」是同一次决策。
// 放在设置页里，管理员要先「记住 slug → 去设置页 → 手工拼片段」，中间任何一步断了
// 都会变成「复制出去挂不上」⇒ 而挂不上**没人会来问**。
//
// # 谁能被嵌入（硬口径，不是建议）
//
// 外部接入面以**机器身份**看工作流清单 ⇒ 只看得到**平台全局链 + 包声明链**
// （服务端 ChainSvc.List 对非 admin viewer 用 TeamRowsVisible 过滤掉团队私有链）。
// ⇒ 团队私有链（team_id 非空）**不能**给外部嵌入：片段里带这个 slug，接入方拿到后
// 挂不上、工作流选择器里也没有它 ⇒ **按钮直接禁用并说明原因**，而不是给一个
// 「看起来能用、其实必然失败」的片段。
import { Alert, App as AntApp, Button, Descriptions, Modal, Space, Tag, Typography } from 'antd';
import { CodeOutlined, CopyOutlined, ExportOutlined } from '@ant-design/icons';
import { useState } from 'react';
import type { ChainTemplateView } from '../../types/api';
import { extapiDemoUrl, extapiEmbedSnippet } from '../../api/extapi';
import { chainEmbeddable } from '../../utils/extapiEmbed';

const { Paragraph, Text } = Typography;

export { chainEmbeddable };

export function ChainEmbedModal({
  chain,
  onClose,
}: {
  chain: ChainTemplateView | null;
  onClose: () => void;
}) {
  const { message } = AntApp.useApp();
  const [copied, setCopied] = useState(false);
  if (!chain) return null;
  const ok = chainEmbeddable(chain.team_id);
  const snippet = extapiEmbedSnippet({ workflow: chain.slug });

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(snippet);
      setCopied(true);
      message.success('嵌入片段已复制');
      setTimeout(() => setCopied(false), 1600);
    } catch {
      message.error('复制失败，请手动选中');
    }
  };

  // 试一试：把这条工作流带进接入演示页（演示页读 ?workflow= 预选）
  const demoUrl = `${extapiDemoUrl()}?workflow=${encodeURIComponent(chain.slug)}`;

  return (
    <Modal
      open
      onCancel={onClose}
      width={720}
      title={
        <Space>
          <CodeOutlined />
          外部嵌入
          <Text type="secondary" style={{ fontWeight: 400, fontSize: 13 }}>
            {chain.name || chain.slug}
          </Text>
        </Space>
      }
      footer={
        <Space>
          <Button
            icon={<ExportOutlined />}
            disabled={!ok}
            onClick={() => window.open(demoUrl, '_blank', 'noopener')}
          >
            试一试（打开接入演示页）
          </Button>
          <Button type="primary" ghost icon={<CopyOutlined />} disabled={!ok} onClick={() => void copy()}>
            {copied ? '已复制' : '复制嵌入片段'}
          </Button>
        </Space>
      }
    >
      <Descriptions size="small" column={1} bordered style={{ marginBottom: 12 }}>
        <Descriptions.Item label="工作流 slug">
          <Text code>{chain.slug}</Text>
        </Descriptions.Item>
        <Descriptions.Item label="对外可见性">
          {ok ? (
            <Tag color="green">可嵌入（平台全局链 / 包声明链）</Tag>
          ) : (
            <Tag color="default">不可嵌入（团队私有链）</Tag>
          )}
        </Descriptions.Item>
      </Descriptions>

      {!ok && (
        <Alert
          type="warning"
          showIcon
          message="这条工作流不能对外嵌入"
          description={
            <Paragraph style={{ marginBottom: 0 }}>
              外部接入面以<strong>机器身份</strong>看工作流清单，服务端只放行
              <strong>平台全局链与包声明链</strong>；团队私有链（<Text code>team_id</Text> 非空）
              对外不可见 ⇒ 嵌出去后接入方的工作流选择器里没有它、启动运行也会被拒。
              <br />
              若确实要对外提供：请把这条工作流建成<strong>全局链</strong>（去掉团队归属）。
            </Paragraph>
          }
          style={{ marginBottom: 12 }}
        />
      )}

      {ok && (
        <>
          <Paragraph type="secondary" style={{ fontSize: 13 }}>
            把这一行贴进对方页面的 <Text code>&lt;/body&gt;</Text> 前即可——零构建、零依赖；
            气泡默认选中这条工作流，用户也能在气泡里改选别的。
          </Paragraph>
          <pre
            style={{
              margin: 0,
              padding: 14,
              background: 'rgba(17,24,39,0.05)',
              borderRadius: 10,
              fontSize: 12.5,
              whiteSpace: 'pre-wrap',
              wordBreak: 'break-all',
            }}
          >
            {snippet}
          </pre>
          <Alert
            type="info"
            showIcon
            style={{ marginTop: 12 }}
            message="嵌入前要确认的三件事"
            description={
              <Space direction="vertical" size={2}>
                <Text style={{ fontSize: 12.5 }}>
                  ① <strong>服务端已开启外部接入面</strong>且 token 非空（缺省硬关）——
                  设置 → 集成 → 外部接入。
                </Text>
                <Text style={{ fontSize: 12.5 }}>
                  ② <strong>对方站点来源已登记</strong>（跨源嵌入时）——
                  <Text code>ext_api.allowed_origins</Text>；同源部署无需登记。
                </Text>
                <Text style={{ fontSize: 12.5 }}>
                  ③ 治理口径：外部调用以机器身份发起、<strong>钉在 plan 档</strong>——
                  诊断照跑，改动类动作仍须人在扁鹊控制台批。
                </Text>
              </Space>
            }
          />
        </>
      )}
    </Modal>
  );
}
