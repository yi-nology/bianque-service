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
// 斜杠命令面板（批次二百五十四，对标 ZCode 斜杠指令）：输入以 / 开头弹白名单命令——
// 路由档五切+策略档四切+帮助，全部确定性本地动作（映射既有 switchMode/switchPolicy
// 通道），不进 LLM 不进路由；Enter 精确匹配即执行，未匹配按普通文本发送（slash 前缀
// 对分诊无害）。草稿持久化（同批）：会话级 localStorage——切会话不丢长故障描述，
// 发送成功即清，外部预填（快捷应答）优先。
import { BranchesOutlined, DeleteOutlined, PauseCircleOutlined, PaperClipOutlined, SafetyCertificateOutlined } from '@ant-design/icons';
import { Attachments, Sender } from '@ant-design/x';
import { App as AntApp, Button, Popconfirm, Popover, Tag, Tooltip, Typography, Upload } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { ClipboardEvent, DragEvent, ReactNode } from 'react';
import { setSessionMode, setSessionPinned, setSessionPolicyMode } from '../../api/sessions';
import { listExperts, type ExpertView } from '../../api/experts';
import { uploadFile, type UploadFileView } from '../../api/files';
import { errMsg } from '../../api/client';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import { useSessionStore } from '../../store/sessionStore';
import { policyModePlain } from '../../utils/vocab';
import { ContextWindowRing } from './ContextWindowRing';
import { SessionTuners } from './SessionControls';
import type { SessionView } from '../../types/api';

type ConvMode = 'auto' | 'quick' | 'deep' | 'general' | 'explore';
type PolicyMode = 'confirm' | 'auto' | 'plan' | 'full';

// SlashCmd 白名单命令表（批次二百五十四）：run 由组件内闭包提供（携带 sessionID/
// 切换函数上下文）；这里只声明命令词与释义——增命令=加一行，无后端联动。
interface SlashCmdDef {
  key: string;
  label: string;
  desc: string;
  kind: 'mode' | 'policy' | 'unpin' | 'help';
  target?: ConvMode | PolicyMode;
}
const SLASH_CMDS: SlashCmdDef[] = [
  { key: '/分诊', label: '智能分诊', desc: '对话模式=自动（词表+意图分诊选流）', kind: 'mode', target: 'auto' },
  { key: '/快答', label: '快速咨询', desc: '对话模式=跳过分诊直派问答专家', kind: 'mode', target: 'quick' },
  { key: '/深诊', label: '深度诊断', desc: '对话模式=绑定链>绑定专家>故障链', kind: 'mode', target: 'deep' },
  { key: '/通用', label: '通用任务', desc: '对话模式=锁只读通用顾问', kind: 'mode', target: 'general' },
  { key: '/探索', label: '探索巡检', desc: '对话模式=多域只读体检', kind: 'mode', target: 'explore' },
  { key: '/确认', label: '执行·确认', desc: '策略=执行类方案出审批单', kind: 'policy', target: 'confirm' },
  { key: '/自动', label: '执行·自动', desc: '策略=低风险系统代批中高仍审批', kind: 'policy', target: 'auto' },
  { key: '/计划', label: '执行·计划', desc: '策略=只出方案不执行（获批可转执行）', kind: 'policy', target: 'plan' },
  { key: '/全放', label: '执行·全放', desc: '策略=仅高危需确认（L4 不豁免）', kind: 'policy', target: 'full' },
  { key: '/解钉', label: '解除钉扎', desc: '解绑专家回落自动路由（@提及可重钉）', kind: 'unpin' },
  { key: '/帮助', label: '命令一览', desc: '列出全部斜杠命令', kind: 'help' },
];

const DRAFT_KEY = (sid: string) => `bq-composer-draft:${sid}`;

// 对话模式 / 执行策略的档位表（动作行选择器的数据源；文案与语义不变，只换承载形态）。
const CONV_MODE_OPTIONS: { value: ConvMode; label: string; hint: string }[] = [
  { value: 'auto', label: '智能分诊', hint: '词表+意图分类自动选流' },
  { value: 'quick', label: '快答', hint: '跳过分诊直派问答专家（秒级）' },
  { value: 'deep', label: '深诊', hint: '绑定链 > 绑定专家 > 强制故障链' },
  { value: 'general', label: '通用', hint: '锁只读通用顾问（配置/内容/评估）' },
  { value: 'explore', label: '探索', hint: '多域只读体检' },
];

const POLICY_MODE_OPTIONS: { value: PolicyMode; label: string; hint: string }[] = [
  { value: 'confirm', label: '确认', hint: '执行类方案出审批单等你批' },
  { value: 'auto', label: '自动', hint: '低风险系统代批，中高仍审批' },
  { value: 'plan', label: '计划', hint: '只出方案不执行（获批后可转执行）' },
  { value: 'full', label: '全放', hint: '仅高危需确认（L4 不豁免）' },
];

// 动作行的档位选择器（octop ChatInputActionsRow + .secondaryBtn:824-830 配方）：
// 36px 圆形图标钮 + 弹出单选列表；当前档位在动作行中段以文字给出（octop .modeHint），
// 取代此前两个占满半行的 Segmented（5+4 项文字按钮把输入卡撑成两排——最不像 octop 的一处）。
function ModePicker(props: {
  icon: ReactNode;
  label: string;
  value: string;
  options: { value: string; label: string; hint: string }[];
  onChange: (v: string) => void;
  disabled?: boolean;
}) {
  const { icon, label, value, options, onChange, disabled } = props;
  const [open, setOpen] = useState(false);
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      trigger="click"
      placement="topLeft"
      content={
        <div className="composer-mode-menu">
          {options.map((o) => (
            <button
              key={o.value}
              type="button"
              className={`composer-mode-item${o.value === value ? ' active' : ''}`}
              onClick={() => {
                setOpen(false);
                onChange(o.value);
              }}
            >
              <span className="composer-mode-item-label">{o.label}</span>
              <span className="composer-mode-item-hint">{o.hint}</span>
            </button>
          ))}
        </div>
      }
    >
      <button type="button" className="composer-mode-btn" disabled={disabled} aria-label={label} title={label}>
        {icon}
      </button>
    </Popover>
  );
}

// 输入历史（批三百，octop 对标 ↑/↓ 翻查）：会话级 localStorage——发出的输入按序入史
//（相邻重复去重，封顶 50 条）；空输入 ↑ 回翻最近一条、继续 ↑ 更早、↓ 前翻，翻过
// 最新一档即退出翻查回空。非空输入不动 ↑/↓（翻查不顶掉编辑中的草稿——宁窄勿吞）；
// 斜杠/@ 候选弹层打开时让位（弹层内导航语义优先）。
const HIST_KEY = (sid: string) => `bq-composer-hist:${sid}`;
const HIST_CAP = 50;

function readHistory(sid?: string): string[] {
  if (!sid) return [];
  try {
    const raw = localStorage.getItem(HIST_KEY(sid));
    const arr: unknown = raw ? JSON.parse(raw) : [];
    return Array.isArray(arr) ? arr.filter((x): x is string => typeof x === 'string') : [];
  } catch {
    return []; // 隐私模式等不可用：历史降级不炸输入台
  }
}
function pushHistory(sid: string | undefined, text: string): void {
  if (!sid || !text) return;
  try {
    const hist = readHistory(sid);
    if (hist[hist.length - 1] === text) return; // 相邻重复不入史
    localStorage.setItem(HIST_KEY(sid), JSON.stringify([...hist, text].slice(-HIST_CAP)));
  } catch {
    /* 同上，静默降级 */
  }
}

function readDraft(sid?: string): string {
  if (!sid) return '';
  try {
    return localStorage.getItem(DRAFT_KEY(sid)) ?? '';
  } catch {
    return ''; // 隐私模式等 localStorage 不可用：功能降级不炸输入台
  }
}
function writeDraft(sid: string | undefined, text: string): void {
  if (!sid) return;
  try {
    if (text) localStorage.setItem(DRAFT_KEY(sid), text);
    else localStorage.removeItem(DRAFT_KEY(sid));
  } catch { /* 同上，静默降级 */ }
}

export function Composer(props: {
  sessionID?: string;
  session?: SessionView; // 会话级「下一轮生效」控件（思考档/模型档案）的宿主
  convMode?: ConvMode;
  policyMode?: string;
  terminal?: boolean;
  running?: boolean;
  targetPending?: boolean;
  onSubmit: (text: string, fileIds: string[]) => Promise<boolean> | boolean | void;
  onTakeover?: (text: string, fileIds: string[]) => Promise<boolean> | boolean | void;
  onStop?: () => void;
}) {
  const { sessionID, session, convMode, policyMode, terminal, running, targetPending, onSubmit, onTakeover, onStop } = props;
  const { message, modal } = AntApp.useApp();
  const retryDetail = useSessionStore((s) => s.retryDetail);
  // 初挂载即取回本会话草稿（批次二百五十四：刷新/再次进入不丢）；切会话走下方 effect。
  const [value, setValue] = useState(() => readDraft(sessionID));
  const [switching, setSwitching] = useState(false);
  const [policySwitching, setPolicySwitching] = useState(false);
  const [pendingFiles, setPendingFiles] = useState<UploadFileView[]>([]);
  const [uploading, setUploading] = useState(false);
  // 拖拽/粘贴上传（批次628）：日志/截图场景不必再点回形针——整块输入区可拖入，
  // 输入框可粘贴文件（图片/日志）；复用 pickOne 的单文件上传与待发芯片。
  const [dragOver, setDragOver] = useState(false);
  // 候选面板键盘导航（批次623）：此前 @/斜杠候选只能用鼠标点；↑/↓ 选择、Enter 确认、
  // Esc 收起。suppressSubmit 防「Enter 选择候选」同时触发 Sender 的发送。
  const [slashIdx, setSlashIdx] = useState(0);
  const [atIdx, setAtIdx] = useState(0);
  const [atSuppressed, setAtSuppressed] = useState(false);
  const [slashSuppressed, setSlashSuppressed] = useState(false);
  const suppressSubmit = useRef(false);
  const draft = useComposerDraftStore((s) => s.draft);
  const seq = useComposerDraftStore((s) => s.seq);
  const consume = useComposerDraftStore((s) => s.consume);

  useEffect(() => {
    if (seq > 0 && draft) {
      setValue(draft);
      writeDraft(sessionID, draft); // 快捷应答预填同步落草稿（与敲入同持久化面）
      consume();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [seq]);

  // 草稿持久化（批次二百五十四）：会话切换=存旧会话输入+恢复新会话草稿（长故障
  // 描述切去别的会话再回来不重打）；输入实时快照进 ref，卸载/切换时落盘。外部
  // 预填（快捷应答）经 draft store 并入，优先级在其上（seq effect 后触发覆盖）。
  const valueRef = useRef(value);
  valueRef.current = value;
  const sidRef = useRef(sessionID);
  useEffect(() => {
    if (sidRef.current === sessionID) return;
    writeDraft(sidRef.current, valueRef.current);
    sidRef.current = sessionID;
    const restored = readDraft(sessionID);
    if (restored) setValue(restored);
  }, [sessionID]);
  useEffect(() => () => writeDraft(sidRef.current, valueRef.current), []); // 卸载兜底
  const onInputChange = (v: string) => {
    setValue(v);
    setHistIdx(-1); // 真实编辑即退出翻查态
    setAtSuppressed(false);
    setSlashSuppressed(false);
    // 随敲落盘（批次二百五十四）：不只靠切换/卸载时机——浏览器崩溃/标签回收同样保内容。
    writeDraft(sessionID, v);
  };

  // 输入历史翻查（批三百）：histRef 持本会话历史，切会话即重载并退出翻查态。
  const histRef = useRef<string[]>([]);
  const [histIdx, setHistIdx] = useState(-1); // -1=未在翻查（输入=当前编辑草稿）
  useEffect(() => {
    histRef.current = readHistory(sessionID);
    setHistIdx(-1);
  }, [sessionID]);
  const setFromHistory = (text: string) => {
    setValue(text);
    writeDraft(sessionID, text);
  };

  // @专家提及（批次二百五十五，spec dialog-zcode-alignment §5 拆批——ZCode @ 文件
  // 隐喻换成专家隐喻）：词首 @ 触发候选弹层（名册过滤 ≤8），选中=运行中钉扎
  // （SetSessionPinned 服务端复用创建面校验缝），并从输入剥掉 @token——钉扎是会话
  // 属性不是消息内容；解钉走 /解钉 命令或再 @ 选他队专家。
  const [experts, setExperts] = useState<ExpertView[] | null>(null);
  const atMatch = /(?:^|\s)@([^\s@]*)$/.exec(value);
  const atQuery = atMatch ? atMatch[1] : '';
  const atCandidates = useMemo(() => {
    if (!atMatch || !experts) return [];
    const q = atMatch[1].toLowerCase();
    return experts
      .filter((e) => e.enabled)
      .filter((e) => !q || e.slug.toLowerCase().includes(q) || e.name.toLowerCase().includes(q))
      .slice(0, 8);
  }, [atMatch, experts]);
  const atOpen = !!atMatch && atCandidates.length > 0 && !atSuppressed;
  const atCur = Math.min(atIdx, Math.max(atCandidates.length - 1, 0));
  useEffect(() => {
    setAtIdx(0);
  }, [atQuery]);
  useEffect(() => {
    if (atMatch && experts === null) {
      listExperts()
        .then((r) => setExperts(r.experts ?? []))
        .catch(() => setExperts([])); // 名册不可得=功能静默降级（不炸输入台）
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [!!atMatch, experts === null]);
  const pickExpert = async (slug: string) => {
    if (!sessionID) return;
    setValue((v) => v.replace(/@[^\s@]*$/, '').trimStart());
    try {
      await setSessionPinned(sessionID, slug);
      message.success(`已钉扎 ${slug}（下一轮直派该专家；出域自动改派纪律不变）`);
      retryDetail();
    } catch (e) {
      message.error(errMsg(e, '钉扎失败'));
    }
  };
  const doUnpin = () => {
    if (!sessionID) return;
    void setSessionPinned(sessionID, '')
      .then(() => {
        message.success('已解除钉扎，回落自动路由');
        retryDetail();
      })
      .catch((e) => message.error(errMsg(e, '解钉失败')));
  };

  // 斜杠命令面板（批次二百五十四）：value 以 / 开头即弹白名单匹配——本地确定性动作
  // 映射既有 switchMode/switchPolicy 通道，不进 LLM 不进路由；Enter 精确匹配执行，
  // 未匹配按普通文本发送（slash 前缀对分诊无害）。
  const slashQuery = value.startsWith('/') ? value.trim() : '';
  const slashMatches = useMemo(
    () => (slashQuery ? SLASH_CMDS.filter((c) => c.key.startsWith(slashQuery) || c.label.includes(slashQuery.slice(1))) : []),
    [slashQuery],
  );
  const slashOpen = slashQuery.length > 0 && slashMatches.length > 0 && !slashSuppressed;
  const slashCur = Math.min(slashIdx, Math.max(slashMatches.length - 1, 0));
  useEffect(() => {
    setSlashIdx(0);
  }, [slashQuery]);
  const execSlash = (c: SlashCmdDef) => {
    setValue('');
    writeDraft(sessionID, '');
    if (c.kind === 'mode' && c.target) switchMode(c.target as ConvMode);
    else if (c.kind === 'policy' && c.target) switchPolicy(c.target as PolicyMode);
    else if (c.kind === 'unpin') doUnpin();
    else if (c.kind === 'help') {
      modal.info({
        title: '斜杠命令',
        content: (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
            {SLASH_CMDS.map((x) => (
              <div key={x.key} style={{ fontSize: 12 }}>
                <b className="mono">{x.key}</b> — {x.label}：{x.desc}
              </div>
            ))}
          </div>
        ),
      });
    }
  };

  // 提交后清空（成功才清）；失败时文本与附件都保留重试。
  const send = (fn?: (t: string, fids: string[]) => Promise<boolean> | boolean | void) => {
    const text = value.trim();
    if (!text || !fn) return;
    const fids = pendingFiles.map((f) => f.file_id);
    setValue('');
    writeDraft(sessionID, ''); // 发送即消费草稿（失败回退保留文本时下面重写）
    void Promise.resolve(fn(text, fids)).then((ok) => {
      if (ok === false) {
        setValue(text);
        writeDraft(sessionID, text);
        return;
      }
      setPendingFiles([]);
      pushHistory(sessionID, text); // 成功才入史（失败文本仍留在输入台，不算「发出过」）
      histRef.current = readHistory(sessionID);
      setHistIdx(-1);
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

  // 拖拽/粘贴上传（批次628）：多文件逐个走 pickOne（与点选上传同一校验/芯片路径）。
  const uploadFiles = (files: File[]) => {
    for (const f of files) void pickOne(f);
  };
  const onDragOver = (e: DragEvent) => {
    if (Array.from(e.dataTransfer?.types ?? []).includes('Files')) {
      e.preventDefault();
      setDragOver(true);
    }
  };
  const onDragLeave = (e: DragEvent) => {
    if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragOver(false);
  };
  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setDragOver(false);
    uploadFiles(Array.from(e.dataTransfer?.files ?? []));
  };
  const onPaste = (e: ClipboardEvent) => {
    const files = Array.from(e.clipboardData?.files ?? []);
    if (files.length > 0) {
      e.preventDefault();
      uploadFiles(files);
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
    // 服务端「未设模式」回的是**空串**（非 null/undefined）⇒ 兜底必须用 || 而不是 ??
    // （?? 不兜空串 ⇒ 切到 auto 时判不出「已是 auto」，多打一次 API；提示里模式名也会整段空掉）。
    if (!sessionID || m === (convMode || 'auto')) return;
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
    <div
      className={dragOver ? 'composer-dock composer-dock--dragover' : 'composer-dock'}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
      onPaste={onPaste}
    >
      <Sender
        placeholder={
          // 目标占位符只在系统真在等目标时出现（批次二百六十一显示契约）：终端态会话的
          // target_pending 是后续轮路由的潜伏位（后端保留），不是向用户的索取——问候/
          // 概念类直答轮报告已声明「不涉及主机」，再索主机自相矛盾（实弹 sess-1010-akyekwwv）。
          targetPending && !terminal
            ? '回复选项序号，或直接输入目标（主机名 / IP / 集群名）'
            : terminal
              ? '这台机器有新问题？直接输入，重新发起一轮诊断'
              : '随时补充信息（可附日志/配置文件），本轮结束后自动接着查'
        }
        value={value}
        onChange={onInputChange}
        onKeyDown={(e) => {
          // 候选面板键盘导航（批次623）：面板打开时 ↑/↓ 选择、Enter 确认、Esc 收起。
          // 必须在输入历史翻查之前处理——面板内导航语义优先（与批三百的让位规则一致）。
          const key = e.key;
          const stop = () => {
            e.preventDefault();
            e.stopPropagation();
          };
          const guardSubmit = () => {
            suppressSubmit.current = true;
            window.setTimeout(() => {
              suppressSubmit.current = false;
            }, 200);
          };
          if (atOpen) {
            if (key === 'ArrowDown' || key === 'ArrowUp') {
              stop();
              setAtIdx((i) => (key === 'ArrowDown' ? Math.min(i + 1, atCandidates.length - 1) : Math.max(i - 1, 0)));
              return;
            }
            if (key === 'Enter') {
              stop();
              guardSubmit();
              void pickExpert(atCandidates[atCur].slug);
              return;
            }
            if (key === 'Escape') {
              stop();
              setAtSuppressed(true);
              return;
            }
          }
          if (slashOpen) {
            if (key === 'ArrowDown' || key === 'ArrowUp') {
              stop();
              setSlashIdx((i) => (key === 'ArrowDown' ? Math.min(i + 1, slashMatches.length - 1) : Math.max(i - 1, 0)));
              return;
            }
            if (key === 'Enter') {
              stop();
              guardSubmit();
              execSlash(slashMatches[slashCur]);
              return;
            }
            if (key === 'Escape') {
              stop();
              setSlashSuppressed(true);
              return;
            }
          }
          // 中断快捷键（批次六百三十九，ZCode escapeStop 对标）：运行中 + 输入为空 +
          // 无候选面板（@/斜杠上方分支已吃掉各自的 Esc）⇒ Esc=停止当前编排。
          // 空输入守卫：有字时 Esc 的常见意图是「收起/放弃面板」而非停轮——误停代价
          // 是把在途轮打成 cancelled 终态，宁窄勿吞。翻查态同样不触发（让位给可能的
          // 退出翻查预期）。按钮 Popconfirm 保留——快捷键=熟练通道，按钮=谨慎通道。
          if (key === 'Escape') {
            if (running && !value.trim() && histIdx === -1 && onStop) {
              stop();
              onStop();
            }
            return; // 面板关闭态的 Esc 不发送不停止，其余交给浏览器默认（如失焦）
          }
          // 输入历史 ↑/↓ 翻查（批三百）：候选弹层打开时让位；非空输入不启动翻查。
          if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
          if (slashOpen || atOpen) return;
          const hist = histRef.current;
          if (hist.length === 0) return;
          if (histIdx === -1) {
            if (e.key !== 'ArrowUp' || value !== '') return;
            e.preventDefault();
            setHistIdx(hist.length - 1);
            setFromHistory(hist[hist.length - 1]);
            return;
          }
          e.preventDefault();
          if (e.key === 'ArrowUp') {
            const ni = Math.max(0, histIdx - 1);
            setHistIdx(ni);
            setFromHistory(hist[ni]);
          } else {
            const ni = histIdx + 1;
            if (ni >= hist.length) {
              setHistIdx(-1);
              setFromHistory('');
            } else {
              setHistIdx(ni);
              setFromHistory(hist[ni]);
            }
          }
        }}
        onSubmit={(_text) => {
          // 「Enter 选择候选」会与 Sender 的发送同帧竞态：选择分支已 guard，这里吃掉
          // 同一帧的提交，避免把 "@专家" 或 "/命令" 当成普通消息发出去。
          if (suppressSubmit.current) {
            suppressSubmit.current = false;
            return;
          }
          const exact = SLASH_CMDS.find((c) => c.key === value.trim());
          if (exact) {
            execSlash(exact);
            return;
          }
          send(onSubmit);
        }}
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
          <>
            {pendingFiles.length > 0 && (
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
            )}
            {atOpen && (
              <div
                role="listbox"
                aria-label="钉扎专家候选"
                aria-activedescendant={atOpen ? `composer-at-opt-${atCur}` : undefined}
                style={{ padding: '4px 6px', display: 'flex', flexDirection: 'column', gap: 2 }}
              >
                {atCandidates.map((e, i) => (
                  <div
                    key={e.slug}
                    id={`composer-at-opt-${i}`}
                    role="option"
                    aria-selected={i === atCur}
                    onMouseDown={(ev) => ev.preventDefault()}
                    onClick={() => void pickExpert(e.slug)}
                    style={{
                      display: 'flex', alignItems: 'center', gap: 8, padding: '3px 8px', borderRadius: 6, cursor: 'pointer', fontSize: 12,
                      background: i === atCur ? 'rgba(22,119,255,0.10)' : undefined,
                    }}
                  >
                    <Tag className="mono" color="geekblue" style={{ marginInlineEnd: 0 }}>{e.slug}</Tag>
                    <span>{e.name}</span>
                    {e.pack && e.pack !== '_shared' && (
                      <Typography.Text type="secondary" style={{ fontSize: 11 }}>{e.pack}</Typography.Text>
                    )}
                  </div>
                ))}
              </div>
            )}
            {slashOpen && (
              <div
                role="listbox"
                aria-label="斜杠命令"
                aria-activedescendant={slashOpen ? `composer-slash-opt-${slashCur}` : undefined}
                style={{ padding: '4px 6px', display: 'flex', flexDirection: 'column', gap: 2 }}
              >
                {slashMatches.map((c, i) => (
                  <div
                    key={c.key}
                    id={`composer-slash-opt-${i}`}
                    role="option"
                    aria-selected={i === slashCur}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => execSlash(c)}
                    style={{
                      display: 'flex', alignItems: 'center', gap: 8, padding: '3px 8px', borderRadius: 6,
                      cursor: 'pointer', fontSize: 12,
                      background: i === slashCur ? 'rgba(22,119,255,0.10)' : undefined,
                    }}
                  >
                    <Tag className="mono" style={{ marginInlineEnd: 0 }} color={c.kind === 'mode' ? 'blue' : c.kind === 'policy' ? 'purple' : 'default'}>
                      {c.key}
                    </Tag>
                    <span>{c.label}</span>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>{c.desc}</Typography.Text>
                  </div>
                ))}
              </div>
            )}
          </>
        }
        footer={
          /* octop 动作行三段式（chatInputCore.partial.less:109-234）：左=圆形图标钮，
             中=当前档位文字（modeHint），右=计数/停止/接管。上方分隔线用品牌微光色。 */
          <div className="composer-actions">
            <div className="composer-actions-left">
              <ModePicker
                icon={<BranchesOutlined />}
                label="对话模式"
                value={convMode || 'auto'}
                options={CONV_MODE_OPTIONS}
                onChange={(v) => switchMode(v as ConvMode)}
                disabled={switching}
              />
              <ModePicker
                icon={<SafetyCertificateOutlined />}
                label="执行策略"
                value={policyMode || 'confirm'}
                options={POLICY_MODE_OPTIONS}
                onChange={(v) => switchPolicy(v as PolicyMode)}
                disabled={policySwitching}
              />
              {/* 思考档位/模型档案（批次623 从会话头下移）：与模式/策略同属「下一轮
                  生效」的会话级旋钮，放同一行才不会在顶栏与输入台各占一套按钮位。 */}
              {session && <SessionTuners session={session} compact />}
              <span className="composer-mode-hint">
                {CONV_MODE_OPTIONS.find((o) => o.value === (convMode || 'auto'))?.label}
                {' · '}
                {policyModePlain(policyMode)?.label ?? policyMode}
              </span>
            </div>
            <div className="composer-actions-right">
              {/* 上下文窗口环（octop ContextWindowRing）：回答「还剩多少」；头部堆叠条
                  回答「被什么吃了」⇒ 两个面各答一问，数据同源。 */}
              <ContextWindowRing />
              {/* 字数提示（批三百）：非空即显，长文临界不靠估 */}
              {value.length > 0 && (
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  {value.length} 字
                </Typography.Text>
              )}
              {running && (
                <>
                  <Popconfirm
                    title="停止当前编排？"
                    description="进行中的编排将被中断并落 cancelled 终态"
                    okText="停止"
                    cancelText="继续跑"
                    onConfirm={() => onStop?.()}
                  >
                    {/* Esc 中断快捷键（批次六百三十九）的发现面：tooltip 注明守卫面——
                        输入为空时按 Esc 即停，输入非空不触发（误停守卫写进提示）。 */}
                    <Tooltip title="Esc 也可中断（输入为空时）——中止在途轮并落 cancelled 终态">
                      <Button size="small" danger icon={<PauseCircleOutlined />}>
                        停止
                      </Button>
                    </Tooltip>
                    <Button size="small" danger icon={<PauseCircleOutlined />}>
                      停止
                    </Button>
                  </Popconfirm>
                  <Tooltip title={value.trim() ? '中断当前编排，立即以这条消息开新一轮（已完成环节的摘要会带入下一轮）' : '先输入内容，再接管并重启（用这条输入开新一轮）'}>
                    <Button size="small" type="primary" ghost disabled={!value.trim()} onClick={takeoverSend}>
                      接管并重启
                    </Button>
                  </Tooltip>
                </>
              )}
            </div>
          </div>
        }
      />
      {dragOver && <div className="composer-drop-mask">松开上传文件</div>}
    </div>
  );
}
