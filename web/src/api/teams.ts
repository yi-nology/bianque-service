// 团队域端点（批次九十四，G2b；admin 管理面 + mine 供资源过滤）。
// 类型单源：IDL 生成件（types/api，idl/team.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  ChangeTeamMemberRoleReq,
  ChangeTeamMemberRoleView,
  CreateTeamReq,
  MyTeamsView,
  TeamList,
  TeamMemberReq,
  TeamSlugReq,
  TeamView,
  TransferOwnershipReq,
  UpdateTeamReq,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  CreateTeamReq,
  MyTeamsView,
  TeamList,
  TeamMemberReq,
  TeamSlugReq,
  TeamView,
  TransferOwnershipReq,
  UpdateTeamReq,
};

export function listTeams(): Promise<TeamList> {
  return get(`${BASE}/teams`);
}

// getTeam 单团队详情（批次一百一十四：登录成员可查本队——owner 自治视图数据源）。
export function getTeam(slug: string): Promise<TeamView> {
  return get(`${BASE}/teams/${encodeURIComponent(slug)}`);
}

export function createTeam(slug: string, name: string): Promise<TeamView> {
  const body: CreateTeamReq = { slug, name };
  return post(`${BASE}/teams`, body);
}

// 成员角色变更（批次二百四十五角色细化：admin=团队管理员可管本队成员；owner 行拒改）
export function setTeamMemberRole(slug: string, username: string, role: 'admin' | 'member'): Promise<ChangeTeamMemberRoleView> {
  return post(`${BASE}/teams/${slug}/members/${encodeURIComponent(username)}/role`, { slug, username, role } satisfies Partial<ChangeTeamMemberRoleReq>);
}

export function updateTeam(slug: string, name: string, instruction?: string): Promise<TeamView> {
  // instruction 传参即变更（空串=清除；undefined=不动）——批次二百四十三团队人设
  const body: UpdateTeamReq = { slug, name, ...(instruction !== undefined ? { instruction } : {}) };
  return post(`${BASE}/teams/${slug}/update`, body);
}

export function deleteTeam(slug: string): Promise<void> {
  const body: TeamSlugReq = { slug };
  return post(`${BASE}/teams/${slug}/delete`, body);
}

export function addTeamMember(slug: string, username: string, role: 'member' | 'admin' = 'member'): Promise<TeamView> {
  // role 入队即定档（批次二百四十九）：admin=团队管理员（提拔守卫 owner 档）
  const body: TeamMemberReq = { slug, username, role };
  return post(`${BASE}/teams/${slug}/members`, body);
}

export function removeTeamMember(slug: string, username: string): Promise<void> {
  const body: TeamMemberReq = { slug, username };
  return post(`${BASE}/teams/${slug}/members/remove`, body);
}

export function myTeams(): Promise<MyTeamsView> {
  return get(`${BASE}/teams/mine`);
}

// transferOwnership 所有权转让（批次一百一十九）：admin 或现任团队长；新主人须既有成员。
export function transferOwnership(slug: string, username: string): Promise<void> {
  const body: TransferOwnershipReq = { slug, username };
  return post(`${BASE}/teams/${encodeURIComponent(slug)}/transfer`, body);
}
