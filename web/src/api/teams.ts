// 团队域端点（批次九十四，G2b；admin 管理面 + mine 供资源过滤）。
import { BASE, get, post } from './client';

export interface TeamView {
  slug: string;
  name: string;
  created_by: string;
  created_at: string;
  members: string[];
  owners?: string[]; // 团队长（批次一百一十四：owner 角色行 ∪ 建团者）
}

export function listTeams(): Promise<{ items: TeamView[] }> {
  return get(`${BASE}/teams`);
}

// getTeam 单团队详情（批次一百一十四：登录成员可查本队——owner 自治视图数据源）。
export function getTeam(slug: string): Promise<TeamView> {
  return get(`${BASE}/teams/${encodeURIComponent(slug)}`);
}

export function createTeam(slug: string, name: string): Promise<TeamView> {
  return post(`${BASE}/teams`, { slug, name });
}

export function updateTeam(slug: string, name: string): Promise<TeamView> {
  return post(`${BASE}/teams/${slug}/update`, { slug, name });
}

export function deleteTeam(slug: string): Promise<void> {
  return post(`${BASE}/teams/${slug}/delete`, { slug });
}

export function addTeamMember(slug: string, username: string): Promise<TeamView> {
  return post(`${BASE}/teams/${slug}/members`, { slug, username });
}

export function removeTeamMember(slug: string, username: string): Promise<void> {
  return post(`${BASE}/teams/${slug}/members/remove`, { slug, username });
}

export function myTeams(): Promise<{ slugs: string[] }> {
  return get(`${BASE}/teams/mine`);
}

// transferOwnership 所有权转让（批次一百一十九）：admin 或现任团队长；新主人须既有成员。
export function transferOwnership(slug: string, username: string): Promise<void> {
  return post(`${BASE}/teams/${encodeURIComponent(slug)}/transfer`, { slug, username });
}
