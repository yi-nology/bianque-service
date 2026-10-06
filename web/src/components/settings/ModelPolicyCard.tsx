// 模型策略卡（批次八十七，admin）：角色→允许档案集编选——换装守门的允许集
// （UpdateLLM 入口对集外分配 400）。空选=该角色不限；保存前不校验档案存在性
//（后端校验，幽灵名 400 带指引）。
import { App as AntApp, Button, Card, Select, Space, Spin, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { getModelPolicies, updateModelPolicies, type ModelPolicySetView } from '../../api/usage';
import { getLLMSettings } from '../../api/settings';
import { errMsg } from '../../api/client';

const ROLE_ROWS: { key: keyof ModelPolicySetView; label: string }[] = [
  { key: 'fast', label: '快速模型（切片）' },
  { key: 'deep', label: '深度思考' },
  { key: 'judge', label: '裁决' },
];

export function ModelPolicyCard() {
  const { message } = AntApp.useApp();
  const [profiles, setProfiles] = useState<string[]>([]);
  const [policy, setPolicy] = useState<ModelPolicySetView>({ fast: [], deep: [], judge: [] });
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setLoading(true);
    void Promise.all([getLLMSettings(), getModelPolicies()])
      .then(([llm, pol]) => {
        setProfiles(llm.profiles.map((p) => p.name));
        setPolicy(pol.policies);
      })
      .catch((e) => message.error(errMsg(e, '模型策略加载失败')))
      .finally(() => setLoading(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const save = () => {
    setSaving(true);
    void updateModelPolicies(policy)
      .then(() => message.success('模型策略已保存（下一次换装即守门）'))
      .catch((e) => message.error(errMsg(e, '保存失败')))
      .finally(() => setSaving(false));
  };

  return (
    <Card
      size="small"
      title="模型策略（换装守门）"
      extra={
        <Button type="primary" loading={saving} onClick={save}>
          保存策略
        </Button>
      }
    >
      <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 10 }}>
        限定各角色可分配的档案集：换装时集外分配将被拒绝（留空=该角色不限）。策略对设置页保存同样生效。
      </Typography.Text>
      <Spin spinning={loading}>
        <Space direction="vertical" size={10} style={{ width: '100%' }}>
          {ROLE_ROWS.map(({ key, label }) => (
            <Space key={key} style={{ display: 'flex', alignItems: 'center' }}>
              <Typography.Text style={{ width: 140, fontSize: 13 }}>{label}</Typography.Text>
              <Select
                mode="multiple"
                allowClear
                placeholder="不限（可分配任意档案）"
                style={{ minWidth: 320 }}
                value={policy[key]}
                onChange={(v) => setPolicy((prev) => ({ ...prev, [key]: v }))}
                options={profiles.map((p) => ({ value: p, label: p }))}
              />
            </Space>
          ))}
        </Space>
      </Spin>
    </Card>
  );
}
