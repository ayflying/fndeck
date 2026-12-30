import type { EdgeGatewayDetailRes, EdgeGatewayItem, UpgradeAllRes, UpgradeSingleRes } from '@/types/api';
import { requestApi } from './http';

export interface EdgeGatewayTokenResult {
  gateway?: EdgeGatewayItem;
  gateway_uid?: string;
  gateway_token: string;
  connect_path: string;
}

export function listGatewaysApi() {
  return requestApi<{
    hub_version?: string;
    hub_build_commit?: string;
    gateways: EdgeGatewayItem[];
  }>('/api/v1/admin/gateways');
}

export function getGatewayDetailApi(id: number) {
  return requestApi<EdgeGatewayDetailRes>(`/api/v1/admin/gateways/${id}/detail`);
}

export function createGatewayApi(payload: {
  name: string;
  region?: string;
  public_url?: string;
  agent_ws_url?: string;
  peer_url?: string;
  weight?: number;
  max_agents?: number;
}) {
  return requestApi<EdgeGatewayTokenResult>('/api/v1/admin/gateways', {
    method: 'POST',
    body: payload,
  });
}

export function updateGatewayApi(
  id: number,
  payload: {
    name: string;
    region?: string;
    public_url?: string;
    agent_ws_url?: string;
    peer_url?: string;
    weight?: number;
    max_agents?: number;
    draining?: boolean;
  },
) {
  return requestApi<{ gateway: EdgeGatewayItem }>(`/api/v1/admin/gateways/${id}`, {
    method: 'PUT',
    body: payload,
  });
}

export function setGatewayDrainingApi(id: number, draining: boolean) {
  return requestApi<{ gateway: EdgeGatewayItem }>(`/api/v1/admin/gateways/${id}/drain`, {
    method: 'POST',
    body: { draining },
  });
}

export function resetGatewayTokenApi(id: number) {
  return requestApi<EdgeGatewayTokenResult>(`/api/v1/admin/gateways/${id}/reset-token`, {
    method: 'POST',
  });
}

export function deleteGatewayApi(id: number) {
  return requestApi<{ deleted: boolean }>(`/api/v1/admin/gateways/${id}`, {
    method: 'DELETE',
  });
}

export function upgradeGatewayApi(id: number, payload?: { target_image?: string; force_restart?: boolean }) {
  return requestApi<UpgradeSingleRes>(`/api/v1/admin/gateways/${id}/upgrade`, {
    method: 'POST',
    body: payload || {},
  });
}

export function upgradeAllGatewaysApi(payload?: { force_restart?: boolean }) {
  return requestApi<UpgradeAllRes>('/api/v1/admin/gateways/upgrade-all', {
    method: 'POST',
    body: payload || {},
  });
}
