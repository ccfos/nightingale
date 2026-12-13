import React, { useContext, useState } from 'react';
import moment from 'moment';
import { Select } from 'antd';
import { Activity, AlertTriangle, BellRing, Layers3, Server } from 'lucide-react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

import { CommonStateContext } from '@/App';
import PageLayout from '@/components/pageLayout';
import { getAlertSeverityName } from '@/utils/alertSeverity';
import { managedSiteSession } from '@/utils/managedSite';

import AlertTransitions, { type Selection } from './AlertTransitions';
import { AlertTrend, ReportingChart } from './charts';
import { getAlertOverview, getTargetOverview, type TrendBucket, type TrendRange, type TransitionKind, useSnapshot } from './data';
import HostResources from './HostResources';
import OnboardingChecklist from './OnboardingChecklist';
import './style.less';

function makeLink(path: string, params: Record<string, string | number | undefined>) {
  const search = new URLSearchParams();
  Object.entries(params).forEach(([name, value]) => {
    if (value !== undefined) search.set(name, String(value));
  });
  const query = search.toString();
  return query ? path + '?' + query : path;
}

function Stat({ label, value, href, icon, tone, failed }: {
  label: string;
  value?: number;
  href?: string;
  icon: React.ReactNode;
  tone?: string;
  failed?: boolean;
}) {
  const { t } = useTranslation('n9e-landing');
  const className = ['ops-stat', tone && 'ops-stat-' + tone].filter(Boolean).join(' ');
  const children = (
    <>
      <span className='ops-stat-label'>{icon}{label}</span>
      <strong>{value === undefined ? '—' : value.toLocaleString()}</strong>
      {failed && <small>{t('cockpit.unavailable')}</small>}
    </>
  );
  return href ? <Link className={className} to={href}>{children}</Link> : <div className={className}>{children}</div>;
}

export default function Landing() {
  const { t, i18n } = useTranslation('n9e-landing');
  const { busiGroups, profile, perms, alertSeverityNames } = useContext(CommonStateContext);
  const [selectedGroup, setSelectedGroup] = useState<number>();
  const [range, setRange] = useState<TrendRange>(1);
  const [selection, setSelection] = useState<Selection>();
  const admin = !!profile?.roles?.includes('Admin');
  const canReadAlerts = admin || !!perms?.includes('/alert-cur-events');
  const canReadTargets = admin || !!perms?.includes('/targets');
  const canReadHistory = (admin || !!perms?.includes('/alert-his-events')) && canReadAlerts && !managedSiteSession;
  const group = busiGroups?.some(({ id }) => id === selectedGroup) ? selectedGroup : undefined;
  const groupKey = group ?? 'all';
  const severity = getAlertSeverityName(1, i18n.language, alertSeverityNames) || t('cockpit.critical');

  const target = useSnapshot(canReadTargets ? String(groupKey) : null, (signal) => getTargetOverview(group, signal));
  const alerts = useSnapshot(canReadAlerts ? groupKey + '/' + range : null, (signal) => getAlertOverview(group, range, managedSiteSession, !admin, signal));
  const targetOverview = target.data;
  const alertOverview = alerts.data;
  const trend = alertOverview?.trend;
  const counts = targetOverview?.counts;
  const updatedAt = Math.max(target.time || 0, alerts.time || 0);
  const groupParams = { ids: group === undefined ? '-2' : String(group), isLeaf: group !== undefined ? 'true' : 'false' };
  const alertParams = { bgid: group, view: 'list', range: 'all', my_groups: !admin && !managedSiteSession ? 'true' : undefined };
  const currentLink = makeLink('/alert-cur-events', alertParams);
  const criticalLink = makeLink('/alert-cur-events', { ...alertParams, severity: 1 });
  const targetsLink = makeLink('/targets', groupParams);
  const abnormalLink = makeLink('/targets', { ...groupParams, reporting: 'abnormal' });

  const openBucket = (bucket: TrendBucket, kind: TransitionKind) => {
    if (trend?.length) setSelection({ group, range, until: trend[trend.length - 1].end, bucket, kind });
  };

  return (
    <PageLayout title={t('cockpit.title')} hideUpstreamActions>
      <div className='ops-landing'>
        {(canReadTargets || canReadAlerts) && (
          <div className='ops-toolbar'>
            <div className='ops-scope'>
              <Layers3 size={16} aria-hidden='true' />
              {busiGroups?.length ? (
                <Select
                  aria-label={t('cockpit.group')}
                  value={group ?? 0}
                  onChange={(id) => setSelectedGroup(id || undefined)}
                  size='small'
                  options={[{ label: t('cockpit.all_groups'), value: 0 }, ...busiGroups.map(({ id, name }) => ({ label: name, value: id }))]}
                />
              ) : <span>{t('cockpit.all_groups')}</span>}
            </div>
            {updatedAt > 0 && <time dateTime={new Date(updatedAt).toISOString()}>{t('cockpit.updated', { time: moment(updatedAt).format('HH:mm:ss') })}</time>}
          </div>
        )}

        {(canReadTargets || canReadAlerts) ? (
          <div className='ops-stats'>
            {canReadTargets && (
              <>
                <Stat label={t('cockpit.targets')} value={targetOverview?.total} href={targetsLink} icon={<Server size={17} aria-hidden='true' />} failed={!!target.error} />
                <Stat
                  label={t('cockpit.abnormal')}
                  value={counts?.abnormal}
                  href={counts ? abnormalLink : undefined}
                  icon={<Activity size={17} aria-hidden='true' />}
                  tone='warn'
                  failed={!!target.error || (!!targetOverview && !counts)}
                />
              </>
            )}
            {canReadAlerts && (
              <>
                <Stat label={t('cockpit.current')} value={alertOverview?.total} href={currentLink} icon={<BellRing size={17} aria-hidden='true' />} failed={!!alerts.error} />
                <Stat label={severity} value={alertOverview?.critical} href={criticalLink} icon={<AlertTriangle size={17} aria-hidden='true' />} tone='critical' failed={!!alerts.error} />
              </>
            )}
          </div>
        ) : <p className='ops-placeholder'>{t('cockpit.no_permission')}</p>}

        <div className='ops-panels'>
          {canReadHistory && trend !== null && (
            <section className='ops-panel'>
              <div className='ops-panel-heading'>
                <h2>{t('cockpit.trend')}</h2>
                <div className='ops-range' role='group' aria-label={t('cockpit.time_range')}>
                  <button type='button' aria-pressed={range === 1} onClick={() => setRange(1)}>{t('cockpit.hour')}</button>
                  <button type='button' aria-pressed={range === 24} onClick={() => setRange(24)}>{t('cockpit.day')}</button>
                </div>
              </div>
              {trend?.length ? (
                <>
                  <AlertTrend buckets={trend} onSelect={openBucket} />
                  {trend.every(({ opened, recovered }) => !opened && !recovered) && <p className='ops-note'>{t('cockpit.no_transitions')}</p>}
                </>
              ) : (
                <p className='ops-placeholder' role='status'>
                  {alerts.error ? t('cockpit.unavailable') : trend ? t('cockpit.no_transitions') : t('cockpit.loading')}
                </p>
              )}
              {trend && !!alerts.error && <div className='ops-note' role='status'>{t('cockpit.refresh_failed')}</div>}
            </section>
          )}
          {canReadTargets && (
            <section className='ops-panel'>
              <div className='ops-panel-heading'><h2>{t('cockpit.reporting_state')}</h2><span>{t('cockpit.snapshot')}</span></div>
              {targetOverview && counts ? <ReportingChart total={targetOverview.total} counts={counts} /> : (
                <p className='ops-placeholder' role='status'>{target.error || targetOverview ? t('cockpit.unavailable') : t('cockpit.loading')}</p>
              )}
              {counts && !!target.error && <div className='ops-note' role='status'>{t('cockpit.refresh_failed')}</div>}
            </section>
          )}
          {canReadTargets && !managedSiteSession && <HostResources key={groupKey} group={group} />}
          {canReadAlerts && (
            <section className='ops-panel'>
              <div className='ops-panel-heading'>
                <h2>{t('cockpit.priority')}</h2>
                <Link to={currentLink}>{t('cockpit.view_all')}</Link>
              </div>
              {!!alertOverview?.oldest_since && (
                <div className='ops-oldest'>
                  {t('cockpit.oldest', { duration: moment.duration(Math.max(0, Date.now() - alertOverview.oldest_since * 1000)).humanize() })}
                </div>
              )}
              {alertOverview?.events.length ? (
                <ul className='ops-events'>
                  {alertOverview.events.map((alert) => (
                    <li key={alert.id}>
                      <span className={'ops-event-dot severity-' + alert.severity} aria-hidden='true' />
                      <Link to={`/alert-cur-events/${alert.id}`}>
                        <strong>{alert.rule_name}</strong>
                        <small>{[alert.target_ident, getAlertSeverityName(alert.severity, i18n.language, alertSeverityNames)].filter(Boolean).join(' · ')}</small>
                      </Link>
                      {alert.trigger_time > 0 && (
                        <time dateTime={new Date(alert.trigger_time * 1000).toISOString()} title={moment.unix(alert.trigger_time).format('YYYY-MM-DD HH:mm:ss')}>
                          {moment.unix(alert.trigger_time).format('MM-DD HH:mm')}
                        </time>
                      )}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className='ops-placeholder' role='status'>{alerts.error ? t('cockpit.unavailable') : alertOverview ? t('cockpit.no_alerts') : t('cockpit.loading')}</p>
              )}
              {alertOverview && !!alerts.error && <div className='ops-note' role='status'>{t('cockpit.refresh_failed')}</div>}
            </section>
          )}
        </div>

        {admin && !managedSiteSession && group === undefined && targetOverview?.total === 0 && <OnboardingChecklist />}
      </div>
      {selection && <AlertTransitions key={selection.bucket.start + '/' + selection.kind} selection={selection} onClose={() => setSelection(undefined)} />}
    </PageLayout>
  );
}
