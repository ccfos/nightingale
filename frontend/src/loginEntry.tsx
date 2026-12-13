import React, { useEffect, useLayoutEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { BrowserRouter } from 'react-router-dom';
import i18next from 'i18next';
import { I18nextProvider, initReactI18next } from 'react-i18next';

import 'antd/es/style/index.less';
import 'antd/es/button/style/index.less';
import 'antd/es/dropdown/style/index.less';
import 'antd/es/form/style/index.less';
import 'antd/es/input/style/index.less';
import 'antd/es/menu/style/index.less';
import 'antd/es/message/style/index.less';
import 'antd/es/notification/style/index.less';
import 'antd/es/space/style/index.less';
import 'antd/es/spin/style/index.less';

import { basePrefix } from '@/utils/basePrefix';
import { fallbackLng, getLanguage, languages } from '@/utils/language';
import { BRAND_ASSETS, PRODUCT_NAME } from '@/utils/branding';
import { getN9eConfig } from '@/pages/siteSettings/services';
import Login from '@/pages/login';
import loginTranslations from '@/pages/login/locale';
import commonTranslations from '@/locales/common/locale';
import errorTranslations from '@/components/ErrorWithDetail/locale';

const translations = { ...loginTranslations, ...commonTranslations, ...errorTranslations };

function LoginPage() {
  const [siteLogo, setSiteLogo] = useState<string>();
  useLayoutEffect(() => {
    document.getElementById('app-loading')?.remove();
  }, []);

  useEffect(() => {
    getN9eConfig('site_info')
      .then((value) => {
        if (!value) return;
        const site = JSON.parse(value);
        setSiteLogo(site.login_page_logo_url);
        document.title = site.page_title || PRODUCT_NAME;
        const icon = document.querySelector<HTMLLinkElement>("link[rel~='icon']");
        if (icon) icon.href = site.favicon_url || basePrefix + BRAND_ASSETS.mark;
        if (site.font_family) document.body.style.fontFamily = site.font_family;
      })
      .catch(() => {
        // Keep the built-in branding and sign-in options available.
      });
  }, []);
  return <Login siteLogo={siteLogo} />;
}

export async function mountLogin() {
  const resources = Object.fromEntries(
    languages.map((language) => [language, Object.fromEntries(Object.entries(translations).map(([namespace, content]) => [namespace, content[language]]))]),
  );
  await i18next.use(initReactI18next).init({
    lng: getLanguage(),
    fallbackLng,
    resources,
    interpolation: { escapeValue: false },
    react: { useSuspense: false },
  });

  createRoot(document.getElementById('root')!).render(
    <I18nextProvider i18n={i18next}>
      <BrowserRouter basename={basePrefix}>
        <LoginPage />
      </BrowserRouter>
    </I18nextProvider>,
  );
}
