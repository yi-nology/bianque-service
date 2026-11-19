// 定时化建议卡（FR-11，批616 改形）：巡检成功后引擎在时间线里问「要不要变成定时任务」。
// 创建 → show(draft) + 深链进定时任务新建页（AutomationEditView 消费预填）——
// AutomationFormDrawer 已退役，草稿只有编辑页一个消费面；忽略 → 本地记忆不再显示。
import { Button, Card, Space, Tag, Typography } from 'antd';
import { ClockCircleOutlined } from '@ant-design/icons';
import { useState } from 'react';
import type { AutomationSuggestDraft } from '../../types/domain';
import { useAutomationDraftStore } from '../../store/automationDraftStore';
import { switchWorkflowTab } from '../workflows/workflowTab';
import { lsGetJSON, lsSetJSON } from '../../utils/localStorage';
import { entryPlain } from '../../utils/vocab';

const DISMISS_KEY = 'bianque_auto_suggest_dismissed';

function dismissedSessions(): Set<string> {
  const arr = lsGetJSON(DISMISS_KEY);
  if (!Array.isArray(arr)) return new Set();
  return new Set(arr.filter((x): x is string => typeof x === 'string'));
}

export function dismissSuggestion(sessionId: string) {
  const set = dismissedSessions();
  set.add(sessionId);
  lsSetJSON(DISMISS_KEY, [...set]);
}

export function AutomationSuggestCard({
  draft,
  sessionId,
}: {
  draft: AutomationSuggestDraft;
  sessionId: string;
}) {
  const show = useAutomationDraftStore((s) => s.show);
  const [hidden, setHidden] = useState(dismissedSessions().has(sessionId));
  if (hidden) return null;
  return (
    <Card
      size="small"
      style={{ borderColor: 'var(--brand, #722ed1)', borderStyle: 'dashed' }}
      title={
        <Space size={6}>
          <ClockCircleOutlined style={{ color: 'var(--brand, #722ed1)' }} />
          <span style={{ fontSize: 13 }}>要不要把这个巡检变成定时任务？</span>
        </Space>
      }
    >
      <Space direction="vertical" size={4} style={{ width: '100%' }}>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          已按本次巡检预填好规则（每天 09:00，可改）：
        </Typography.Text>
        <Space size={6} wrap>
          <Tag color="blue">{draft.cron_hint}</Tag>
          <Tag>{entryPlain(draft.entry)}</Tag>
          <Tag>@ {draft.host || 'localhost'}</Tag>
        </Space>
        <Space style={{ marginTop: 4 }}>
          <Button
            type="primary"
            size="small"
            onClick={() => {
              setHidden(true);
              show(draft);
              // 深链进定时任务新建页（批616）：草稿由 AutomationEditView 消费预填
              switchWorkflowTab('schedules');
            }}
          >
            创建定时任务
          </Button>
          <Button
            size="small"
            onClick={() => {
              dismissSuggestion(sessionId);
              setHidden(true);
            }}
          >
            忽略
          </Button>
        </Space>
      </Space>
    </Card>
  );
}
