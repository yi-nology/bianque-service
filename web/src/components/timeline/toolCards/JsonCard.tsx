// JsonCard 工具结果结构化视图（批次六百四十，ZCode toolResultDisplay 精神对标）：
// 扁鹊 MCP 工具出参多为 JSON——此前一律原文视口，运维在 JSON 墙里找字段是「不够易用」
// 的最大单点。分派：对象=键值卡（短值内联、长值/嵌套折叠成 JSON 块）；对象数组=迷你表
// （表头=首行键，≤10 行直出、更多先收后展）；其它形状/解析失败 ⇒ null（通用原文视口
// 兜底，不吞输出）。
import { useState } from 'react';
import { Button, Typography } from 'antd';
import { DownOutlined } from '@ant-design/icons';
import { isArrayOfRecords, isRecord, JSON_CARD_MAX_CHARS } from '../../../utils/toolResultDisplay';
import { PRE_STYLE } from './parts';

// 迷你表行数上限（首批直出 10 行，更多先收后展——观测流是流式阅读面，常驻全表会把
// 执行过程折叠区撑成长卷。
const TABLE_ROWS_CAP = 10;
// 键值卡：嵌套/长值折叠阈值。
const INLINE_VALUE_CAP = 140;

function fmtValue(v: unknown): string {
  if (v === null || v === undefined) return '—';
  if (typeof v === 'string') return v;
  return JSON.stringify(v);
}

export function JsonCard({ text }: { text: string }) {
  const parsed: unknown = safeParse(text);
  if (parsed === null || (typeof parsed !== 'object')) return null;
  if (isRecord(parsed)) return <RecordCard record={parsed} />;
  if (isArrayOfRecords(parsed)) return <RecordsTable rows={parsed} />;
  // 纯标量数组 / 混型数组：列表行
  if (Array.isArray(parsed)) return <ScalarList items={parsed} />;
  return null;
}

function safeParse(text: string): unknown {
  if (!text) return null;
  if (text.length > JSON_CARD_MAX_CHARS) return null;
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

// RecordCard 对象键值卡：key 等宽字体，短值内联；长字符串（>INLINE_VALUE_CAP）与
// 嵌套对象/数组折叠为 JSON 块（展开/收起，JSON.stringify(pretty)）。键序保持原序。
function RecordCard({ record }: { record: Record<string, unknown> }) {
  const keys = Object.keys(record);
  if (keys.length === 0) return null;
  return (
    <div className="json-card">
      {keys.map((k) => {
        const v = record[k];
        const inline = (typeof v === 'string' && v.length <= INLINE_VALUE_CAP) || typeof v === 'number' || typeof v === 'boolean';
        return (
          <div key={k} style={{ display: 'flex', gap: 8, alignItems: 'baseline', padding: '1px 0' }}>
            <Typography.Text className="mono" style={{ fontSize: 11, color: 'var(--fn-color-brand)', flexShrink: 0 }}>
              {k}
            </Typography.Text>
            {inline ? (
              <Typography.Text className="mono" style={{ fontSize: 11, whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}>
                {fmtValue(v)}
              </Typography.Text>
            ) : (
              <JsonFoldBlock value={v} />
            )}
          </div>
        );
      })}
    </div>
  );
}

// RecordsTable 对象数组迷你表：表头=首行键并集（前 8 键），行 ≤10 直出，更多折叠；
// 单元格=fmtValue 截 60 字。混型成员（isArrayOfRecords 已滤）不进表。
function RecordsTable({ rows }: { rows: Record<string, unknown>[] }) {
  const [expanded, setExpanded] = useState(false);
  const keys = [...new Set(rows.slice(0, 20).flatMap((r) => Object.keys(r)))].slice(0, 8);
  const shown = expanded ? rows : rows.slice(0, TABLE_ROWS_CAP);
  return (
    <div className="json-card">
      <table style={{ borderCollapse: 'collapse', fontSize: 11, width: '100%' }}>
        <thead>
          <tr>
            {keys.map((k) => (
              <th key={k} className="mono" style={{ textAlign: 'left', padding: '2px 8px 2px 0', borderBottom: '1px solid var(--border)', color: 'var(--fn-color-brand)', fontWeight: 600 }}>
                {k}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {shown.map((r, i) => (
            <tr key={i}>
              {keys.map((k) => {
                const v = fmtValue(r[k]);
                return (
                  <td key={k} className="mono" style={{ padding: '2px 8px 2px 0', borderBottom: '1px solid var(--border)', color: 'var(--text-secondary)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis', maxWidth: 220 }}>
                    {v.length > 60 ? `${v.slice(0, 60)}…` : v}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
      {rows.length > TABLE_ROWS_CAP && (
        <Button type="link" size="small" style={{ padding: 0, height: 18, fontSize: 11 }} onClick={() => setExpanded((e) => !e)}>
          {expanded ? '收起' : `展开全部 ${rows.length} 行`}
        </Button>
      )}
    </div>
  );
}

// ScalarList 标量数组列表行。
function ScalarList({ items }: { items: unknown[] }) {
  return (
    <div className="json-card">
      {items.slice(0, 30).map((v, i) => (
        <div key={i} className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}>
          · {fmtValue(v)}
        </div>
        ))}
      {items.length > 30 && <Typography.Text type="secondary" style={{ fontSize: 11 }}>…共 {items.length} 项</Typography.Text>}
    </div>
  );
}

// JsonFoldBlock 长值/嵌套折叠块：折叠态一行摘要，展开态 pretty JSON pre。
function JsonFoldBlock({ value }: { value: unknown }) {
  const [open, setOpen] = useState(false);
  const text = JSON.stringify(value, null, 2);
  const flat = text.replace(/\s+/g, ' ');
  return (
    <div style={{ minWidth: 0, flex: 1 }}>
      {open ? (
        <>
          <pre className="mono" style={PRE_STYLE}>{text}</pre>
          <Button type="link" size="small" style={{ padding: 0, height: 18, fontSize: 11 }} onClick={() => setOpen(false)}>
            收起
          </Button>
        </>
      ) : (
        <Typography.Text className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', cursor: 'pointer' }} onClick={() => setOpen(true)}>
          {flat.length > 90 ? `${flat.slice(0, 90)}…` : flat}
          <span style={{ marginLeft: 6 }}>展开</span>
        </Typography.Text>
      )}
    </div>
  );
}
