import type { NodeItem, NodePoolItem } from '@/types/api';
import { requestApi } from './http';

export function listNodesApi(workspaceSlug?: string) {
  const qs = workspaceSlug ? `?workspace_slug=${encodeURIComponent(workspaceSlug)}` : '';
  return requestApi<{ pools: NodePoolItem[]; nodes: NodeItem[] }>(`/api/v1/nodes${qs}`);
}

export function upsertPoolApi(payload: {
  slug: string;
  name: string;
  driver_type: string;
  visibility: string;
  allowed_workspaces?: number[];
  default_limits_json?: string;
}) {
  return requestApi<{ pool: NodePoolItem }>('/api/v1/admin/node-pools', {
    method: 'POST',
    body: payload,
  });
}

export function issueBootstrapTokenApi(payload: {
  pool_slug: string;
  name: string;
  arch?: string;
  direct_ingress_url?: string;
}) {
  return requestApi<{
    node_uid: string;
    agent_token: string;
    driver_type: string;
    connect_url: string;
  }>('/api/v1/admin/nodes/bootstrap-token', {
    method: 'POST',
    body: payload,
  });
}
