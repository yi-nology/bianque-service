// 设置页统一骨架件（批次六百一十五）：卡片分组、字段标签、底部保存条。
//
// 病根（用户令「设置里面每一个页面都好好设计下，不那么粗制滥造」）：五个基础
// Tab 此前各写各的——外观/账户各一张裸 Card；治理三张卡各挂一个「保存并生效」
// 主按钮（三个按钮存的是同一份载荷）；模型页字段标签是裸 Typography.Text，
// 与 Form.Item 的标签体系混用；所有页面都没有「有无未保存修改」的反馈。
//
// 本文件只提供视觉/交互骨架（无取数、无业务判定）：
//   SettingsPane   —— 内容列容器（统一宽度与间距，替代各页手写 inline style）
//   SettingCard    —— 卡片 + 一句话说明（说明写「这组设置管什么」的事实短句）
//   FieldLabel     —— 非 Form.Item 控件的标签（与 Form.Item 标签视觉对齐）
//   SettingsSaveBar—— 粘性保存条（脏态提示 + 放弃修改 + 保存并生效）
// 保存条刻意不自己持「脏」状态：脏态由各页面按自己的载荷语义判定（治理=表单值，
// 模型=档案/角色/定价三元组），骨架只负责呈现。
import { Button, Card } from 'antd';
import { SaveOutlined } from '@ant-design/icons';
import type { ReactNode } from 'react';

// SettingsPane：设置内容列。默认 860px（表单类），宽页传 wide（如模型档案多列）。
export function SettingsPane({ children, wide = false }: { children: ReactNode; wide?: boolean }) {
  return <div className={wide ? 'settings-pane settings-pane--wide' : 'settings-pane'}>{children}</div>;
}

// SettingCard：统一的分组卡。desc 一句话说明该组管什么（无说明时不占位）。
export function SettingCard({ title, desc, extra, children }: {
  title: ReactNode;
  desc?: ReactNode;
  extra?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Card
      title={title}
      extra={extra}
      styles={{ body: { paddingTop: desc ? 12 : 20 } }}
    >
      {desc ? <div className="setting-card-desc">{desc}</div> : null}
      {children}
    </Card>
  );
}

// FieldLabel：裸控件的标签行（模型页档案块使用；Form.Item 自带 label，不用它）。
export function FieldLabel({ children, tip }: { children: ReactNode; tip?: ReactNode }) {
  return (
    <div className="setting-field-label">
      <span>{children}</span>
      {tip}
    </div>
  );
}

// SettingsSaveBar：粘性保存条。dirty=false 时保存/放弃均禁用（「没有改动可保存」
// 本身就是信息）；saving 时两个动作都锁住，避免并发提交两份载荷。
export function SettingsSaveBar({ dirty, saving, onSave, onReset, note }: {
  dirty: boolean;
  saving: boolean;
  onSave: () => void;
  onReset: () => void;
  note?: string;
}) {
  return (
    <div className="settings-save-bar" role="region" aria-label="保存设置">
      <span className="settings-save-info">
        <span className={dirty ? 'settings-save-state settings-save-state--dirty' : 'settings-save-state'}>
          {dirty ? '有未保存的修改' : '当前无改动'}
        </span>
        {note ? <span className="settings-save-note">{note}</span> : null}
      </span>
      <div className="settings-save-actions">
        <Button disabled={!dirty || saving} onClick={onReset}>
          放弃修改
        </Button>
        <Button type="primary" icon={<SaveOutlined />} loading={saving} disabled={!dirty} onClick={onSave}>
          保存并生效
        </Button>
      </div>
    </div>
  );
}