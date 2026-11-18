// 包用户配置分节（批598E）：schema 驱动表单（string→Input / bool→Switch /
// number→InputNumber / sensitive→Input.Password）+ 打码占位往返 + 整份替换保存。
//
// # 数据流
//
// 挂载/切包/保存成功后经 GET /plugins/:name/user-config 重拉（admin 清单视图的
// user_config_values 是上次 fetchAll 的快照——抽屉打开时要 fresh 值）；表单态是
// antd Form 本地 state，抽屉关闭即卸载丢弃（不回写 store）。
//
// # 打码占位往返（与服务端 fillRedactedPlaceholders 配合）
//
// sensitive 键的回显是 __redacted__ 占位（真实值不回显）。表单**不预填占位串**：
// 显示为空 + placeholder「已设置（不回显）」。组装 payload 时逐键 diff「显示初值 vs
// 当前值」：未改动的键提交 **wire 初值**（sensitive=占位原样回传 ⇒ 服务端回填现值；
// 其余键=现值原样带回），改动的键提交字符串化后的表单值。
//
// # 为什么 payload 覆盖全部 schema 键（不是只发改动键）
//
// 服务端 Set=**整份替换**（userconfig.go「Set 语义定案」）：缺席的可选键会被删掉、
// 缺席的 required 键 400 拒。只发改动键会把未改动的配置静默抹掉。故保存时所有键
// 都要带上——「不回传」只发生在键从未设置（wire 缺席）且用户未改动时（键缺席=
// 保持未设置）。
//
// # 清值语义（与后端同判据）
//
// required 键清空/缺失=提交前前端拦截（message，不发请求）；optional 键清空=键
// 缺席进 payload（整份替换语义下=显式清值/删除，服务端 validate 放行）。
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, App as AntApp, Button, Form, Input, InputNumber, Spin, Switch, Typography } from 'antd';
import { errMsg } from '../../api/client';
import { getPluginUserConfig } from '../../api/plugins';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { PluginUserConfigOptionView, PluginUserConfigView } from '../../types/api';

// 表单字段值形态（Input=string / InputNumber=number|null / Switch=boolean）。
type FieldValue = string | number | boolean | null | undefined;
type FieldValues = Record<string, FieldValue>;

// 显示初值：sensitive 打码值不进表单（空显示）；bool/number 从字符串化 wire 值还原。
function initialFieldValues(schema: PluginUserConfigOptionView[], values: Record<string, string>): FieldValues {
  const out: FieldValues = {};
  for (const o of schema) {
    const wire = values[o.key];
    if (o.sensitive) {
      out[o.key] = '';
      continue;
    }
    if (o.type === 'bool') {
      out[o.key] = wire === 'true';
      continue;
    }
    if (o.type === 'number') {
      out[o.key] = wire !== undefined && wire !== '' ? Number(wire) : null;
      continue;
    }
    out[o.key] = wire ?? '';
  }
  return out;
}

// 逐键 diff（显示初值 vs 当前值）：bool 严格比较；number 的 null/undefined 归一为
// 「空」；string 直比（sensitive 未触碰时保持空串=未改动）。
function fieldChanged(type: string, initial: FieldValue, current: FieldValue): boolean {
  if (type === 'bool') return initial !== current;
  const a = initial === undefined ? null : initial;
  const b = current === undefined ? null : current;
  return a !== b;
}

// 组装提交 payload（整份替换语义，规则见文件头）：返回 payload 与 required 缺失清单
// （缺失=键不在 payload 或空串——与后端 validateUserConfigValues 同判据）。
export function assembleUserConfigPayload(
  schema: PluginUserConfigOptionView[],
  initial: FieldValues,
  current: FieldValues,
  wireValues: Record<string, string>,
): { payload: Record<string, string>; missingRequired: PluginUserConfigOptionView[] } {
  const payload: Record<string, string> = {};
  for (const o of schema) {
    if (!fieldChanged(o.type, initial[o.key], current[o.key])) {
      // 未改动：wire 初值原样带回（sensitive=__redacted__ 占位 → 服务端回填现值）；
      // wire 缺席（从未设置）⇒ 键不入 payload（保持未设置）。
      const wire = wireValues[o.key];
      if (wire !== undefined) payload[o.key] = wire;
      continue;
    }
    const cur = current[o.key];
    let s: string;
    if (o.type === 'bool') s = cur === true ? 'true' : 'false';
    else if (o.type === 'number') s = cur === null || cur === undefined || cur === '' ? '' : String(cur);
    else s = typeof cur === 'string' ? cur : '';
    if (s !== '') payload[o.key] = s;
    // 空串不进 payload：optional=键缺席（显式清值）；required 落入下方拦截判据。
  }
  const missingRequired = schema.filter((o) => {
    if (!o.required) return false;
    const v = payload[o.key];
    return v === undefined || v === '';
  });
  return { payload, missingRequired };
}

// 外层：拉取态（loading/error/重拉）。key={seq} 让内层表单在每次重拉后以新初值重挂
//（Form initialValues 只在挂载时生效——靠 key 重挂而不是 setFieldsValue 补写）。
export function PluginUserConfigSection({ name }: { name: string }) {
  const [data, setData] = useState<PluginUserConfigView | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [seq, setSeq] = useState(0);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const v = await getPluginUserConfig(name);
      setData(v);
      setSeq((n) => n + 1);
    } catch (e) {
      setError(errMsg(e, '读包用户配置失败'));
    } finally {
      setLoading(false);
    }
  }, [name]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <div>
      <Typography.Text strong style={{ display: 'block', marginBottom: 4 }}>
        配置
      </Typography.Text>
      {error ? (
        <Alert type="error" showIcon message={`读包用户配置失败：${error}`} />
      ) : loading || !data ? (
        <Spin size="small" />
      ) : data.schema.length === 0 ? (
        <Typography.Text type="secondary">该包未声明可配置项</Typography.Text>
      ) : (
        <PluginUserConfigForm key={seq} name={name} data={data} onSaved={() => void load()} />
      )}
    </div>
  );
}

// 内层：表单态（local，重挂即弃）。保存走 store.saveUserConfig（kind=config，
// 成功后 store 内部 refetchAll 刷新打码回显与 config_incomplete 徽标）。
function PluginUserConfigForm({
  name,
  data,
  onSaved,
}: {
  name: string;
  data: PluginUserConfigView;
  onSaved: () => void;
}) {
  const { message } = AntApp.useApp();
  const [form] = Form.useForm();
  const saveUserConfig = usePluginManagementStore((s) => s.saveUserConfig);
  const [saving, setSaving] = useState(false);
  const initial = useMemo(() => initialFieldValues(data.schema, data.values), [data]);

  const handleSave = async () => {
    const current = form.getFieldsValue() as FieldValues;
    const { payload, missingRequired } = assembleUserConfigPayload(data.schema, initial, current, data.values);
    // required 清空/缺失：前端拦截提示（与后端同判据），不发请求。
    if (missingRequired.length > 0) {
      message.error(`必填配置项未填写：${missingRequired.map((o) => o.label).join('、')}`);
      return;
    }
    if (Object.keys(payload).length === 0) {
      message.info('配置未改动');
      return;
    }
    setSaving(true);
    try {
      const r = await saveUserConfig(name, payload);
      if (r.ok) {
        message.success('已保存配置');
        onSaved();
      } else {
        message.error(r.error ?? '配置保存失败');
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <Form form={form} layout="vertical" initialValues={initial}>
      {data.schema.map((o) => {
        const wire = data.values[o.key];
        const defHint = o.default ? `缺省 ${o.default}` : undefined;
        return (
          <Form.Item key={o.key} name={o.key} label={o.label} required={o.required} style={{ marginBottom: 12 }}>
            {o.sensitive ? (
              <Input.Password placeholder={wire !== undefined ? '已设置（不回显）' : defHint} autoComplete="new-password" />
            ) : o.type === 'bool' ? (
              <Switch />
            ) : o.type === 'number' ? (
              <InputNumber style={{ width: '100%' }} placeholder={defHint} />
            ) : (
              <Input placeholder={defHint} autoComplete="off" />
            )}
          </Form.Item>
        );
      })}
      <Typography.Paragraph type="secondary" style={{ marginBottom: 8, fontSize: 12 }}>
        已设置的敏感项留空即保持原值；保存为整份替换。
      </Typography.Paragraph>
      <Button type="primary" size="small" loading={saving} onClick={() => void handleSave()}>
        保存
      </Button>
    </Form>
  );
}
