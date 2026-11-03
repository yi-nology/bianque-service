// 治理表单三态控件配件（批次四百七十一）。
//
// 表单值三态（与 wire UpdateGovernanceSettingsReq 的 optional 对齐）：
//   null/undefined = 跟随文件基座 ⇒ 保存时省略键（后端回落基座）
//   显式值        = 覆盖（含 0/false/'' 各自的业务语义）
//
// 控件语义（统一认知，逐字段 extra 写明）：
//   数值 InputNumber：清空=跟随基座；输入 0=显式 0（如关闭墙钟）
//   布尔 Select：清空=跟随基座；开启/关闭=显式值
//   文本 Input：留空（''）=显式空=关闭（推送/检索的空是业务值）；↺=回落基座
import { Form, Typography } from 'antd';

// TriExtra 文本态字段的 extra：注解 +（覆盖态时）「↺ 回落文件基座」链接。
// 值经 Form.useWatch 跟随 form store（null/undefined=跟随基座态，链接隐藏）。
export function TriExtra({ name, note }: { name: string; note: string }) {
  const form = Form.useFormInstance();
  const val = Form.useWatch(name, form) as unknown;
  return (
    <span style={{ fontSize: 12 }}>
      {note}
      {val !== null && val !== undefined && (
        <>
          {' '}
          <Typography.Link
            style={{ fontSize: 12 }}
            onClick={() => form.setFieldValue(name, null)}
          >
            ↺ 回落文件基座
          </Typography.Link>
        </>
      )}
    </span>
  );
}

// baseHint 数值/布尔控件的 placeholder：跟随基座态显示当前生效值。
// 「当前生效」= 基座 ⊕ 覆盖后的值（gov 视图）；未覆盖时它就是基座值。
export function baseHint(gov: object | null | undefined, key: string, label: string): string {
  const v = (gov as Record<string, unknown> | null | undefined)?.[key];
  return `跟随基座（${label}当前生效 ${v === undefined || v === null ? '—' : String(v)}）`;
}
