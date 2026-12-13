import React from 'react';
import { Button } from 'antd';
import { useTranslation } from 'react-i18next';

import useOnboardingProgress from '@/components/OnboardingProgress/useOnboardingProgress';
import { ONBOARDING_TRACKS } from '@/components/OnboardingProgress/tracks';
import useOnboardingStepClick from '@/components/OnboardingActions/useOnboardingStepClick';

export default function OnboardingChecklist() {
  const { t } = useTranslation('n9e-landing');
  const onStepClick = useOnboardingStepClick();
  const { loaded, doneMap } = useOnboardingProgress();
  const track = ONBOARDING_TRACKS.find((item) => item.key === 'host');
  const next = track?.steps.find((step) => !step.optional && !doneMap[step.key]);

  if (!loaded || !next) return null;
  return (
    <section className='ops-panel ops-setup'>
      <div>
        <h2>{t('cockpit.setup')}</h2>
        <p>{t(`onboarding.steps.${next.key}.title`)}</p>
      </div>
      <Button type='primary' onClick={() => onStepClick(next)}>{t('cockpit.continue_setup')}</Button>
    </section>
  );
}
