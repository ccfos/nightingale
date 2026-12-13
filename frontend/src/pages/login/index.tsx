/*
 * Copyright 2022 Nightingale Team
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 */
import React, { useState, useEffect, useRef } from 'react';
import { Form, Input, Button, message, Space, Dropdown, Menu, Spin } from 'antd';
import { useLocation } from 'react-router-dom';
import { Cpu, Database, Server } from 'lucide-react';
import { useTranslation } from 'react-i18next';

import {
  ifShowCaptcha,
  getCaptcha,
  getSsoConfig,
  getRedirectURL,
  getRedirectURLCAS,
  getRedirectURLOAuth,
  getRedirectURLCustom,
  getRedirectURLDingtalk,
  getRedirectURLFeishu,
  authLogin,
  getRSAConfig,
} from '@/services/login';
import { RsaEncry } from '@/utils/rsa';
import { AccessTokenKey } from '@/utils/constant';
import { BRAND_ASSETS, PRODUCT_NAME } from '@/utils/branding';
import { loginEntryPath, loginReturnPath } from '@/utils/loginNavigation';

// @ts-ignore
import useSsoWay from 'plus:/parcels/SSOConfigs/useSsoWay';

import { NAME_SPACE } from './constants';
import './locale';
import './login.less';
import backgroundURL from './operations-background.webp';

const OPERATIONS = [
  { label: 'infrastructure', Icon: Server, active: true },
  { label: 'compute', Icon: Cpu, active: false },
  { label: 'database', Icon: Database, active: false },
] as const;

const ALTERNATE_PROVIDERS = [
  ['cas', 'cas'],
  ['oauth', 'oauth'],
  ['custom', 'custom'],
  ['dingTalk', 'dingtalk'],
  ['feishu', 'feishu'],
] as const;

const i18nMap = {
  zh_CN: '简体',
  zh_HK: '繁體',
  en_US: 'En',
  ja_JP: '日本語',
  ru_RU: 'Русский',
  id_ID: 'Bahasa Indonesia',
  es_ES: 'Español',
  pt_BR: 'Português',
  ko_KR: '한국어',
  fr_FR: 'Français',
};

export interface DisplayName {
  oidc: string;
  cas: string;
  oauth: string;
  custom?: string;
  dingTalk?: string;
  feishu?: string;
}

// /login?sso=oidc 支持的取值，用于免去手动点击第三方登录链接
const SSO_REDIRECT_GETTERS: Record<string, (redirect: string) => Promise<any>> = {
  oidc: getRedirectURL,
  cas: getRedirectURLCAS,
  oauth: getRedirectURLOAuth,
  oauth2: getRedirectURLOAuth,
  custom: getRedirectURLCustom,
  dingtalk: getRedirectURLDingtalk,
  feishu: getRedirectURLFeishu,
};

export default function Login({ siteLogo }: { siteLogo?: string }) {
  const { t, i18n } = useTranslation(NAME_SPACE);
  const [form] = Form.useForm();
  const location = useLocation();
  const searchParams = new URLSearchParams(location.search);
  const redirect = loginReturnPath(searchParams.get('redirect'));
  // 带 ?admin 表示要用本地账号登录，此时不自动跳转，与 Plus 侧全局自动跳转的约定保持一致
  const localMode = searchParams.has('admin');
  const ssoWay = localMode ? '' : (searchParams.get('sso') || '').toLowerCase();
  const [ssoRedirecting, setSsoRedirecting] = useState(!!SSO_REDIRECT_GETTERS[ssoWay]);
  const [loadingConfig, setLoadingConfig] = useState(true);
  const [connecting, setConnecting] = useState(false);
  const [displayName, setDis] = useState<DisplayName>({ oidc: '', cas: '', oauth: '' });
  const [submitting, setSubmitting] = useState(false);
  const [localError, setLocalError] = useState<'credentials' | 'failed' | null>(null);
  const [showServiceNotice, setShowServiceNotice] = useState(false);
  const [showcaptcha, setShowcaptcha] = useState(false);
  const [artworkReady, setArtworkReady] = useState(false);
  const [markReady, setMarkReady] = useState(false);
  const [curLanguage, setCurLanguage] = useState(i18nMap[i18n.language] || i18nMap.zh_CN);
  const verifyimgRef = useRef<HTMLImageElement>(null);
  const captchaidRef = useRef<string>();
  const refreshCaptcha = () => {
    getCaptcha()
      .then(({ dat }) => {
        if (verifyimgRef.current && dat) {
          verifyimgRef.current.src = dat.imgdata;
          captchaidRef.current = dat.captchaid;
        }
      })
      .catch(() => message.warning(t('get_captcha_failed')));
  };
  useSsoWay(redirect);

  // /login?sso=oidc 直接跳转到指定的第三方登录，跳转成功后浏览器会离开当前页面，
  // 只有拿不到登录地址或接口异常时才复位 loading，把登录表单还给用户
  useEffect(() => {
    const getSSORedirectURL = SSO_REDIRECT_GETTERS[ssoWay];
    if (!getSSORedirectURL) return;
    getSSORedirectURL(redirect)
      .then((res) => {
        if (!res.dat) {
          message.warning(t('sso_no_url', { name: ssoWay }));
          setSsoRedirecting(false);
        } else if (ssoWay === 'cas') {
          localStorage.setItem('CAS_state', res.dat.state);
          window.location.href = res.dat.redirect;
        } else {
          window.location.href = res.dat;
        }
      })
      .catch(() => {
        setSsoRedirecting(false);
      });
  }, []);

  useEffect(() => {
    if (ssoRedirecting) return;
    getSsoConfig()
      .then(({ dat }) => {
        if (dat) {
          setDis({
            oidc: dat.oidcDisplayName,
            cas: dat.casDisplayName,
            oauth: dat.oauthDisplayName,
            custom: dat.customDisplayName,
            dingTalk: dat.dingTalkDisplayName,
            feishu: dat.feishuDisplayName,
          });
        }
      })
      .catch(() => {
        // The local login remains available when the provider configuration cannot be read.
      })
      .finally(() => setLoadingConfig(false));
  }, [ssoRedirecting]);

  const showOIDC = Boolean(displayName.oidc) && !localMode;
  const showLocalForm = (localMode || !loadingConfig) && !showOIDC && !ssoRedirecting;
  useEffect(() => {
    if (!showLocalForm) return;
    let cancelled = false;
    ifShowCaptcha()
      .then(({ dat }) => {
        if (cancelled) return;
        const required = Boolean(dat?.show);
        setShowcaptcha(required);
        if (required) refreshCaptcha();
      })
      .catch(() => {
        if (!cancelled) message.warning(t('get_captcha_failed'));
      });
    return () => {
      cancelled = true;
    };
  }, [showLocalForm]);

  const login = async ({ username, password, verifyvalue }: { username: string; password: string; verifyvalue?: string }) => {
    if (submitting) return;
    setSubmitting(true);
    try {
      const { dat: rsa } = await getRSAConfig();
      const authPassword = rsa.OpenRSA ? RsaEncry(password, rsa.RSAPublicKey) : password;
      if (authPassword === false) throw new Error('Local password encryption failed');
      const { dat, err } = await authLogin(username, authPassword, captchaidRef.current, verifyvalue);
      if (err) throw new Error(err);
      localStorage.setItem(AccessTokenKey, dat.access_token);
      localStorage.setItem('refresh_token', dat.refresh_token);
      window.location.href = redirect;
    } catch (error) {
      const detail = typeof error === 'object' && error && 'message' in error ? String(error.message).toLowerCase() : '';
      const credentialError = detail.includes('username or password invalid') || detail === 'site identity login required';
      setLocalError(credentialError ? 'credentials' : 'failed');
      if (showcaptcha) refreshCaptcha();
    } finally {
      setSubmitting(false);
    }
  };

  useEffect(() => {
    const restoreLogin = (event: PageTransitionEvent) => {
      if (event.persisted) setConnecting(false);
    };
    window.addEventListener('pageshow', restoreLogin);
    return () => window.removeEventListener('pageshow', restoreLogin);
  }, []);

  const openSSO = async (provider: string, label: string) => {
    if (connecting) return;
    setConnecting(true);
    try {
      const { dat } = await SSO_REDIRECT_GETTERS[provider](redirect);
      if (!dat) {
        message.warning(t('sso_no_url', { name: label }));
        setConnecting(false);
        return;
      }
      if (provider === 'cas') {
        localStorage.setItem('CAS_state', dat.state);
      }
      window.location.href = provider === 'cas' ? dat.redirect : dat;
    } catch {
      // The request helper displays the server error.
      setConnecting(false);
    }
  };

  if (ssoRedirecting) {
    return (
      <div className='login-warp ops-login-redirecting'>
        <div className='ops-login-wait' role='status'>
          <Spin />
          <span>{t('connecting_identity')}</span>
        </div>
      </div>
    );
  }

  const alternateProviders = ALTERNATE_PROVIDERS.filter(([key]) => displayName[key]);
  searchParams.delete('sso');
  if (localMode) searchParams.delete('admin');
  else searchParams.set('admin', '');
  if (searchParams.has('redirect')) searchParams.set('redirect', redirect);
  const switchQuery = searchParams.toString();
  const switchPath = switchQuery ? `${loginEntryPath}?${switchQuery}` : loginEntryPath;

  return (
    <main className='ops-login'>
      <img
        className='ops-login-artwork'
        src={backgroundURL}
        alt=''
        aria-hidden='true'
        data-ready={artworkReady}
        onLoad={({ currentTarget }) =>
          void currentTarget.decode().then(
            () => setArtworkReady(true),
            () => {},
          )
        }
      />
      <div className='ops-login-brand'>
        {siteLogo ? (
          <img className='ops-login-custom-logo' src={siteLogo} alt={PRODUCT_NAME} />
        ) : (
          <>
            <span className='ops-login-mark' data-ready={markReady}>
              <img src={BRAND_ASSETS.mark} alt='' onLoad={() => setMarkReady(true)} />
            </span>
            <span>{PRODUCT_NAME}</span>
          </>
        )}
      </div>

      <div className='ops-login-language'>
        <Dropdown
          trigger={['click']}
          overlay={
            <Menu
              onSelect={({ key }) => {
                i18n.changeLanguage(key);
                setCurLanguage(i18nMap[key]);
                localStorage.setItem('language', key);
              }}
              selectable
              selectedKeys={[i18n.language]}
            >
              {Object.entries(i18nMap).map(([key, label]) => (
                <Menu.Item key={key}>{label}</Menu.Item>
              ))}
            </Menu>
          }
        >
          <button type='button' aria-label={t('language')}>
            {curLanguage}
          </button>
        </Dropdown>
      </div>

      <section className='ops-login-card' aria-labelledby='ops-login-heading'>
        <div className='ops-login-intro'>
          <h1 id='ops-login-heading'>{t(localMode ? 'local_login' : 'account_login')}</h1>
          <p>{t(localMode ? 'local_login_hint' : 'account_login_hint')}</p>
        </div>

        {loadingConfig && !localMode && (
          <div className='ops-login-wait' role='status'>
            <Spin size='small' />
            <span>{t('loading_config')}</span>
          </div>
        )}
        {showOIDC && (
          <Button type='primary' className='ops-login-submit' loading={connecting} onClick={() => openSSO('oidc', displayName.oidc)}>
            {t(connecting ? 'connecting_identity' : 'organization_login')}
          </Button>
        )}
        {showLocalForm && (
          <Form form={form} layout='vertical' requiredMark={false} onFinish={login} onValuesChange={() => setLocalError(null)} preserve={false}>
            <Form.Item name='username' label={t('username')} rules={[{ required: true, message: t('username_required') }]}>
              <Input placeholder={t('username_required')} autoComplete='username' autoCapitalize='none' spellCheck={false} />
            </Form.Item>
            <Form.Item name='password' label={t('password')} rules={[{ required: true, message: t('password_required') }]}>
              <Input.Password placeholder={t('password_required')} autoComplete='current-password' />
            </Form.Item>

            <Form.Item name='verifyvalue' label={t('verifyvalue')} rules={[{ required: showcaptcha, message: t('verifyvalue_required') }]} hidden={!showcaptcha}>
              <Input placeholder={t('verifyvalue_required')} />
            </Form.Item>
            <button type='button' className='ops-login-captcha' onClick={refreshCaptcha} hidden={!showcaptcha}>
              <img ref={verifyimgRef} alt={t('click_get_verify')} />
            </button>
            {localError && (
              <p className='ops-login-error' role='alert'>
                {t(localError === 'credentials' && displayName.oidc ? 'local_login_wrong_method' : 'local_login_failed')}
              </p>
            )}

            <Button type='primary' htmlType='submit' className='ops-login-submit' loading={submitting}>
              {t('login')}
            </Button>
          </Form>
        )}

        {!localMode && alternateProviders.length > 0 && (
          <Space wrap className='ops-login-providers'>
            <span>{t('other_types')}</span>
            {alternateProviders.map(([key, provider]) => (
              <Button key={key} type='link' disabled={connecting} onClick={() => openSSO(provider, displayName[key]!)}>
                {displayName[key]}
              </Button>
            ))}
          </Space>
        )}
        {(localMode || loadingConfig || displayName.oidc) && (
          <div className='ops-login-switch'>
            <a href={switchPath}>
              {t(localMode ? 'return_to_account_login' : 'local_login')} <span aria-hidden='true'>→</span>
            </a>
          </div>
        )}
      </section>

      <nav className='ops-login-services' aria-label={t('operations_systems')}>
        {OPERATIONS.map(({ label, Icon, active }) => (
          <button key={label} type='button' className='ops-login-service' aria-pressed={active} onClick={() => setShowServiceNotice(!active)}>
            <Icon className='ops-login-service-icon' aria-hidden='true' />
            <span className='ops-login-service-copy'>
              <strong>{t(label)}</strong>
              <span>{t(active ? 'current_service' : 'unavailable_service')}</span>
            </span>
          </button>
        ))}
        <div className='ops-login-notice' role='status'>
          {showServiceNotice ? t('unavailable_service_hint') : ''}
        </div>
      </nav>
    </main>
  );
}
