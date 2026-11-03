// 一句话创建资产抽屉（批次四百六十三）：一句自然语言 → 草稿（服务端不落盘）→
// 人工预览/改写 → 确认落盘并热生效。
//
// 形态与 RunbookDrawer 同款（生成草稿 → 可编辑预览 → 确认落盘），差别是原料来自
// **用户那句话**而不是一次已发生的会话；四类资产共用一个入口。
import { App as AntApp, Alert, Button, Drawer, Input, Radio, Space, Tag } from 'antd';
import { useEffect, useState } from 'react';
import { createExpert, createPack, nlAssetDraft, type AssetNlDraftView } from '../../api/assets';
import { createChain } from '../../api/chains';
import { createSkill } from '../../api/inventory';
import { errMsg } from '../../api/client';

const { TextArea } = Input;

type AssetType = 'skill' | 'expert' | 'pack' | 'chain';

const TYPE_OPTIONS: { value: AssetType; label: string }[] = [
  { value: 'skill', label: '技能' },
  { value: 'expert', label: '专家' },
  { value: 'pack', label: '领域包' },
  { value: 'chain', label: '工作流链' },
];

// 落包候选：内置包 + 平台级 _shared（服务端校验存在性，此处允许自由输入）。
const PACK_OPTIONS = [
  { value: 'os-basics', label: 'os-basics' },
  { value: '_shared', label: '_shared（平台级）' },
];

// dirOf 专家目录名：专家落在包下一级子目录，目录名取 slug 末段（slug 是全局标识，
// 目录名与它解耦——服务端按目录读 agent.yaml，slug 是文件内声明）。
function dirOf(slug: string): string {
  const i = slug.lastIndexOf('/');
  return i >= 0 ? slug.slice(i + 1) : slug;
}

export function OneShotDrawer({
  open,
  onClose,
  onCreated,
}: {
  open: boolean;
  onClose: () => void;
  onCreated?: (msg: string) => void;
}) {
  const { message } = AntApp.useApp();
  const [type, setType] = useState<AssetType>('skill');
  const [text, setText] = useState('');
  const [pack, setPack] = useState('os-basics');
  const [draft, setDraft] = useState<AssetNlDraftView | null>(null);
  const [generating, setGenerating] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (open) {
      setText('');
      setDraft(null);
    }
  }, [open]);

  // 生成草稿：服务端只产草稿（不落盘）⇒ 这里不会产生任何资产。
  const generate = () => {
    if (!text.trim()) {
      message.warning('先写一句要创建什么');
      return;
    }
    setGenerating(true);
    void nlAssetDraft({ text: text.trim(), type, pack: type === 'pack' || type === 'chain' ? '' : pack })
      .then((d) => {
        setDraft(d);
        if (d.ok) {
          message.success('草稿已生成，确认后落盘');
        } else {
          message.warning('草稿未过校验，请按问题清单调整描述后重试');
        }
      })
      .catch((e) => message.error(errMsg(e, '生成失败')))
      .finally(() => setGenerating(false));
  };

  // 确认落盘：按类型走各类型自己的创建接口（草稿内容可先改写再提交）。
  const commit = () => {
    if (!draft?.ok) return;
    setSubmitting(true);
    const d = draft;
    const p =
      type === 'skill'
        ? createSkill({ pack: pack || '_shared', name: d.name, description: '', content: d.content })
            .then((r) => `技能「${r.name}」已创建并热生效`)
        : type === 'expert'
          ? createExpert({
              pack: pack || '_shared',
              dir: dirOf(d.name),
              content: d.content,
              prompt: d.prompt,
            }).then((r) => `专家「${r.slug}」已创建并热生效`)
          : type === 'pack'
            ? createPack({ name: d.name, content: d.content }).then((r) => `领域包「${r.name}」已创建并热生效`)
            : createChain({
                slug: d.name,
                name: d.name,
                description: '',
                spec_yaml: d.spec_yaml,
                team_id: '',
              }).then((r) => `工作流「${r.chain?.name || r.chain?.slug || d.name}」已创建`);
    void p
      .then((msg) => {
        message.success(msg);
        onCreated?.(msg);
        onClose();
      })
      .catch((e) => message.error(errMsg(e, '创建失败')))
      .finally(() => setSubmitting(false));
  };

  // 各类型可编辑的字段：skill/pack=内容、expert=agent.yaml + prompt.md、chain=spec。
  const showContent = type === 'skill' || type === 'expert' || type === 'pack';
  const showPrompt = type === 'expert';
  const showSpec = type === 'chain';

  return (
    <Drawer
      title="一句话创建资产"
      width={860}
      open={open}
      onClose={onClose}
      destroyOnClose
      extra={
        <Space>
          <Button size="small" loading={generating} onClick={generate}>
            生成草稿
          </Button>
          <Button type="primary" size="small" loading={submitting} disabled={!draft?.ok} onClick={commit}>
            创建并生效
          </Button>
        </Space>
      }
    >
      <Space direction="vertical" style={{ width: '100%' }} size={10}>
        <Radio.Group
          value={type}
          onChange={(e) => {
            setType(e.target.value as AssetType);
            setDraft(null);
          }}
          optionType="button"
          buttonStyle="solid"
          options={TYPE_OPTIONS}
        />
        <TextArea
          rows={3}
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="一句话说清要造什么，例如：造个专家专门盯 Redis 集群的慢查询与内存碎片"
        />
        {(type === 'skill' || type === 'expert') && (
          <Space size={8} style={{ display: 'flex' }}>
            <span>归属领域包</span>
            <Radio.Group
              value={pack}
              onChange={(e) => setPack(e.target.value)}
              options={PACK_OPTIONS}
              optionType="button"
              size="small"
            />
          </Space>
        )}

        {draft && !draft.ok && (
          <Alert
            type="error"
            showIcon
            message={draft.message || '草稿未过校验'}
            description={
              <ul style={{ margin: 0, paddingLeft: 18 }}>
                {draft.issues.map((s, i) => (
                  <li key={i}>{s}</li>
                ))}
              </ul>
            }
          />
        )}

        {draft?.ok && (
          <>
            {showContent && (
              <>
                <Space size={6}>
                  <Tag color="blue">{type === 'skill' ? 'SKILL.md' : type === 'pack' ? 'pack.yaml' : 'agent.yaml'}</Tag>
                  <Tag>可改写后提交</Tag>
                </Space>
                <TextArea
                  rows={16}
                  style={{ fontFamily: 'monospace', fontSize: 12 }}
                  value={draft.content}
                  onChange={(e) => setDraft({ ...draft, content: e.target.value })}
                />
              </>
            )}
            {showPrompt && (
              <>
                <Space size={6}>
                  <Tag color="blue">prompt.md</Tag>
                </Space>
                <TextArea
                  rows={10}
                  style={{ fontFamily: 'monospace', fontSize: 12 }}
                  value={draft.prompt}
                  onChange={(e) => setDraft({ ...draft, prompt: e.target.value })}
                />
              </>
            )}
            {showSpec && (
              <>
                <Space size={6}>
                  <Tag color="blue">工作流 spec（v3 图模型）</Tag>
                </Space>
                <TextArea
                  rows={16}
                  style={{ fontFamily: 'monospace', fontSize: 12 }}
                  value={draft.spec_yaml}
                  onChange={(e) => setDraft({ ...draft, spec_yaml: e.target.value })}
                />
              </>
            )}
          </>
        )}

        <Space size={6} wrap>
          <Tag>草稿不落盘：确认后才创建</Tag>
          <Tag>保存后自动 reload 热生效</Tag>
          <Tag>新资产默认只读/未授权工具</Tag>
        </Space>
      </Space>
    </Drawer>
  );
}
