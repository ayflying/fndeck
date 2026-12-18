import type { TokenItem, WorkspaceItem, WorkspaceMemberItem } from '@/types/api';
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

export function listWorkspaceMembersApi(ws: string) {
  return requestApi<{ items: WorkspaceMemberItem[] }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/members`,
  );
}

export function upsertWorkspaceMemberApi(ws: string, account: string, role: string) {
  return requestApi<{ member: WorkspaceMemberItem }>(
    `/api/v1/workspaces/${encodeURIComponent(ws)}/members`,
    { method: 'POST', body: { account, role } },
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

export function revokeTokenApi(id: number) {
  return requestApi<{ revoked: boolean }>(`/api/v1/tokens/${id}`, {
    method: 'DELETE',
  });
}
