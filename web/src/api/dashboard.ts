import type { DashboardData } from '@/types/api';
import { requestApi } from './http';

export function fetchDashboardApi(ws: string, minutes: number, resourceUid = '', resourceMinutes = 60) {
  const qs = new URLSearchParams();
  qs.set('resource_minutes', String(resourceMinutes));
  if (resourceUid) qs.set('resource_uid', resourceUid);
  if (ws) qs.set('ws', ws);
  if (minutes > 0) qs.set('minutes', String(minutes));
  return requestApi<DashboardData>(`/api/v1/dashboard?${qs.toString()}`);
}
