// 导航图标单源（批次一百二十五）：SideNav 工作台组与 SettingsView 资产段菜单共用，
// 免两处字面量副本漂移。key=routes.ts 的 AssetView。
import {
  ApartmentOutlined,
  ApiOutlined,
  AppstoreOutlined,
  AuditOutlined,
  BlockOutlined,
  BookOutlined,
  ClusterOutlined,
  CloudServerOutlined,
  CommentOutlined,
  CustomerServiceOutlined,
  DatabaseOutlined,
  ExclamationCircleOutlined,
  ExperimentOutlined,
  FileProtectOutlined,
  FileSearchOutlined,
  GiftOutlined,
  GroupOutlined,
  KeyOutlined,
  MessageOutlined,
  SettingOutlined,
  SolutionOutlined,
  TeamOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import type { ReactNode } from 'react';

export const NAV_ICONS: Record<string, ReactNode> = {
  overview: <AppstoreOutlined />,
  sessions: <MessageOutlined />,
  // 审批项此前用 Filled（整枚实心圆）——侧栏九个图标里唯一的实心件，与其余
  // Outlined 线框图标并排时像素材库拼凑（批次五百零五视觉走查在案）；待审批
  // 数量已由 nav-item 上的 Badge 徽标承担强调职责，图标本身回归线框族。
  approvals: <ExclamationCircleOutlined />,
  workflows: <ApartmentOutlined />,
  knowledge: <BookOutlined />,
  experts: <TeamOutlined />,
  skills: <ThunderboltOutlined />,
  mcp: <ClusterOutlined />,
  plugins: <BlockOutlined />,
  memory: <DatabaseOutlined />,
  extapi: <CloudServerOutlined />,
  im: <CustomerServiceOutlined />,
  webhooks: <ApiOutlined />,
  tickets: <ApiOutlined />,
  credentials: <KeyOutlined />,
  accesslogs: <AuditOutlined />,
  auditlogs: <FileProtectOutlined />,
  users: <SolutionOutlined />,
  invites: <GiftOutlined />,
  teams: <GroupOutlined />,
  evals: <ExperimentOutlined />,
  // 反馈页（批次五百五十六 C）：NAV_ICONS 是非穷尽 Record ⇒ 漏补不报错，
  // 但设置段菜单项会**无图标**（其余资产段都有）⇒ 补齐。
  feedback: <CommentOutlined />,
  diagnostics: <FileSearchOutlined />,
  settings: <SettingOutlined />,
};
