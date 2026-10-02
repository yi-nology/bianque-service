// 团队域端点（批次九十四，G2b；admin 管理面 + mine 供资源过滤）。
import { BASE, get, post } from './client';

export interface TeamView {
  slug: string;
  name: string;
  created_by: string;
  created_at: string;
  members: string[];
}

export function listTeams(): Promise<{ items: TeamView[] }> {
  return get(`${BASE}/teams`);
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
