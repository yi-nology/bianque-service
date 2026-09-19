// 知识页（K2）：本地知识库检索（rag.Local TF-IDF，与 platform/knowledge-base agent 工具
// 同源；knowledge/cases/ 飞轮归档自动进索引）。KB 未配置时降级说明而非报错。
import { Alert, Card, Input, List, Tag, Typography } from 'antd';
import { SearchOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import { searchKnowledge, type KnowledgeSearchView } from '../../api/knowledge';
import { BianqueEmpty } from '../shared/BianqueEmpty';

export function KnowledgeView() {
  const [q, setQ] = useState('');
  const [data, setData] = useState<KnowledgeSearchView | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    // 首屏拉元信息（空 q=仅 enabled/total_docs），此后回车触发检索
    searchKnowledge('')
      .then((r) => alive && setData(r))
      .catch((e) => alive && setError(e instanceof Error ? e.message : '知识库加载失败'));
    return () => {
      alive = false;
    };
  }, []);

  const runSearch = async (query: string) => {
    setError(null);
    try {
      const r = await searchKnowledge(query);
      setData(r);
    } catch (e) {
      setError(e instanceof Error ? e.message : '检索失败');
    }
  };

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: 16 }}>
      <Card size="small">
        <Input.Search
          size="large"
          placeholder="检索运维知识、历史案例处理经验…（回车检索）"
          enterButton
          prefix={<SearchOutlined />}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onSearch={(v) => void runSearch(v)}
        />
        <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
          {data?.enabled
            ? `本地知识库 ${data.total_docs} 篇（TF-IDF 检索；会话成功后自动归档进索引）`
            : '知识库未配置（etc knowledge.dir）'}
        </Typography.Text>
      </Card>

      {error && (
        <Alert type="error" showIcon style={{ marginTop: 12 }} message="检索失败" description={error} />
      )}
      {data && !data.enabled && (
        <Alert
          type="info"
          showIcon
          style={{ marginTop: 12 }}
          message="知识库未启用"
          description="配置 etc/config-*.yaml 的 knowledge.dir 后重启即启用；会话成功后自动归档为知识案例。"
        />
      )}

      <Card size="small" title={q ? `「${q}」命中 ${data?.hits.length ?? 0} 条` : '输入检索词开始'} style={{ marginTop: 12 }}>
        {!q && !error ? (
          <div style={{ display: 'grid', placeItems: 'center', padding: 24 }}>
            <BianqueEmpty />
          </div>
        ) : (data?.hits.length ?? 0) === 0 ? (
          <Typography.Text type="secondary">无命中——换个说法或检查知识库内容。</Typography.Text>
        ) : (
          <List
            dataSource={data?.hits ?? []}
            renderItem={(h) => (
              <List.Item>
                <div style={{ width: '100%' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                    <Typography.Text strong className="mono" style={{ fontSize: 13 }}>
                      {h.doc}
                    </Typography.Text>
                    <Tag style={{ marginLeft: 'auto' }}>{h.score.toFixed(3)}</Tag>
                  </div>
                  <Typography.Paragraph type="secondary" style={{ marginTop: 4, marginBottom: 0, fontSize: 12 }}>
                    {h.snippet}
                  </Typography.Paragraph>
                </div>
              </List.Item>
            )}
          />
        )}
      </Card>
    </div>
  );
}
