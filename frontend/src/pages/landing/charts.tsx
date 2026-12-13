import React from 'react';
import moment from 'moment';
import { useTranslation } from 'react-i18next';

import type { TargetOverview, TransitionKind, TrendBucket } from './data';

export function AlertTrend({ buckets, onSelect }: { buckets: TrendBucket[]; onSelect: (bucket: TrendBucket, kind: TransitionKind) => void }) {
  const { t } = useTranslation('n9e-landing');
  const maximum = Math.max(2, Math.ceil(Math.max(0, ...buckets.flatMap(({ opened, recovered }) => [opened, recovered])) / 2) * 2);
  return (
    <>
      <ul className='ops-chart-legend'>
        <li className='ops-mark-opened'>{t('cockpit.opened')}</li>
        <li className='ops-mark-recovered'>{t('cockpit.recovered')}</li>
      </ul>
      <div className='ops-trend-scroll' tabIndex={0} aria-label={t('cockpit.trend')}>
        <div className='ops-trend-chart' style={{ minWidth: buckets.length > 12 ? 450 : 0 }}>
          <div className='ops-chart-axis' aria-hidden='true'><span>{maximum}</span><span>{maximum / 2}</span><span>0</span></div>
          <div className='ops-bar-grid'>
            {buckets.map((bucket) => {
              const datePattern = buckets.length > 12 ? 'MM-DD HH:mm' : 'HH:mm';
              const time = moment.unix(bucket.start).format(datePattern) + ' – ' + moment.unix(bucket.end).format(datePattern);
              return (
                <div className='ops-bar-bucket' key={bucket.start}>
                  {(['opened', 'recovered'] as const).map((kind) => {
                    const value = bucket[kind];
                    if (!value) return <span className='ops-bar-empty' key={kind} />;
                    const description = t('cockpit.bucket', { time, kind: t('cockpit.' + kind), count: value });
                    return (
                      <button
                        key={kind}
                        className={'ops-bar ops-bar-' + kind}
                        onClick={() => onSelect(bucket, kind)}
                        type='button'
                        aria-label={description}
                        title={description}
                      >
                        <span style={{ height: `${(value / maximum) * 100}%` }} />
                      </button>
                    );
                  })}
                </div>
              );
            })}
          </div>
          <div className='ops-chart-time' aria-hidden='true'>
            <span>{moment.unix(buckets[0].start).format('HH:mm')}</span>
            <span>{moment.unix(buckets[Math.floor(buckets.length / 2)].start).format('HH:mm')}</span>
            <span>{moment.unix(buckets[buckets.length - 1].end).format('HH:mm')}</span>
          </div>
        </div>
      </div>
    </>
  );
}

export function ReportingChart({ total, counts }: Pick<TargetOverview, 'total'> & { counts: NonNullable<TargetOverview['counts']> }) {
  const { t } = useTranslation('n9e-landing');
  const states = [
    { key: 'reporting', color: 'ok', count: counts.reporting },
    { key: 'partial', color: 'partial', count: counts.partial },
    { key: 'abnormal', color: 'warn', count: counts.abnormal },
    { key: 'unknown', color: 'unknown', count: counts.unknown },
  ];
  let degree = 0;
  const stops = states
    .filter(({ count }) => count > 0)
    .map(({ color, count }) => {
      const start = degree;
      degree += (count / total) * 360;
      return `var(--ops-${color}) ${start}deg ${degree}deg`;
    });
  return (
    <div className='ops-reporting'>
      <div className='ops-ring' style={stops.length ? { backgroundImage: `conic-gradient(${stops.join(', ')})` } : undefined} aria-hidden='true'>
        <div><strong>{total.toLocaleString()}</strong><span>{t('cockpit.targets')}</span></div>
      </div>
      <ul className='ops-reporting-legend'>
        {states.map(({ key, color, count }) => (
          <li key={key}>
            <span className={'ops-mark-' + color}>{t('cockpit.' + key)}</span>
            <strong>{count.toLocaleString()}</strong>
          </li>
        ))}
      </ul>
    </div>
  );
}

export type Point = [time: number, value: number];
const chartStart = 0;
const chartEnd = 1000;
const chartHeight = 100;
const resourceWindow = 3600;
const maxPointGap = 90;

function scalePoint([time, value]: Point, endTime: number) {
  const x = ((time - (endTime - resourceWindow)) * chartEnd) / resourceWindow;
  const y = chartHeight - Math.min(100, Math.max(0, value));
  return [x, y];
}

function resourcePath(points: Point[], endTime: number) {
  const visible = points.filter(([time]) => time >= endTime - resourceWindow && time <= endTime);
  return visible
    .map((point, index) => {
      const [x, y] = scalePoint(point, endTime);
      const previous = visible[index - 1];
      if (!previous || point[0] - previous[0] > maxPointGap) {
        const next = visible[index + 1];
        if (!next || next[0] - point[0] > maxPointGap) return `M${x},${y}l0.001,0`;
        return `M${x},${y}`;
      }
      return `L${x},${y}`;
    })
    .join(' ');
}

export function HostChart({ cpu, memory, endTime }: { cpu: Point[]; memory: Point[]; endTime: number }) {
  const { t } = useTranslation('n9e-landing');
  return (
    <>
      <ul className='ops-chart-legend'>
        {([['cpu', cpu], ['memory', memory]] as const).map(([metric, points]) => (
          <li key={metric} className={'ops-mark-' + metric}>
            {t('cockpit.' + metric)}
            {points.length > 0 && <span>{Math.round(points[points.length - 1][1])}%</span>}
          </li>
        ))}
      </ul>
      <div className='ops-resource-chart'>
        <div className='ops-chart-axis' aria-hidden='true'><span>100%</span><span>50%</span><span>0%</span></div>
        <svg viewBox={`${chartStart} 0 ${chartEnd} ${chartHeight}`} preserveAspectRatio='none' role='img' aria-label={t('cockpit.resources')}>
          <path className='ops-line-grid' d='M0,0H1000 M0,50H1000 M0,100H1000' vectorEffect='non-scaling-stroke' />
          <path className='ops-line-cpu' d={resourcePath(cpu, endTime)} vectorEffect='non-scaling-stroke' />
          <path className='ops-line-memory' d={resourcePath(memory, endTime)} vectorEffect='non-scaling-stroke' />
        </svg>
        <div className='ops-chart-time' aria-hidden='true'>
          <span>{moment.unix(endTime - resourceWindow).format('HH:mm')}</span>
          <span>{moment.unix(endTime - resourceWindow / 2).format('HH:mm')}</span>
          <span>{moment.unix(endTime).format('HH:mm')}</span>
        </div>
      </div>
    </>
  );
}
