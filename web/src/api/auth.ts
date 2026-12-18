import type { HealthInfo, UserInfo, WorkspaceItem } from '@/types/api';
import { requestApi } from './http';

export function fetchHealth() {
  return requestApi<HealthInfo>('/health', { raw: true });
}

export function loginApi(account: string, password: string) {
  return requestApi<{
    access_token: string;
    user: UserInfo;
    workspaces?: WorkspaceItem[];
  }>('/api/v1/auth/login', {
    method: 'POST',
    body: { account, password },
  });
}

export function registerApi(payload: {
  username: string;
  email: string;
  password: string;
  display_name?: string;
}) {
  return requestApi<{
    access_token: string;
    user: UserInfo;
    workspaces?: WorkspaceItem[];
  }>('/api/v1/auth/register', {
    method: 'POST',
    body: payload,
  });
}

export function fetchMeApi() {
  return requestApi<{
    user: UserInfo;
    workspaces?: WorkspaceItem[];
  }>('/api/v1/auth/me');
}
