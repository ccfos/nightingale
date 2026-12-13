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
import '@/utils/chunkGuard';
import React, { useEffect, useState, createContext, useRef } from 'react';
import { BrowserRouter as Router, Switch, Route } from 'react-router-dom';
// Modal 会被注入的代码所使用，请不要删除
import { ConfigProvider, Modal, Spin } from 'antd';
import 'antd/dist/antd.less';
import { useTranslation } from 'react-i18next';
import _ from 'lodash';

import { getAuthorizedDatasourceCates, Cate } from '@/components/AdvancedWrap';
import { GetProfile } from '@/services/account';
import { getBusiGroups, getDatasourceBriefList, getMenuPerm, getInstallDate } from '@/services/common';
import { getLicense } from '@/components/AdvancedWrap';
import { getVersions } from '@/components/pageLayout/Version/services';
import { getCleanBusinessGroupIds, getDefaultBusiness, getVaildBusinessGroup } from '@/components/BusinessGroup';
import { IRawTimeRange } from '@/components/TimeRangePicker';
import { getN9eConfig } from '@/pages/siteSettings/services';
import { getDarkMode, updateDarkMode } from '@/utils/darkMode';
import { getAntdLocale } from '@/utils/antdLocale';
import { BRAND_ASSETS, PRODUCT_NAME } from '@/utils/branding';
import { basePrefix } from '@/utils/basePrefix';
import { AlertSeverityNames, normalizeAlertSeverityNames, setAlertSeverityNames } from '@/utils/alertSeverity';
import { AiChatProvider, AiChatContainer } from '@/components/AiChatNG';
import { OnboardingActionsProvider, OnboardingActionModals } from '@/components/OnboardingActions';
import HocRenderer from './components/HocRenderer';
import HeaderMenu from './components/SideMenu';
import Content from './routers';

// @ts-ignore
import useIsPlus from 'plus:/components/useIsPlus';
// @ts-ignore
import CustomerServiceFloatButton from 'plus:/components/CustomerServiceFloatButton';

import './App.less';
import './global.variable.less';

// 顶层路由组件懒加载：SharedDetail 会连带引入事件详情 + 全部数据源插件注册表（近千个模块），
// 只在 /share/alert-his-events 路由用到，改为懒加载后登录页等页面不再 eager 拉起这些依赖。
const TaskOutput = React.lazy(() => import('@/pages/taskOutput'));
const TaskHostOutput = React.lazy(() => import('@/pages/taskOutput/host'));
const SharedDetail = React.lazy(() => import('@/pages/event/DetailNG/SharedDetail'));

interface IProfile {
  admin?: boolean;
  nickname: string;
  role: string;
  roles: string[];
  username: string;
  email: string;
  phone: string;
  id: number;
  portrait: string;
  contacts: { string?: string };
}

interface Datasource {
  id: number;
  name: string;
  plugin_type: string;
  is_default: boolean;
  identifier?: string;
}

interface SiteInfo {
  alert_severity_names?: AlertSeverityNames;
  businessGroupDisplayMode?: string;
  businessGroupSeparator?: string;
  document_url?: string;
  explorer_timeseries_legend_columns?: string[];
  favicon_url?: string;
  font_family?: string;
  home_page_url?: string;
  light_menu_big_logo_url?: string;
  light_menu_small_logo_url?: string;
  login_page_logo_url?: string;
  menu_big_logo_url?: string;
  menu_small_logo_url?: string;
  page_title?: string;
  site_url?: string;
  teamDisplayMode?: string;
  teamSeparator?: string;
  [key: string]: unknown;
}

export interface ICommonState {
  datasourceCateOptions: Cate[];
  groupedDatasourceList: {
    [index: string]: Datasource[];
  };
  reloadGroupedDatasourceList: () => void;
  datasourceList: Datasource[];
  setDatasourceList: (list: Datasource[]) => void;
  reloadDatasourceList: () => void;
  busiGroups: {
    name: string;
    id: number;
    label_value?: string;
  }[];
  setBusiGroups: (groups: { name: string; id: number }[]) => void;
  curBusiId: number;
  setCurBusiId: (id: number) => void;
  businessGroup: {
    key?: string; // 业务组组件本身的key
    ids?: string; // 逗号分割 'id1,id2,id3'
    id?: number; // 叶子节点的id 用于兼容旧的代码
    isLeaf?: boolean;
  };
  setBusiGroup: (group: { key?: string; ids?: string; id?: number; isLeaf?: boolean }) => void;
  getVaildBusinessGroup: (busiGroups: any[], businessGroupKey: { key?: string; ids?: string; id?: number; isLeaf?: boolean }) => void;
  businessGroupOnChange: (key: string) => void;
  profile: IProfile;
  setProfile: (profile: IProfile) => void;
  licenseRulesRemaining?: number;
  licenseExpireDays?: number;
  licenseExpired: boolean;
  versions: {
    version: string;
    github_verison: string;
    newVersion: boolean;
  };
  feats?: {
    fcBrain: boolean;
    plugins: any[];
  };
  isPlus: boolean;
  siteInfo?: SiteInfo;
  alertSeverityNames: AlertSeverityNames;
  sideMenuBgMode: string;
  setSideMenuBgMode: (color: string) => void;
  darkMode: boolean;
  setDarkMode: (mode: boolean) => void;
  dashboardDefaultRangeIndex?: string;
  esIndexMode: string;
  dashboardSaveMode: 'auto' | 'manual';
  perms?: string[];
  screenTemplates?: string[];
  tablePaginationPosition?: string; // 表格分页位置
  installTs: number; // 安装时间戳
  i18nList?: string[];
  rangePickerShowSecond?: boolean; // 时间范围选择器是否显示秒选择
  logsDefaultRange: IRawTimeRange; // 日志默认时间范围
}

export { basePrefix };

// 可以匿名访问的路由 TODO: job-task output 应该也可以匿名访问
const anonymousRoutes = [`${basePrefix}/login`, `${basePrefix}/callback`, `${basePrefix}/share/alert-his-events/`];
const anonymousRoutesNeedDataSource = [`${basePrefix}/chart`, `${basePrefix}/dashboards/share/`];
// 判断是否是匿名访问的路由。既接受带 basePrefix 的完整路径（window.location.pathname），
// 也接受 Router 内 useLocation 给出的去掉 basename 的路径
export const isAnonymousPath = (pathname: string) => {
  const full = pathname.startsWith(basePrefix) ? pathname : `${basePrefix}${pathname}`;
  return _.some(anonymousRoutes.concat(anonymousRoutesNeedDataSource), (route) => full.startsWith(route));
};
const anonymous = isAnonymousPath(location.pathname);
// 初始化数据 context
export const CommonStateContext = createContext({} as ICommonState);

function App() {
  const { t, i18n } = useTranslation(['common', 'datasource']);
  const isPlus = useIsPlus();
  const initialized = useRef(false);
  const [commonState, setCommonState] = useState<ICommonState>({
    datasourceCateOptions: [],
    groupedDatasourceList: {},
    reloadGroupedDatasourceList: async () => {
      const datasourceList = await getDatasourceBriefList();
      setCommonState((state) => ({
        ...state,
        groupedDatasourceList: _.groupBy(_.orderBy(datasourceList, ['is_default', 'plugin_type', 'weight'], ['desc', 'asc', 'asc']), 'plugin_type'),
      }));
    },
    datasourceList: [],
    setDatasourceList: (datasourceList) => {
      setCommonState((state) => ({
        ...state,
        datasourceList,
        groupedDatasourceList: _.groupBy(_.orderBy(datasourceList, ['is_default', 'plugin_type', 'weight'], ['desc', 'asc', 'asc']), 'plugin_type'),
      }));
    },
    reloadDatasourceList: async () => {
      const { feats } = await getLicense(t);
      const datasourceList = await getDatasourceBriefList();
      const datasourceCateOptions = getAuthorizedDatasourceCates(feats, isPlus, (cate) => {
        const groupedDatasourceList = _.groupBy(_.orderBy(datasourceList, ['is_default', 'plugin_type', 'weight'], ['desc', 'asc', 'asc']), 'plugin_type');
        return !_.isEmpty(groupedDatasourceList[cate.value]);
      });
      setCommonState((state) => ({ ...state, datasourceList, groupedDatasourceList: _.groupBy(datasourceList, 'plugin_type'), datasourceCateOptions }));
    },
    busiGroups: [],
    setBusiGroups: (busiGroups) => {
      setCommonState((state) => ({ ...state, busiGroups }));
    },
    curBusiId: window.localStorage.getItem('curBusiId') ? Number(window.localStorage.getItem('curBusiId')) : 0,
    setCurBusiId: (id: number) => {
      window.localStorage.setItem('curBusiId', String(id));
      setCommonState((state) => ({ ...state, curBusiId: id }));
    },
    businessGroup: {},
    setBusiGroup: (businessGroup) => {
      setCommonState((state) => ({ ...state, businessGroup }));
    },
    getVaildBusinessGroup,
    businessGroupOnChange: (key: string) => {
      window.localStorage.setItem('businessGroupKey', key);
      const ids = getCleanBusinessGroupIds(key);
      setCommonState((state) => ({
        ...state,
        businessGroup: {
          key,
          ids,
          id: _.map(_.split(ids, ','), _.toNumber)?.[0],
          isLeaf: !_.startsWith(key, 'group,'),
        },
      }));
    },
    profile: {} as IProfile,
    setProfile: (profile: IProfile) => {
      setCommonState((state) => ({ ...state, profile }));
    },
    licenseExpired: false,
    versions: {
      version: '',
      github_verison: '',
      newVersion: false,
    },
    isPlus,
    sideMenuBgMode: localStorage.getItem('sideMenuBgMode') || 'light',
    setSideMenuBgMode: (mode: string) => {
      window.localStorage.setItem('sideMenuBgMode', mode);
      setCommonState((state) => ({ ...state, sideMenuBgMode: mode }));
    },
    darkMode: getDarkMode(),
    setDarkMode: (mode: boolean) => {
      updateDarkMode(mode);
      setCommonState((state) => ({ ...state, darkMode: mode }));
    },
    esIndexMode: 'all',
    dashboardSaveMode: 'manual',
    screenTemplates: [],
    installTs: 0,
    logsDefaultRange: { start: 'now-1h', end: 'now' },
    alertSeverityNames: {},
  });

  const removePreloader = () => {
    const preloader = document.querySelector('.preloader');
    if (preloader) {
      preloader.remove();
    }
  };

  useEffect(() => {
    if (location.pathname === '/out-of-service') {
      initialized.current = true;
      removePreloader();
      setCommonState({ ...commonState }); // 为了触发重新渲染
      return;
    }
    try {
      (async () => {
        const iconLink = document.querySelector("link[rel~='icon']") as any;
        let siteInfo: SiteInfo | undefined;
        const siteInfoStr = await getN9eConfig('site_info');
        if (siteInfoStr) {
          try {
            siteInfo = JSON.parse(siteInfoStr);
          } catch (e) {
            console.error(e);
          }
        }
        const alertSeverityNames = normalizeAlertSeverityNames(siteInfo?.alert_severity_names);
        setAlertSeverityNames(alertSeverityNames);
        document.title = siteInfo?.page_title || PRODUCT_NAME;
        if (iconLink) {
          iconLink.href = siteInfo?.favicon_url || BRAND_ASSETS.mark;
        }
        if (siteInfo?.font_family) {
          document.body.style.fontFamily = siteInfo.font_family;
        }
        // 非匿名访问，需要初始化一些公共数据
        if (!anonymous) {
          const installTs = await getInstallDate();
          const { dat: profile } = await GetProfile();
          const { dat: busiGroups } = await getBusiGroups();
          const { dat: perms } = await getMenuPerm();
          const datasourceList = await getDatasourceBriefList();
          const { licenseRulesRemaining, licenseExpireDays, feats } = await getLicense(t);
          let versions = { version: '', github_verison: '', newVersion: false };
          if (!isPlus) {
            versions = await getVersions();
          }
          /* 兼容旧的业务组组件 */
          const defaultBusiId = commonState.curBusiId || busiGroups?.[0]?.id;
          window.localStorage.setItem('curBusiId', String(defaultBusiId));
          /* 兼容旧的业务组组件 */
          initialized.current = true;
          removePreloader();

          setCommonState((state) => {
            return {
              ...state,
              installTs,
              profile,
              busiGroups,
              businessGroup: getDefaultBusiness(busiGroups),
              datasourceCateOptions: getAuthorizedDatasourceCates(feats, isPlus, (cate) => {
                const groupedDatasourceList = _.groupBy(datasourceList, 'plugin_type');
                return !_.isEmpty(groupedDatasourceList[cate.value]);
              }),
              groupedDatasourceList: _.groupBy(_.orderBy(datasourceList, ['is_default', 'plugin_type', 'weight'], ['desc', 'asc', 'asc']), 'plugin_type'),
              datasourceList: _.orderBy(datasourceList, ['is_default', 'plugin_type', 'weight'], ['desc', 'asc', 'asc']),
              curBusiId: defaultBusiId,
              licenseRulesRemaining,
              licenseExpireDays,
              licenseExpired: licenseExpireDays !== undefined && licenseExpireDays <= 0,
              versions,
              feats,
              siteInfo,
              alertSeverityNames,
              perms,
            };
          });
        } else {
          const datasourceList = !_.some(anonymousRoutes, (route) => location.pathname.startsWith(route)) ? await getDatasourceBriefList() : [];
          removePreloader();
          initialized.current = true;
          setCommonState((state) => {
            return {
              ...state,
              groupedDatasourceList: _.groupBy(datasourceList, 'plugin_type'),
              datasourceList: datasourceList,
              siteInfo,
              alertSeverityNames,
            };
          });
        }
      })();
    } catch (error) {
      console.error(error);
      location.href = basePrefix + '/out-of-service';
    }
  }, []);

  useEffect(() => {
    if (!location.pathname.startsWith('/login')) {
      document.body.className = commonState.darkMode ? 'theme-dark' : 'theme-light';
      // TODO: 临时兼容 Class 组件的写法
      localStorage.setItem('n9e-dark-mode', _.toString(commonState.darkMode));
      window.dispatchEvent(new Event('n9e-dark-mode-update'));
    }
  }, [commonState.darkMode]);

  // 初始化中不渲染任何内容
  if (!initialized.current) {
    return null;
  }

  return (
    <AiChatProvider>
      <div className='App'>
        <CommonStateContext.Provider value={commonState}>
          <ConfigProvider locale={getAntdLocale(i18n.language)}>
            <Router
              getUserConfirmation={(message, callback) => {
                if (message === 'CUSTOM') return;
                window.confirm(message) ? callback(true) : callback(false);
              }}
              basename={basePrefix}
            >
              <React.Suspense fallback={<Spin spinning style={{ width: '100%', height: '100vh', display: 'flex', justifyContent: 'center', alignItems: 'center' }} />}>
                <Switch>
                  <Route exact path='/job-task/:busiId/output/:taskId/:outputType' component={TaskOutput} />
                  <Route exact path='/job-task/:busiId/output/:taskId/:host/:outputType' component={TaskHostOutput} />
                  <Route exact path='/share/alert-his-events/:eventId' component={SharedDetail} />
                  <>
                    <OnboardingActionsProvider>
                      {location.pathname !== `${basePrefix}/out-of-service` && <HeaderMenu />}
                      <Content />
                      <HocRenderer></HocRenderer>
                      {/* 新手引导动作弹窗的唯一挂载点：侧栏引导徽标在任意路由都可能唤起它们 */}
                      <OnboardingActionModals />
                    </OnboardingActionsProvider>
                  </>
                </Switch>
              </React.Suspense>
            </Router>
          </ConfigProvider>
        </CommonStateContext.Provider>
        {/* {import.meta.env.VITE_IS_ENT !== 'true' && import.meta.env.VITE_IS_PRO === 'true' && <CustomerServiceFloatButton />} */}
      </div>
      <AiChatContainer />
    </AiChatProvider>
  );
}

export default App;
