import type { DashboardData } from '@/types/api';
import { requestApi } from './http';

export function fetchDashboardApi(ws: string, minutes: number) {
  const qs = new URLSearchParams();
  if (ws) qs.set('ws', ws);
  if (minutes > 0) qs.set('minutes', String(minutes));
  return requestApi<DashboardData>(`/api/v1/dashboard?${qs.toString()}`);
}
