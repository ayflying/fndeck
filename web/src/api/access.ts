import type { TokenItem, UserCandidateItem, WorkspaceItem, WorkspaceMemberItem } from '@/types/api';
import { requestApi } from './http';

export function listWorkspacesApi() {
  return requestApi<{ items: WorkspaceItem[] }>('/api/v1/workspaces');
}

export function createWorkspaceApi(slug: string, name: string) {
  return requestApi<{ workspace: WorkspaceItem }>('/api/v1/workspaces', {
    method: 'POST',
    body: { slug, name },
  });
}

export function searchUsersApi(q: string, limit = 10) {
  const params = new URLSearchParams({ q: q.trim(), limit: String(limit) });
  return requestApi<{ items: UserCandidateItem[] }>(`/api/v1/users/search?${params.toString()}`);
}

export function listWorkspaceMembersApi(ws: string) {
  return requestApi<{ items: WorkspaceMemberItem[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/members`,
  );
}

export function upsertWorkspaceMemberApi(
  ws: string,
  payload: { user_id?: number; account?: string; role: string },
) {
  return requestApi<{ member: WorkspaceMemberItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/members`,
    { method: 'POST', body: payload },
  );
}

export function removeWorkspaceMemberApi(ws: string, userId: number) {
  return requestApi<{ removed: boolean }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/members/${encodeURIComponent(String(userId))}`,
    { method: 'DELETE' },
  );
}

export function listTokensApi() {
  return requestApi<{ items: TokenItem[] }>('/api/v1/tokens');
}

export function createTokenApi(payload: {
  name: string;
  workspace_slug?: string;
  scopes: string[];
  expires_days?: number;
}) {
  return requestApi<{ token: TokenItem; plain_token: string }>('/api/v1/tokens', {
    method: 'POST',
    body: payload,
  });
}

export function updateTokenWorkspaceApi(id: number, workspaceSlug: string) {
  return requestApi<{ token: TokenItem }>(`/api/v1/tokens/${id}`, {
    method: 'PATCH',
    body: { workspace_slug: workspaceSlug },
  });
}

export function revokeTokenApi(id: number) {
  return requestApi<{ revoked: boolean }>(`/api/v1/tokens/${id}`, {
    method: 'DELETE',
  });
}
