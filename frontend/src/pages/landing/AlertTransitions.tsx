import React, { useState } from 'react';
import moment from 'moment';
import { Drawer, Pagination } from 'antd';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

import { getAlertSeverityName } from '@/utils/alertSeverity';
import { getTransitions, useSnapshot, type TransitionKind, type TrendBucket, type TrendRange } from './data';

export interface Selection {
  group?: number;
  range: TrendRange;
  until: number;
  bucket: TrendBucket;
  kind: TransitionKind;
}

export default function AlertTransitions({ selection, onClose }: { selection: Selection; onClose: () => void }) {
  const { t } = useTranslation('n9e-landing');
  const [page, setPage] = useState(1);
  const { group, range, until, bucket, kind } = selection;
  const details = useSnapshot(String(page), (signal) => getTransitions(group, range, until, bucket, kind, page, signal), 0);
  const title = t('cockpit.transition_title', {
    kind: t('cockpit.' + kind),
    start: moment.unix(bucket.start).format('MM-DD HH:mm'),
    end: moment.unix(bucket.end).format('MM-DD HH:mm'),
  });

  return (
    <Drawer visible onClose={onClose} title={title} width={580} className='ops-transition-drawer'>
      {details.data?.events.length ? (
        <ul className='ops-events'>
          {details.data.events.map((event) => (
            <li key={event.source + '/' + event.id}>
              <span className={'ops-event-dot severity-' + event.severity} aria-hidden='true' />
              <Link to={`/alert-${event.source === 'current' ? 'cur' : 'his'}-events/${event.id}`}>
                <strong>{event.rule_name}</strong>
                <small>{[event.target_ident, getAlertSeverityName(event.severity)].filter(Boolean).join(' · ')}</small>
              </Link>
              <time dateTime={new Date(event.time * 1000).toISOString()}>{moment.unix(event.time).format('HH:mm:ss')}</time>
            </li>
          ))}
        </ul>
      ) : (
        <p className='ops-placeholder' role='status'>
          {details.error ? t('cockpit.unavailable') : details.data ? t('cockpit.no_transitions') : t('cockpit.loading')}
        </p>
      )}
      {!!details.data && details.data.total > 20 && (
        <Pagination current={page} pageSize={20} total={details.data.total} onChange={setPage} showSizeChanger={false} />
      )}
    </Drawer>
  );
}
