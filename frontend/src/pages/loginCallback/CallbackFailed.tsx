import React from 'react';
import { useTranslation } from 'react-i18next';

import { NAME_SPACE } from '@/pages/login/constants';
import { loginEntryPath } from '@/utils/loginNavigation';

interface Props {
  err: React.ReactNode;
}

export default function CallbackFailed(props: Props) {
  const { t } = useTranslation(NAME_SPACE);

  return (
    <div className='flex justify-center items-center h-full text-center'>
      <div>
        <h1>{t('callback.failed')}</h1>
        <div className='text-sm'>{props.err}</div>
        <div>
          <a href={loginEntryPath}>{t('callback.back')}</a>
        </div>
      </div>
    </div>
  );
}
