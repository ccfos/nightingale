import React, { useContext } from 'react';
import { Badge, Tooltip } from 'antd';
import { Trans } from 'react-i18next';

import { CommonStateContext } from '@/App';
// @ts-ignore
import useIsPlus from 'plus:/components/useIsPlus';

import './locale';
export interface Versions {
  github_verison: string;
  version: string;
}

export default function Version({ showUpdateNotice = true }: { showUpdateNotice?: boolean }) {
  const isPlus = useIsPlus();
  const { versions } = useContext(CommonStateContext);
  const hasUpdateNotice = showUpdateNotice && versions.newVersion;

  if (!isPlus) {
    return (
      <Tooltip
        title={
          hasUpdateNotice ? (
            <Trans
              ns='headerVersion'
              i18nKey='newVersion'
              values={{
                version: versions?.github_verison,
              }}
              components={{ a: <a style={{ color: '#b7a6e5' }} href='https://github.com/ccfos/nightingale/releases' target='_blank' /> }}
            />
          ) : undefined
        }
      >
        <Badge dot={hasUpdateNotice}>
          <span
            style={{
              cursor: hasUpdateNotice ? 'pointer' : 'default',
            }}
          >
            {versions?.version}
          </span>
        </Badge>
      </Tooltip>
    );
  }
  return null;
}
