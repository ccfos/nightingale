import { useEffect, useRef, useState } from 'react';
import request from '@/utils/request';
import { RequestMethod } from '@/store/common';
import type { Item } from '@/pages/hosts/types';

export type TrendRange = 1 | 24;
export type TransitionKind = 'opened' | 'recovered';

export interface AlertEvent {
  id: number;
  rule_name: string;
  target_ident: string;
  severity: number;
  trigger_time: number;
  first_trigger_time: number;
}

export interface TrendBucket {
  start: number;
  end: number;
  opened: number;
  recovered: number;
}

export interface AlertOverview {
  total: number;
  critical: number;
  oldest_since: number;
  events: AlertEvent[];
  trend: TrendBucket[] | null;
}

export interface TargetOverview {
  total: number;
  counts?: {
    reporting: number;
    partial: number;
    abnormal: number;
    unknown: number;
  };
}

interface TargetStats {
  count: number;
  alive_count: number;
  dead_count: number;
  collection?: Record<string, number>;
}

interface MetricSeries {
  metric: Record<string, string>;
  values: [number, number | string][];
}

export interface HostMetrics {
  metrics: Record<string, MetricSeries[]>;
  metric_errors?: Record<string, boolean>;
  checked_at?: number;
}

interface TransitionEvent {
  id: number;
  source: 'current' | 'history';
  rule_name: string;
  target_ident: string;
  severity: number;
  time: number;
}

interface Page<T> {
  total: number;
  list: T[];
}

const get = async <T>(path: string, params: Record<string, string | number | undefined>, signal: AbortSignal): Promise<T> => {
  const result = await request('/api/n9e' + path, { method: RequestMethod.Get, params, silence: true, signal });
  return result.dat;
};

export const isForbidden = (error: unknown): boolean => {
  const response = error as { response?: { status?: number }; status?: number } | undefined;
  return (response?.response?.status ?? response?.status) === 403;
};

async function getCurrentAlerts(group: number | undefined, scoped: boolean, signal: AbortSignal): Promise<AlertOverview> {
  const filters = { bgid: group, p: 1, limit: 5, my_groups: scoped ? 'true' : undefined };
  const [current, critical] = await Promise.all([
    get<Page<AlertEvent>>('/alert-cur-events/list', filters, signal),
    get<Page<AlertEvent>>('/alert-cur-events/list', { ...filters, severity: 1 }, signal),
  ]);
  const events = new Map([...current.list, ...critical.list].map((event) => [event.id, event]));
  return {
    total: current.total,
    critical: critical.total,
    oldest_since: 0,
    events: Array.from(events.values())
      .sort((a, b) => a.severity - b.severity || b.trigger_time - a.trigger_time)
      .slice(0, 5),
    trend: null,
  };
}

export async function getAlertOverview(group: number | undefined, hours: TrendRange, remote: boolean, scoped: boolean, signal: AbortSignal): Promise<AlertOverview> {
  if (remote) return getCurrentAlerts(group, scoped, signal);
  try {
    return await get<AlertOverview>('/landing/alerts', { bgid: group, hours }, signal);
  } catch (error) {
    // A site session in read-only grace may only use the existing scoped current-alert list.
    if (!isForbidden(error)) throw error;
    return getCurrentAlerts(group, scoped, signal);
  }
}

export async function getTargetOverview(group: number | undefined, signal: AbortSignal): Promise<TargetOverview> {
  try {
    const stats = await get<TargetStats>('/targets/stats', { gids: group }, signal);
    const partial = stats.collection?.partial ?? 0;
    return {
      total: stats.count,
      counts: {
        reporting: stats.alive_count - partial,
        partial,
        abnormal: stats.dead_count,
        unknown: stats.count - stats.alive_count - stats.dead_count,
      },
    };
  } catch (error) {
    if (!isForbidden(error)) throw error;
    const targets = await get<Page<Item>>('/targets', { gids: group, limit: 1 }, signal);
    return { total: targets.total };
  }
}

export const getHosts = (group: number | undefined, search: string, signal: AbortSignal) =>
  get<Page<Item>>('/targets', { gids: group, query: search || undefined, p: 1, limit: 20, collection_kind: 'agent' }, signal);

export const getHostMetrics = (ident: string, signal: AbortSignal) =>
  get<HostMetrics>('/targets/device-metrics', { ident }, signal);

export const getTransitions = (
  group: number | undefined,
  range: TrendRange,
  until: number,
  bucket: TrendBucket,
  kind: TransitionKind,
  page: number,
  signal: AbortSignal,
) =>
  get<{ total: number; events: TransitionEvent[] }>(
    '/landing/alert-transitions',
    { bgid: group, start: bucket.start, end: bucket.end, kind, p: page, limit: 20, hours: range, until },
    signal,
  );

interface Snapshot<T> {
  data?: T;
  time?: number;
  error?: unknown;
}

export function useSnapshot<T>(key: string | null, load: (signal: AbortSignal) => Promise<T>, interval = 30_000): Snapshot<T> {
  const loadRef = useRef(load);
  loadRef.current = load;
  const [state, setState] = useState<{ key: string; value: Snapshot<T> }>();

  useEffect(() => {
    if (key === null) return;
    const controller = new AbortController();
    let running = false;
    const update = async () => {
      if (running) return;
      running = true;
      try {
        const data = await loadRef.current(controller.signal);
        if (!controller.signal.aborted) setState({ key, value: { data, time: Date.now() } });
      } catch (error) {
        if (!controller.signal.aborted) {
          setState((previous) => ({ key, value: { ...(previous?.key === key ? previous.value : {}), error } }));
        }
      } finally {
        running = false;
      }
    };

    const updateWhileVisible = () => {
      if (!document.hidden) void update();
    };
    void update();
    const timer = interval ? window.setInterval(updateWhileVisible, interval) : undefined;
    if (interval) document.addEventListener('visibilitychange', updateWhileVisible);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      if (interval) document.removeEventListener('visibilitychange', updateWhileVisible);
    };
  }, [key, interval]);

  return state?.key === key ? state.value : {};
}
