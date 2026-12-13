import React, { useContext, useEffect, useState } from 'react';
import { Select } from 'antd';
import { useTranslation } from 'react-i18next';

import { CommonStateContext } from '@/App';
import type { Item } from '@/pages/hosts/types';
import { HostChart, type Point } from './charts';
import { getHosts, getHostMetrics, isForbidden, useSnapshot, type HostMetrics } from './data';

function metricSources(data: HostMetrics) {
  return Array.from(new Set(['cpu', 'memory'].flatMap((name) => (data.metrics[name] || []).map(({ metric }) => metric.datasource_id || '')))).sort();
}

function metricPoints(data: HostMetrics, source: string, key: 'cpu' | 'memory'): Point[] {
  const candidates = (data.metrics[key] || []).filter(({ metric }) => {
    return (metric.datasource_id || '') === source && (key === 'memory' || !metric.cpu || metric.cpu === 'cpu-total');
  });
  // Each graph shows one series from one source, with no averaging across CPUs or datasources.
  const preferred = [...candidates].sort((a, b) => b.values.length - a.values.length)[0];
  return (preferred?.values || [])
    .flatMap(([time, number]): Point[] => {
      const value = Number(number);
      return Number.isFinite(time) && Number.isFinite(value) ? [[time, value]] : [];
    })
    .sort((a, b) => a[0] - b[0]);
}

export default function HostResources({ group }: { group?: number }) {
  const { t } = useTranslation('n9e-landing');
  const { datasourceList } = useContext(CommonStateContext);
  const [searchText, setSearchText] = useState('');
  const [search, setSearch] = useState('');
  const [picked, setPicked] = useState<Item>();
  const [sourceChoice, setSourceChoice] = useState('');
  useEffect(() => {
    const timer = window.setTimeout(() => setSearch(searchText.trim()), 250);
    return () => window.clearTimeout(timer);
  }, [searchText]);

  const hosts = useSnapshot((group ?? 'all') + '/' + search, (signal) => getHosts(group, search, signal));
  const items = (hosts.data?.list || []).filter((item) => item.ident && !item.collection);
  const preferred = !search ? (items.find((item) => item.target_up > 0) || items[0]) : undefined;
  const host = picked || preferred;
  const metric = useSnapshot(host ? (group ?? 'all') + '/' + host.ident : null, (signal) => getHostMetrics(host!.ident, signal));
  const sources = metric.data ? metricSources(metric.data) : [];
  const source = sources.includes(sourceChoice) ? sourceChoice : sources[0];
  const cpu = metric.data ? metricPoints(metric.data, source, 'cpu') : [];
  const memory = metric.data ? metricPoints(metric.data, source, 'memory') : [];
  const hasPoints = !!(cpu.length || memory.length);
  const partialFailure = metric.data?.metric_errors?.cpu || metric.data?.metric_errors?.memory;

  // A grace login can still use the device list, while its detail APIs are outside the existing read-only allowance.
  if (isForbidden(metric.error)) return null;
  const options = new Map(items.map((item) => [item.ident, item]));
  if (host) options.set(host.ident, host);

  return (
    <section className='ops-panel'>
      <div className='ops-panel-heading'>
        <h2>{t('cockpit.resources')}</h2>
        <span>{t('cockpit.hour')}</span>
      </div>
      <div className='ops-resource-controls'>
        <Select
          aria-label={t('cockpit.select_host')}
          placeholder={t('cockpit.select_host')}
          showSearch
          filterOption={false}
          onSearch={setSearchText}
          onChange={(ident) => {
            setPicked(options.get(ident));
            setSourceChoice('');
            setSearchText('');
          }}
          loading={!hosts.data && !hosts.error}
          notFoundContent={hosts.error ? t('cockpit.unavailable') : t('cockpit.no_hosts')}
          value={host?.ident}
          options={Array.from(options.values(), (item) => ({ value: item.ident, label: item.name || item.note || item.ident }))}
          size='small'
        />
        {sources.length > 1 && (
          <Select
            aria-label={t('cockpit.datasource')}
            value={source}
            onChange={setSourceChoice}
            size='small'
            options={sources.map((id) => ({
              value: id,
              label: datasourceList?.find((datasource) => String(datasource.id) === id)?.name || t('cockpit.datasource_id', { id }),
            }))}
          />
        )}
      </div>
      {hasPoints && (
        <HostChart cpu={cpu} memory={memory} endTime={metric.data?.checked_at || Math.floor(metric.time! / 1000)} />
      )}
      {hasPoints && (metric.error || partialFailure) && <div className='ops-note' role='status'>{t('cockpit.chart_partial')}</div>}
      {!hasPoints && (
        <p className='ops-placeholder' role='status'>
          {hosts.error && !host || metric.error || partialFailure
            ? t('cockpit.unavailable')
            : host ? (metric.data ? t('cockpit.no_metrics') : t('cockpit.loading'))
            : hosts.data ? t('cockpit.no_hosts') : t('cockpit.loading')}
        </p>
      )}
    </section>
  );
}
