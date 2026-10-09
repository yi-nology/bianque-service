// 底部输入条：@ant-design/x Sender（Enter 提交 / Shift+Enter 换行）。
// 终态会话的注入重开一轮编排；运行中注入自动排队、本轮成功收尾后续跑（后端消费）；
// 运行中另有「接管并重启」（takeover：中断当前轮立即开新一轮）与「停止」（取消编排）。
// onSubmit/onTakeover 返回 false（注入失败）时保留输入与待发附件——长故障描述打两遍
// 是真痛苦。composerDraftStore 外部预填（澄清快捷应答）：draft 变化即并入输入框，
// 确认权在用户。模式切换器（批次三十九，对标 ZCode composer 左下模式簇）：auto 智能
// 分诊 / quick 快答 / deep 深诊——会话级档位即时生效，下一轮编排走对应流程。
// 附件上传（批次八十三，先传后绑）：选中即传（Upload beforeUpload 拦截自传），待发
// 芯片可移除；随提交下发 file_ids，成功即清、失败保留（与文本同纪律）。
// 输入台内聚（批次一百六十七）：待发附件收进 Sender header（X Attachments 文件卡，
// 悬停遮罩删除）；模式簇与停止/接管收进 Sender footer（输入卡内左下，卡外不再露行）。
import { DeleteOutlined, PauseCircleOutlined, PaperClipOutlined } from '@ant-design/icons';
import { Attachments, Sender } from '@ant-design/x';
import { App as AntApp, Button, Divider, Popconfirm, Segmented, Space, Tooltip, Upload } from 'antd';
import { useEffect, useState } from 'react';
import { setSessionMode, setSessionPolicyMode } from '../../api/sessions';
import { uploadFile, type UploadFileView } from '../../api/files';
import { errMsg } from '../../api/client';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import { useSessionStore } from '../../store/sessionStore';
import { policyModePlain } from '../../utils/vocab';

type ConvMode = 'auto' | 'quick' | 'deep' | 'general' | 'explore';
type PolicyMode = 'confirm' | 'auto' | 'plan' | 'full';

export function Composer(props: {
  sessionID?: string;
  convMode?: ConvMode;
  policyMode?: string;
  terminal?: boolean;
  running?: boolean;
  targetPending?: boolean;
  onSubmit: (text: string, fileIds: string[]) => Promise<boolean> | boolean | void;
  onTakeover?: (text: string, fileIds: string[]) => Promise<boolean> | boolean | void;
  onStop?: () => void;
}) {
  const { sessionID, convMode, policyMode, terminal, running, targetPending, onSubmit, onTakeover, onStop } = props;
  const { message } = AntApp.useApp();
  const retryDetail = useSessionStore((s) => s.retryDetail);
  const [value, setValue] = useState('');
  const [switching, setSwitching] = useState(false);
  const [policySwitching, setPolicySwitching] = useState(false);
  const [pendingFiles, setPendingFiles] = useState<UploadFileView[]>([]);
  const [uploading, setUploading] = useState(false);
  const draft = useComposerDraftStore((s) => s.draft);
  const seq = useComposerDraftStore((s) => s.seq);
  const consume = useComposerDraftStore((s) => s.consume);

  useEffect(() => {
    if (seq > 0 && draft) {
      setValue(draft);
      consume();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [seq]);

  // 提交后清空（成功才清）；失败时文本与附件都保留重试。
  const send = (fn?: (t: string, fids: string[]) => Promise<boolean> | boolean | void) => {
    const text = value.trim();
    if (!text || !fn) return;
    const fids = pendingFiles.map((f) => f.file_id);
    setValue('');
    void Promise.resolve(fn(text, fids)).then((ok) => {
      if (ok === false) {
        setValue(text);
        return;
      }
      setPendingFiles([]);
    });
  };

  const takeoverSend = () => send(onTakeover);

  // antd Upload 手动上传：multiple 选择时 beforeUpload 逐文件各触发一次（携带同一
  // fileList）——此处单文件处理，杜绝整批重复上传；beforeUpload 返回 LIST_IGNORE
  // 阻断默认列表，进度走待发芯片。
  const pickOne = async (f: File) => {
    setUploading(true);
    try {
      const att = await uploadFile(f);
      setPendingFiles((prev) =>
        prev.some((p) => p.file_id === att.file_id) ? prev : [...prev, att],
      );
    } catch (e) {
      message.error(errMsg(e, `上传失败：${f.name}`));
    } finally {
      setUploading(false);
    }
  };

  // 执行策略切换（批次二百五十，对标 ZCode 权限模式运行中可切）：下一轮生效（进行中的
  // 轮按已读档位跑完，thinking 同纪律）。审批分离开启时切 auto|full 服务端 403——
  // 原因经 errMsg 透出，不在前端复制钳制判据（单源在服务层）。
  const switchPolicy = (m: PolicyMode) => {
    if (!sessionID || m === ((policyMode || 'confirm') as PolicyMode)) return;
    setPolicySwitching(true);
    void setSessionPolicyMode(sessionID, m)
      .then(() => {
        message.success(`执行策略已切「${policyModePlain(m)?.label ?? m}」（下一轮生效）`);
        retryDetail();
      })
      .catch((e) => message.error(errMsg(e, '切换失败')))
      .finally(() => setPolicySwitching(false));
  };

  // 模式切换：会话级档位即时生效（进行中的轮按已读模式跑完，下一轮走新流程）
  const switchMode = (m: ConvMode) => {
    if (!sessionID || m === (convMode ?? 'auto')) return;
    setSwitching(true);
    void setSessionMode(sessionID, m)
      .then(() => {
        message.success(
          m === 'quick'
            ? '已切快速咨询：跳过分诊直派问答专家（秒级）'
            : m === 'deep'
              ? '已切深度诊断：强制完整深诊'
              : '已切回智能分诊',
        );
        retryDetail();
      })
      .catch((e) => message.error(errMsg(e, '切换失败')))
      .finally(() => setSwitching(false));
  };

  return (
    <div className="composer-dock">
      <Sender
        placeholder={
          targetPending
            ? '回复选项序号，或直接输入目标（主机名 / IP / 集群名）'
            : terminal
              ? '这台机器有新问题？直接输入，重新发起一轮诊断'
              : '随时补充信息（可附日志/配置文件），本轮结束后自动接着查'
        }
        value={value}
        onChange={setValue}
        onSubmit={(_text) => send(onSubmit)}
        prefix={
          <Upload
            multiple
            showUploadList={false}
            beforeUpload={(file) => {
              void pickOne(file);
              return Upload.LIST_IGNORE; // 手动接管：不进默认列表，进度走待发芯片
            }}
          >
            <Tooltip title="附日志 / 配置 / 截图（文本类内容会随本轮诊断一并分析）">
              <Button
                size="small"
                type="text"
                loading={uploading}
                icon={<PaperClipOutlined />}
                aria-label="上传附件"
              />
            </Tooltip>
          </Upload>
        }
        header={
          pendingFiles.length > 0 && (
            <Attachments
              className="composer-attachments"
              overflow="scrollX"
              items={pendingFiles.map((f) => ({
                uid: f.file_id,
                name: f.filename,
                size: f.size,
                status: 'done' as const,
                mask: (
                  <Button
                    size="small"
                    shape="circle"
                    icon={<DeleteOutlined />}
                    onClick={() => setPendingFiles((prev) => prev.filter((p) => p.file_id !== f.file_id))}
                  />
                ),
              }))}
            />
          )
        }
        footer={
          <Space size={8} align="center" style={{ display: 'flex', justifyContent: 'space-between', width: '100%' }}>
            <Space size={8} align="center">
              <Tooltip
                title="对话模式（谁来答）：智能分诊=词表+意图分类自动选流；快答=跳过分诊直派问答专家（秒级）；深诊=绑定链>绑定专家>强制故障链；通用=锁通用轨只读顾问（配置/内容/评估类任务，域词不劫持）；探索=多域只读体检。切换即时生效，下一轮编排走新流程。"
              >
                <Segmented
                  size="small"
                  value={convMode ?? 'auto'}
                  onChange={(v) => switchMode(v as ConvMode)}
                  disabled={switching}
                  options={[
                    { label: '智能分诊', value: 'auto' },
                    { label: '快答', value: 'quick' },
                    { label: '深诊', value: 'deep' },
                    { label: '通用', value: 'general' },
                    { label: '探索', value: 'explore' },
                  ]}
                />
              </Tooltip>
              <Divider type="vertical" style={{ margin: 0 }} />
              <Tooltip
                title={`执行策略（多大胆做）：确认=执行类方案出审批单等你批；自动=低风险系统代批中高仍审批；计划=只出方案不执行（获批后点终报「按计划执行」转执行）；全放=仅高危需确认。灾难命令黑名单与 L4 双确认任何档不豁免；切换下一轮生效。${policyModePlain(policyMode)?.detail ?? ''}`}
              >
                <Segmented
                  size="small"
                  value={(policyMode || 'confirm') as PolicyMode}
                  onChange={(v) => switchPolicy(v as PolicyMode)}
                  disabled={policySwitching}
                  options={[
                    { label: '确认', value: 'confirm' },
                    { label: '自动', value: 'auto' },
                    { label: '计划', value: 'plan' },
                    { label: '全放', value: 'full' },
                  ]}
                />
              </Tooltip>
            </Space>
            {running && (
              <Space size={8} align="center">
                <Popconfirm
                  title="停止当前编排？"
                  description="进行中的编排将被中断并落 cancelled 终态"
                  okText="停止"
                  cancelText="继续跑"
                  onConfirm={() => onStop?.()}
                >
                  <Button size="small" danger icon={<PauseCircleOutlined />}>
                    停止
                  </Button>
                </Popconfirm>
                <Tooltip title="中断当前编排，立即以这条消息开新一轮（已完成环节的摘要会带入下一轮）">
                  <Button size="small" type="primary" ghost disabled={!value.trim()} onClick={takeoverSend}>
                    接管并重启
                  </Button>
                </Tooltip>
              </Space>
            )}
          </Space>
        }
      />
    </div>
  );
}
