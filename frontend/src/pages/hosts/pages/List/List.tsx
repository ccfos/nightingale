import React, { useState, useEffect, useContext } from 'react';
import { useHistory, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Button, Input, Space, Select, Dropdown, Menu, Table, Divider, Tooltip, Modal, message, Tag } from 'antd';
import {
  ReloadOutlined,
  SearchOutlined,
  DownOutlined,
  QuestionCircleOutlined,
  CopyOutlined,
  DownloadOutlined,
  AppstoreAddOutlined,
  DeploymentUnitOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import _ from 'lodash';
import semver from 'semver';
import { useAntdTable } from 'ahooks';
import classNames from 'classnames';
import moment from 'moment';

import { CommonStateContext } from '@/App';
import { collectionEnabled, getCollectors, Collector } from '@/services/collection';
import { CollectionActions, CollectionLink, Health } from '@/pages/collection';
import CollectionBatchActions from '@/pages/collection/BatchActions';
import N9EProgress from '@/components/N9EProgress';
import { IS_PLUS } from '@/utils/constant';
import { copy2ClipBoard } from '@/utils';
import getTextWidth from '@/utils/getTextWidth';
import usePagination from '@/components/usePagination';
import DocumentDrawer from '@/components/DocumentDrawer';
import EmptyGuide from '@/components/EmptyGuide';
import NextStepsCard from '@/components/OnboardingActions/NextStepsCard';
import HostsSelect from '@/pages/targets/components/HostsSelect';
import Explorer from '@/pages/targets/components/Explorer';
import EditBusinessGroups from '@/pages/targets/components/EditBusinessGroups';
import TargetMetaDrawer from '@/pages/targets/TargetMetaDrawer';
import { timeFormatter } from '@/pages/dashboard/Renderer/utils/valueFormatter';

// @ts-ignore
import CollectsPanel from 'plus:/pages/collects/CollectsPanel';
import HostFilters from './HostFilters';
// @ts-ignore — 主机拓扑页签（plus parcel；开源构建下解析成空组件）
import { HostTopoDrawerTab } from 'plus:/parcels/Targets';
// @ts-ignore
import UpgradeAgent from 'plus:/parcels/Targets/UpgradeAgent';
// @ts-ignore
import VersionSelect from 'plus:/parcels/Targets/VersionSelect';

import { NS } from '../../constants';
import { Item, OperateType } from '../../types';
import { getList, getCategrafInstallMeta, CategrafInstallMeta } from '../../services';
import InstallCategraf from './InstallCategraf';
import { normalizeServerAddr } from './InstallCategraf/buildCommand';
import CollectSetup from './CollectSetup';
import getAuthLevelDisplayMap from '../../utils/getAuthLevelDisplayMap';
import VersionIcon from './VersionIcon';
import Tags from './Tags';
import { formatBeatTimeDisplay } from './formatBeatTimeDisplay';
import AuthLevelDropdown from './AuthLevelDropdown';
import DeviceInventoryTable from './DeviceInventoryTable';

const downtimeOptions = [1, 2, 3, 5, 10, 30];
/** 老后端拿不到 installMeta 时文档里手动安装的兜底版本，随 categraf release 更新（2026-07 时为最新版） */
/**
 * 工具栏单行放不下时，先把右侧动作按钮的文案收起来只留图标（Tooltip 兜住语义），
 * 这比整组换行更省空间也更稳。阈值按视口宽度算，没算可折叠的业务组侧栏，
 * 实际观感偏早或偏晚就调这一处断点。
 *
 * 用 inline-block 而非 inline 复原，是为了跟 antd 的 `.ant-btn > span` 保持一致
 * （那条规则特异性 (0,1,1) 高于 `.hidden`，靠仓库全局 important: true 才压得住）。
 */
const ACTION_LABEL_CLASS = 'hidden 2xl:inline-block';

const FALLBACK_CATEGRAF_VERSION = 'v0.5.15';
const AI_TASK_AGENT_MIN_VERSION = '0.5.27';
const AI_TASK_WINDOWS_AGENT_MIN_VERSION = '0.5.30';

/** Fixed IP cell width sample: "IP " + longest dotted IPv4 */
const IDENT_IP_V4_MAX_SAMPLE = 'IP 255.255.255.255';
/** Fixed IP cell width sample: "IP " + long textual IPv6 */
const IDENT_IP_V6_MAX_SAMPLE = 'IP ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff';
/** Suffix for meta width: long OS + arch placeholder (cores count + t('cores') prepended in render) */
const IDENT_META_MAX_SAMPLE_SUFFIX = 'windows aarch64';

function isHostIpLikelyIpv6(hostIp: string): boolean {
  return hostIp.trim().includes(':');
}

function getAiTaskAgentMinVersion(os?: string): string {
  return os?.toLowerCase() === 'windows' ? AI_TASK_WINDOWS_AGENT_MIN_VERSION : AI_TASK_AGENT_MIN_VERSION;
}

function Unknown({ record }: { record: Item }) {
  const { t } = useTranslation(NS);
  return (
    <Tooltip title={t('unknown_tip')}>
      <span
        className={classNames({
          'text-soft': record.target_up === 0,
          'text-title': record.target_up !== 0,
        })}
      >
        Unknown
      </span>
    </Tooltip>
  );
}

function getStrokeColor(val: number) {
  if (val < 60) {
    return 'var(--fc-fill-success)';
  }
  if (val < 80) {
    return 'var(--fc-fill-alert)';
  }
  return 'var(--fc-fill-error)';
}

function getTrailColor(val: number) {
  if (val < 60) {
    return 'var(--fc-green-3)';
  }
  if (val < 80) {
    return 'var(--fc-orange-3)';
  }
  return 'var(--fc-red-3)';
}

interface Props {
  allCollapseNode?: React.ReactNode;
  editable?: boolean;
  explorable?: boolean;
  gids?: string;
  reporting?: 'abnormal';
  onClearReporting?: () => void;
  /** 筛选条件由外层持有（与拓扑视图共用）。不传则组件自己管。 */
  filters?: Record<string, any>;
  setFilters?: (next: Record<string, any>) => void;
  selectedRows: Item[];
  setSelectedRows: (selectedRowKeys: Item[]) => void;
  refreshFlag?: string;
  setRefreshFlag: (refreshFlag: string) => void;
  setOperateType?: (operateType: OperateType) => void;
  /*
   * ai-task 页面里的通道管理
   * 删除 机器标识或是 IP 筛选项
   * 添加 通道等级 筛选项
   * 删除 更新时间、各指标数据等列
   * 添加 通道等级 列
   * 调整 业务组 列位置到第一列
   */
  aiTaskMode?: boolean;
}

export default function List(props: Props) {
  const { t, i18n } = useTranslation(NS);
  const { t: tTargets } = useTranslation('targets');
  const { t: ct } = useTranslation('collection');
  const { darkMode, siteInfo } = useContext(CommonStateContext);
  const history = useHistory();
  const location = useLocation();
  const pagination = usePagination({ PAGESIZE_KEY: 'hosts-ng' });

  const {
    allCollapseNode,
    editable = true,
    explorable = true,
    gids,
    reporting,
    onClearReporting,
    selectedRows,
    setSelectedRows,
    refreshFlag,
    setRefreshFlag,
    setOperateType,
    aiTaskMode = false,
  } = props;
  const selectedIdents = _.map(selectedRows, 'ident');
  const [collectionOn, setCollectionOn] = useState(false);
  const [collectors, setCollectors] = useState<Collector[]>([]);
  useEffect(() => {
    if (aiTaskMode) return;
    collectionEnabled()
      .then((enabled) => {
        setCollectionOn(enabled);
        if (enabled)
          getCollectors()
            .then(setCollectors)
            .catch(() => {});
      })
      .catch(() => {});
  }, [aiTaskMode]);
  useEffect(() => {
    if (!collectionOn) return;
    const timer = window.setInterval(() => setRefreshFlag(_.uniqueId('collection_')), 10000);
    return () => window.clearInterval(timer);
  }, [collectionOn]);

  const [metaDrawerOpen, setMetaDrawerOpen] = useState(false);
  const [metaDrawerIdent, setMetaDrawerIdent] = useState('');
  // 从哪个入口进来就落在哪个页签：整行点击看概览，两个图标各自直达拓扑 / 采集配置
  const [metaDrawerTab, setMetaDrawerTab] = useState('meta');
  const [upgradeTargetIdent, setUpgradeTargetIdent] = useState<string | null>(null);
  // null 表示后端不支持一键安装（老版本 / 企业版），此时不展示入口，避免死按钮
  const [installMeta, setInstallMeta] = useState<CategrafInstallMeta | null>(null);
  const [installVisible, setInstallVisible] = useState(false);
  const [collectVisible, setCollectVisible] = useState(false);

  const [innerParams, setInnerParams] = useState<{
    limit: number;
    p: number;
    gids?: string;
    query?: string;
    hosts?: string;
    downtime?: number;
    agent_versions?: string[];
    collection_kind?: string;
    collector_id?: string;
    auth_level?: string; // 逗号分隔，如 '1,2,3'
  }>({
    limit: pagination.pageSize,
    p: 1,
  });

  // 筛选条件可以由外层持有：机器列表和拓扑视图是同一批机器的两种看法，
  // 切换视图时筛选不该丢。外层不传就自己管，AI 任务页那类复用方不用改。
  const params = props.filters ? { ...innerParams, ...props.filters } : innerParams;
  const setParams = (updater: any) => {
    const next = typeof updater === 'function' ? updater(params) : updater;
    if (props.setFilters) props.setFilters(_.omit(next, ['limit', 'p']));
    setInnerParams((prev) => ({ ...prev, ...next }));
  };

  const collectionKind = params.collection_kind;
  const collectorId = params.collector_id;
  const setCollectionKind = (value?: string) => setParams((p) => ({ ...p, collection_kind: value }));
  const setCollectorId = (value?: string) => setParams((p) => ({ ...p, collector_id: value }));

  const featchData = ({ current, pageSize }: { current: number; pageSize: number }): Promise<any> => {
    return getList({
      gids: gids === '-2' ? undefined : gids,
      reporting,
      limit: pageSize,
      p: current,
      query: params.query,
      downtime: params.downtime,
      agent_versions: _.isEmpty(params.agent_versions) ? undefined : JSON.stringify(params.agent_versions),
      hosts: params.hosts,
      auth_level: params.auth_level,
      collection_kind: collectionKind,
      collector_id: collectorId,
    }).then((res) => {
      return {
        total: res.total,
        list: res.list,
      };
    });
  };

  const { tableProps, run } = useAntdTable(featchData, {
    manual: true,
    defaultPageSize: localStorage.getItem('targetsListPageSize') ? _.toNumber(localStorage.getItem('targetsListPageSize')) : 30,
  });

  useEffect(() => {
    setSelectedRows([]);
    run({
      current: 1,
      pageSize: tableProps.pagination.pageSize,
    });
  }, [gids, reporting, params.query, params.downtime, params.agent_versions, params.hosts, params.auth_level, collectionKind, collectorId]);

  useEffect(() => {
    if (refreshFlag) {
      run({
        current: tableProps.pagination.current,
        pageSize: tableProps.pagination.pageSize,
      });
    }
  }, [refreshFlag]);

  useEffect(() => {
    if (aiTaskMode) return;
    getCategrafInstallMeta().then(setInstallMeta);
  }, []);

  // 引导清单里的「接入机器 / 配置采集」两步跳到这里唤起对应向导。消费后立刻清掉 query，
  // 否则刷新或后退会再弹一次。防重复靠清参本身：处理后 search 已空，effect 重跑会在参数判定处
  // 退出，不需要一次性标记 —— 一次性标记会把同一次挂载内的第二次深链（用户再点一次引导步骤）吞掉。
  useEffect(() => {
    if (aiTaskMode) return;
    const onboarding = new URLSearchParams(location.search).get('onboarding');
    if (onboarding !== 'install' && onboarding !== 'collect') return;
    // installMeta 还没回来时先等下一轮：两个向导都依赖它。老后端/商业版下它恒为 null，
    // 此时什么都不做（query 留着无害）。
    if (!installMeta) return;
    if (onboarding === 'install') {
      setInstallVisible(true);
    } else if (installMeta.collect) {
      setCollectVisible(true);
    }
    history.replace({ pathname: location.pathname, search: '' });
  }, [aiTaskMode, installMeta, location.search]);

  const openCategrafDoc = () => {
    DocumentDrawer({
      language: i18n.language,
      darkMode,
      title: t('categraf_doc'),
      documentPath: '/n9e-docs/categraf',
      variables: {
        // site_url 是站点设置里的自由文本，可能缺协议或带尾斜杠，统一 normalize 后再进文档
        server_addr: normalizeServerAddr(installMeta?.base_url || siteInfo?.site_url) || window.location.origin,
        categraf_version: installMeta?.version || FALLBACK_CATEGRAF_VERSION,
      },
    });
  };

  // 有搜索/筛选时的空结果不代表「该业务组没有机器」，此时不展示部署引导，避免误导用户去重复部署采集器
  const hasActiveFilter = Boolean(
    reporting || collectionKind || collectorId || params.query || params.hosts || !_.isNil(params.downtime) || !_.isEmpty(params.agent_versions) || params.auth_level,
  );

  const groupObjsColumn: {
    dataIndex: string;
    title: React.ReactNode;
    render: (val: any, record: any) => React.ReactNode;
  } = {
    dataIndex: 'group_objs',
    title: t('group_objs'),
    render: (val, record) => {
      const minWidth = getTextWidth(t('group_objs')) + 4;
      const groupNames = _.map(val, 'name');
      if (_.isEmpty(groupNames)) {
        return <div style={{ minWidth }}>-</div>;
      }
      return (
        <div className='w-[200px]' style={{ minWidth }}>
          <Tags type='fill' data={groupNames} fontColor={record.target_up === 0 ? 'text-soft' : undefined} />
        </div>
      );
    },
  };

  return (
    <>
      <div
        className={classNames('flex-shrink-0', {
          'bg-fc-100 fc-border rounded-lg p-4': !aiTaskMode,
        })}
      >
        {/* 引导条：把「装完机器之后」的接力常驻在机器列表页，用户关掉安装弹窗后还能接着走。
            寄居在工具栏这个盒子里而不是自成一块 —— 表格之上已经有统计卡片和工具栏两层边框加内边距，
            再叠一个独立容器，光 chrome 就要吃掉 40px 而不承载任何信息。
            必做项全完成、或还没有任何机器（该先装采集器，由表格空态的部署引导承接）时
            NextStepsCard 自己返回 null。aiTaskMode/商业版必须在这里就不挂载 ——
            NextStepsCard 内部的进度探测 hook 在组件挂载时就会发请求，返回 null 拦不住它。 */}
        {!aiTaskMode && !IS_PLUS && <NextStepsCard variant='inline' onCollect={installMeta?.collect ? () => setCollectVisible(true) : undefined} />}
        {/*
          左侧筛选区 flex-1 可伸缩、右侧动作区保持自然宽度：空间不够时先由搜索框让宽、再让筛选控件之间内部换行，
          而不是把整个动作组顶到第二行（原先两组都是刚性宽度，1280px 以下就会整组换行）。
          动作组的 ml-auto 保证万一真的换行了也贴右对齐，读起来仍像"操作区"而不是散落的按钮。
        */}
        <div className='flex flex-wrap items-start justify-between gap-2'>
          <div className='flex min-w-0 flex-1 flex-wrap items-center gap-2'>
            {allCollapseNode}
            <Button
              icon={<ReloadOutlined />}
              onClick={() => {
                setRefreshFlag(_.uniqueId('refreshFlag_'));
              }}
            />
            <HostFilters value={params} onChange={(next) => setParams((p) => ({ ...p, ...next }))} aiTaskMode={aiTaskMode} />
            {reporting === 'abnormal' && (
              <Tag color='orange' closable onClose={onClearReporting}>
                {t('reporting_abnormal')}
              </Tag>
            )}
            {collectionOn && (
              <>
                <Select
                  style={{ width: 150 }}
                  allowClear
                  value={collectionKind}
                  onChange={setCollectionKind}
                  placeholder={ct('all')}
                  options={[
                    { value: 'agent', label: ct('agent') },
                    { value: 'managed', label: ct('managed') },
                    { value: 'snmp', label: ct('snmp') },
                    { value: 'mysql', label: 'MySQL' },
                  ]}
                />
                <Select
                  style={{ width: 150 }}
                  allowClear
                  value={collectorId}
                  onChange={setCollectorId}
                  placeholder={ct('all_collectors')}
                  options={collectors.map((c) => ({ value: c.id, label: c.name }))}
                />
              </>
            )}
          </div>
          <Space wrap className='ml-auto'>
            {collectionOn && !aiTaskMode && editable && (
              <CollectionActions
                onChanged={() => {
                  setRefreshFlag(_.uniqueId());
                  getCollectors()
                    .then(setCollectors)
                    .catch(() => {});
                }}
              />
            )}
            {/* 接入类动作与「批量操作」同属操作区，放右侧，左侧留给筛选控件 */}
            {!aiTaskMode && installMeta && (
              <Tooltip title={t('install.entry')}>
                <Button type='primary' ghost icon={<DownloadOutlined />} onClick={() => setInstallVisible(true)}>
                  <span className={ACTION_LABEL_CLASS}>{t('install.entry')}</span>
                </Button>
              </Tooltip>
            )}
            {!aiTaskMode && installMeta?.collect && (
              <Tooltip title={t('collect.entry')}>
                <Button type='primary' ghost icon={<AppstoreAddOutlined />} onClick={() => setCollectVisible(true)}>
                  <span className={ACTION_LABEL_CLASS}>{t('collect.entry')}</span>
                </Button>
              </Tooltip>
            )}
            {/* 这里原本还有一个「启用主机监控」按钮，与上方引导条的主按钮是同一个动作、同一套 gate 条件，
              两者同时在屏上是重复的；引导条本身在套完大盘与告警后就整体消失，不长期占位 */}
            {editable && aiTaskMode === false && (
              <Dropdown
                disabled={selectedRows.some((r) => !!r.collection)}
                trigger={['click']}
                overlay={
                  <Menu
                    onClick={({ key }) => {
                      if (key && setOperateType) {
                        setOperateType(key as OperateType);
                      }
                    }}
                  >
                    <Menu.Item key={OperateType.BindTag}>{t('bind_tag.title')}</Menu.Item>
                    <Menu.Item key={OperateType.UnbindTag}>{t('unbind_tag.title')}</Menu.Item>
                    <Menu.Item key='EditBusinessGroups'>
                      <EditBusinessGroups
                        gids={gids}
                        idents={selectedIdents}
                        selectedRows={selectedRows}
                        onOk={() => {
                          setRefreshFlag(_.uniqueId('refreshFlag_'));
                          setSelectedRows([]);
                        }}
                      />
                    </Menu.Item>
                    <Menu.Item key={OperateType.UpdateNote}>{t('update_note.title')}</Menu.Item>
                    <Menu.Item key={OperateType.Delete}>{t('batch_delete.title')}</Menu.Item>
                    <Menu.Item key='UpgradeAgent'>
                      <UpgradeAgent
                        selectedIdents={selectedIdents}
                        onOk={() => {
                          setRefreshFlag(_.uniqueId('refreshFlag_'));
                        }}
                      />
                    </Menu.Item>
                  </Menu>
                }
              >
                <Button disabled={selectedRows.some((r) => !!r.collection)} title={selectedRows.some((r) => !!r.collection) ? ct('agent_batch_hint') : undefined}>
                  {t('common:btn.batch_operations')} <DownOutlined />
                </Button>
              </Dropdown>
            )}
            {editable && !aiTaskMode && selectedRows.some((r) => !!r.collection) && (
              <CollectionBatchActions
                rows={selectedRows}
                onChanged={(failed) => {
                  setSelectedRows(failed);
                  setRefreshFlag(_.uniqueId('refreshFlag_'));
                }}
              />
            )}
            {IS_PLUS && aiTaskMode === true && (
              <AuthLevelDropdown
                selectedIdents={selectedIdents}
                selectedRows={selectedRows}
                onSuccess={() => {
                  setRefreshFlag(_.uniqueId('refreshFlag_'));
                  setSelectedRows([]);
                }}
              />
            )}
            {explorable && (
              <Tooltip title={t('explorer_selected_metrics_tip')}>
                <span>
                  <Explorer selectedIdents={selectedIdents} />
                </span>
              </Tooltip>
            )}
          </Space>
        </div>
      </div>
      <div className={classNames('n9e-hosts-ng-table mt-4', { 'n9e-antd-table-height-full': !aiTaskMode })}>
        {!aiTaskMode ? <DeviceInventoryTable
          tableProps={{
            ...tableProps,
            pagination: { ...tableProps.pagination, ...pagination, onChange: (_page, pageSize) => localStorage.setItem('targetsListPageSize', String(pageSize)) },
            locale: { emptyText: !IS_PLUS && !hasActiveFilter ? <EmptyGuide
              title={t('empty_guide.title')}
              description={t('empty_guide.desc')}
              actions={<><Button type='primary' onClick={() => installMeta ? setInstallVisible(true) : openCategrafDoc()}>{installMeta ? t('install.entry') : t('empty_guide.deploy_btn')}</Button><a onClick={openCategrafDoc}>{t('categraf_doc')}</a></>}
            /> : undefined },
          }}
          selectedRows={selectedRows}
          setSelectedRows={setSelectedRows}
          editable={editable}
          onChanged={() => setRefreshFlag(_.uniqueId('inventory_'))}
          onTagClick={(tag) => {
            if (!_.includes(params.query, tag)) setParams((p) => ({ ...p, query: params.query ? `${params.query.trim()} ${tag}` : tag }));
          }}
        /> : <Table
          {...tableProps}
          rowKey='id'
          size='small'
          tableLayout='auto'
          scroll={{ x: tableProps.dataSource.length > 0 ? 'max-content' : undefined, y: 'calc(100% - 38px)' }}
          onRow={(record) => ({
            className: 'group cursor-pointer',
            onClick: (e) => {
              if (record.collection) return;
              const el = e.target as HTMLElement;
              if (
                el.closest(
                  'button, a[href], input, textarea, select, label.ant-checkbox-wrapper, .ant-checkbox-wrapper, .ant-dropdown, .ant-select, .ant-picker, .ant-table-selection-column',
                )
              ) {
                return;
              }
              setMetaDrawerIdent(record.ident);
              setMetaDrawerTab('meta');
              setMetaDrawerOpen(true);
            },
          })}
          locale={{
            emptyText:
              !IS_PLUS && !hasActiveFilter ? (
                <EmptyGuide
                  title={t('empty_guide.title')}
                  description={t('empty_guide.desc')}
                  actions={
                    <>
                      <Button type='primary' onClick={() => (installMeta ? setInstallVisible(true) : openCategrafDoc())}>
                        {installMeta ? t('install.entry') : t('empty_guide.deploy_btn')}
                      </Button>
                      <a onClick={openCategrafDoc}>{t('categraf_doc')}</a>
                    </>
                  }
                />
              ) : undefined,
          }}
          rowSelection={{
            type: 'checkbox',
            getCheckboxProps: (record) => ({ disabled: aiTaskMode && !!record.collection }),
            preserveSelectedRowKeys: true,
            selectedRowKeys: _.map(selectedRows, 'id'),
            onChange(_selectedRowKeys, selectedRows: Item[]) {
              setSelectedRows(selectedRows);
            },
          }}
          pagination={{
            ...tableProps.pagination,
            ...pagination,
            onChange(page, pageSize) {
              localStorage.setItem('targetsListPageSize', _.toString(pageSize));
            },
          }}
          columns={
            _.concat(
              aiTaskMode ? [groupObjsColumn] : [],
              [
                {
                  dataIndex: 'ident',
                  title: (
                    <Space>
                      {t('ident')}
                      <Dropdown
                        trigger={['click']}
                        overlay={
                          <Menu
                            onClick={async ({ key }) => {
                              let tobeCopy = _.map(tableProps.dataSource, (item) => item.ident);
                              if (key === 'all') {
                                try {
                                  const result = await featchData({ current: 1, pageSize: tableProps.pagination.total });
                                  tobeCopy = _.map(result.list, (item) => item.ident);
                                } catch (error) {
                                  console.error(error);
                                }
                              } else if (key === 'selected') {
                                tobeCopy = selectedIdents;
                              }

                              if (_.isEmpty(tobeCopy)) {
                                message.warn(t('copy.no_data'));
                                return;
                              }

                              const tobeCopyStr = _.join(tobeCopy, '\n');
                              const copySucceeded = copy2ClipBoard(tobeCopyStr);

                              if (copySucceeded) {
                                message.success(t('ident_copy_success', { num: tobeCopy.length }));
                              } else {
                                Modal.warning({
                                  title: t('common:copyToClipboardFailed'),
                                  content: <Input.TextArea defaultValue={tobeCopyStr} />,
                                });
                              }
                            }}
                          >
                            <Menu.Item key='current_page'>{t('copy.current_page')}</Menu.Item>
                            <Menu.Item key='all'>{t('copy.all')}</Menu.Item>
                            <Menu.Item key='selected'>{t('copy.selected')}</Menu.Item>
                          </Menu>
                        }
                      >
                        <CopyOutlined className='cursor-pointer' />
                      </Dropdown>
                    </Space>
                  ),
                  render: (ident, record) => {
                    if (record.collection)
                      return (
                        <div onClick={(event) => event.stopPropagation()}>
                          <CollectionLink id={record.collection.device_id} name={record.note || ident} onChanged={() => setRefreshFlag(_.uniqueId())} />
                          <div className='text-secondary'>
                            {record.ident} · {record.host_ip}
                          </div>
                        </div>
                      );
                    const ipWidthSample = record.host_ip && isHostIpLikelyIpv6(record.host_ip) ? IDENT_IP_V6_MAX_SAMPLE : IDENT_IP_V4_MAX_SAMPLE;
                    const identIpWidth = getTextWidth(ipWidthSample);
                    const identMetaWidth = getTextWidth(`256 ${t('cores')} ${IDENT_META_MAX_SAMPLE_SUFFIX}`) + 20; // 14 的 icon + 间距 + 容错
                    const ipDisplay = record.host_ip ? `IP ${record.host_ip}` : '-';
                    const coresDisplay = record.cpu_num === -1 ? '-' : `${record.cpu_num} ${t('cores')}`;
                    const archDisplay = record.arch === '' ? '-' : record.arch;

                    return (
                      <div>
                        <div className='flex items-center'>
                          <Tooltip title={tTargets('meta_tip')} placement='left'>
                            <span
                              className={classNames('mb-[2px]', {
                                'text-soft': record.target_up === 0,
                                'text-title': record.target_up !== 0,
                              })}
                            >
                              {ident}
                            </span>
                          </Tooltip>
                          {/* 两个图标各自直达详情抽屉的一个页签，顺序跟着页签走：
                              概览 · 拓扑 · 采集配置，所以拓扑在左、采集配置在右。
                              常驻而不是 hover 才显形：这是「从机器出发看/配采集」的入口，
                              藏在 hover 里新用户不可能找到。这一列已经在算 identIpWidth 排版，
                              所以只放开可见性、不加文字，免得把这列撑变形 */}
                          {IS_PLUS && (
                            // 连通图用 DeploymentUnit（中心节点连着几个卫星节点），不用 ShareAlt ——
                            // 后者在本仓库各处都是「分享」，也不用 Apartment，那是层级树，
                            // 而且在数据探索里已经是「下钻」的意思
                            <Tooltip title={t('host_topology')}>
                              <Button
                                className='ml-2'
                                size='small'
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setMetaDrawerIdent(ident);
                                  setMetaDrawerTab('topology');
                                  setMetaDrawerOpen(true);
                                }}
                                icon={<DeploymentUnitOutlined />}
                              />
                            </Tooltip>
                          )}
                          {IS_PLUS && (
                            // 齿轮与「采集规则」页自己的页面图标一致，也与拓扑工具条上那个
                            // 「配置采集」按钮一致——同一件事在三处用同一个字形
                            <Tooltip title={t('view_collects')}>
                              <Button
                                className='ml-2'
                                size='small'
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setMetaDrawerIdent(ident);
                                  setMetaDrawerTab('collects');
                                  setMetaDrawerOpen(true);
                                }}
                                icon={<SettingOutlined />}
                              />
                            </Tooltip>
                          )}
                        </div>
                        <Space size={4} className='flex flex-wrap items-center'>
                          {record.host_ip ? (
                            <span className='inline-block min-w-0 truncate align-bottom text-soft' style={{ width: identIpWidth }}>
                              {ipDisplay}
                            </span>
                          ) : (
                            <span className='inline-block min-w-0 truncate align-bottom text-soft' style={{ width: identIpWidth }}>
                              {ipDisplay}
                            </span>
                          )}
                          <Divider type='vertical' />
                          <div className='min-w-0 flex shrink items-center gap-1 text-soft' style={{ width: identMetaWidth }}>
                            {record.os === '' ? (
                              <span className='shrink-0'>-</span>
                            ) : (
                              <>
                                <img className='shrink-0 flex' src={`/image/sys_${record.os}.svg`} alt='' />
                                <span className='min-w-0 shrink truncate'>{record.os}</span>
                              </>
                            )}
                            <span className='min-w-0 shrink truncate'>{coresDisplay}</span>
                            <span className='min-w-0 shrink truncate'>{archDisplay}</span>
                          </div>
                        </Space>
                      </div>
                    );
                  },
                },
                {
                  dataIndex: 'target_up',
                  title: t('status'),
                  render: (_val, record) => {
                    if (record.collection) return <Health state={record.collection.health} />;
                    const isOnline = record.target_up !== 0;
                    const label = isOnline ? t('online') : t('offline');
                    const minWidth = getTextWidth(label) + 28; // 6 圆点 + 4 间距 + 16 内边距 + 容错
                    return (
                      <div style={{ minWidth }}>
                        <span
                          className={classNames('inline-flex h-5 shrink-0 items-center justify-center gap-1 rounded-[4px] px-2 leading-none', {
                            'bg-success/10 text-success': isOnline,
                            'bg-fc-200 text-soft': !isOnline,
                          })}
                        >
                          <span
                            className={classNames('h-2 w-2 shrink-0 rounded-full', {
                              'bg-success': isOnline,
                              'bg-fc-400': !isOnline,
                            })}
                          />
                          <span className='leading-none'>{label}</span>
                        </span>
                      </div>
                    );
                  },
                },
              ],
              aiTaskMode && IS_PLUS
                ? [
                    {
                      dataIndex: 'ai_task_auth_level',
                      title: t('auth_level'),
                      render: (val) => {
                        const minWidth = getTextWidth(t('auth_level')) + 4;
                        if (val === null || val === undefined) {
                          return <div style={{ minWidth }}>-</div>;
                        }
                        const authLevelDisplayMap = getAuthLevelDisplayMap(t);
                        return (
                          <div style={{ minWidth }}>
                            <Tags type='fill' data={[authLevelDisplayMap[val]?.text]} bgColor={authLevelDisplayMap[val]?.bgColor} fontColor={authLevelDisplayMap[val]?.fontColor} />
                          </div>
                        );
                      },
                    },
                  ]
                : [],
              collectionOn && !aiTaskMode
                ? [
                    {
                      dataIndex: 'collection_collector',
                      title: ct('collector'),
                      render: (_, row) => (row.collection ? collectors.find((c) => c.id === row.collection.collector_id)?.name || row.collection.collector_id : '—'),
                    },
                    { dataIndex: 'collection_configuration', title: ct('phase'), render: (_, row) => (row.collection ? ct(row.collection.configuration_state) : '—') },
                  ]
                : [],
              [
                {
                  dataIndex: 'agent_version',
                  title: t('agent_version_title'),
                  render: (val, record) => {
                    if (record.collection) return ct('not_applicable');
                    const display = record.agent_version || 'Null';
                    const hasUpgrade = record.new_version && record.agent_version !== record.new_version;
                    const displayText = hasUpgrade ? `${display} / ${record.new_version}` : display;
                    const minWidth = Math.max(getTextWidth(t('agent_version_title')), getTextWidth(displayText) + 36) + 8;
                    const aiTaskAgentMinVersion = getAiTaskAgentMinVersion(record.os);

                    // aiTaskMode 下检测 Agent 版本是否需要 ent 升级提示
                    const needsEntUpgrade =
                      aiTaskMode &&
                      IS_PLUS &&
                      record.agent_version &&
                      (!record.agent_version.startsWith('ent') ||
                        (() => {
                          const ver = record.agent_version.replace('ent-', '');
                          return !semver.valid(ver) || semver.lt(ver, aiTaskAgentMinVersion);
                        })());

                    const badge = (
                      <div
                        className={classNames('inline-flex h-5 shrink-0 items-center justify-center gap-1 rounded-[4px] px-2 leading-none', {
                          'bg-fc-200': record.agent_version !== '' && record.agent_version !== null,
                          'bg-alert/10': record.agent_version === '' || record.agent_version === null,
                          'text-alert': record.agent_version === '' || record.agent_version === null,
                          'text-soft': record.target_up === 0,
                          'text-title': record.target_up !== 0,
                        })}
                      >
                        <VersionIcon className='flex leading-none' style={needsEntUpgrade ? { color: 'var(--fc-fill-alert)' } : { color: 'var(--fc-fill-success)' }} />
                        <span className='leading-none'>{displayText}</span>
                      </div>
                    );

                    const showTooltip = hasUpgrade || needsEntUpgrade;

                    return (
                      <div style={{ minWidth }}>
                        {showTooltip ? (
                          <Tooltip
                            overlayClassName='ant-tooltip-with-link'
                            title={
                              <div>
                                {hasUpgrade && (
                                  <div className='mb-1'>
                                    {t('current_version')}: {display}
                                    <br />
                                    {t('upgrade_version')}: {record.new_version}
                                  </div>
                                )}
                                {needsEntUpgrade && (
                                  <div>
                                    {t('upgrade_not_support_tip', { version: `ent-v${aiTaskAgentMinVersion}` })}{' '}
                                    <a
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        setUpgradeTargetIdent(record.ident);
                                      }}
                                    >
                                      {t('go_upgrade')}
                                    </a>
                                  </div>
                                )}
                              </div>
                            }
                          >
                            {badge}
                          </Tooltip>
                        ) : (
                          badge
                        )}
                      </div>
                    );
                  },
                },
                {
                  dataIndex: 'host_tags',
                  title: (
                    <Space>
                      {t('common:host.host_tags')}
                      <Tooltip title={t('common:host.host_tags_tip')}>
                        <QuestionCircleOutlined />
                      </Tooltip>
                    </Space>
                  ),
                  render: (tags: string[], record: Item) => {
                    const minWidth = getTextWidth(t('common:host.host_tags')) + 24; // 12 的icon宽度 + 8 的间距 + 4 的容错
                    if (_.isEmpty(tags)) {
                      return <div style={{ minWidth }}>-</div>;
                    }
                    return (
                      <div className='w-[200px]' style={{ minWidth }}>
                        <Tags
                          type='outline'
                          data={tags}
                          fontColor={record.target_up === 0 ? 'text-soft' : 'text-title'}
                          onTagClick={(tag) => {
                            if (!_.includes(params.query, tag)) {
                              const val = params.query ? `${params.query.trim()} ${tag}` : tag;
                              // 只改 params：搜索框的显示值由 HostFilters 跟着 value.query 同步
                              setParams((p) => ({ ...p, query: val }));
                            }
                          }}
                        />
                      </div>
                    );
                  },
                },
                {
                  dataIndex: 'tags',
                  title: (
                    <Space>
                      {t('common:host.tags')}
                      <Tooltip title={t('common:host.tags_tip')}>
                        <QuestionCircleOutlined />
                      </Tooltip>
                    </Space>
                  ),
                  render: (tags: string[], record: Item) => {
                    const minWidth = getTextWidth(t('common:host.tags')) + 24;
                    if (_.isEmpty(tags)) {
                      return <div style={{ minWidth }}>-</div>;
                    }
                    return (
                      <div className='w-[200px]' style={{ minWidth }}>
                        <Tags
                          type='outline'
                          data={tags}
                          fontColor={record.target_up === 0 ? 'text-soft' : 'text-title'}
                          onTagClick={(tag) => {
                            if (!_.includes(params.query, tag)) {
                              const val = params.query ? `${params.query.trim()} ${tag}` : tag;
                              // 只改 params：搜索框的显示值由 HostFilters 跟着 value.query 同步
                              setParams((p) => ({ ...p, query: val }));
                            }
                          }}
                        />
                      </div>
                    );
                  },
                },
              ],
              aiTaskMode
                ? []
                : [
                    groupObjsColumn,
                    {
                      dataIndex: 'beat_time',
                      title: t('beat_time'),
                      render: (val, record) => {
                        if (record.collection)
                          return record.collection.last_sample_at ? moment.unix(record.collection.last_sample_at).format('YYYY-MM-DD HH:mm:ss') : ct('no_sample');
                        const minWidth = Math.max(
                          getTextWidth(t('beat_time')) + 24,
                          getTextWidth(t('beat_time_just_now')),
                          getTextWidth(t('beat_time_mins_ago', { count: 59 })),
                          getTextWidth(t('beat_time_hours_ago', { count: 23 })),
                        );
                        if (record.cpu_num === -1 || !_.isNumber(val)) {
                          return (
                            <div style={{ minWidth }}>
                              <Unknown record={record} />
                            </div>
                          );
                        }
                        let backgroundColor = 'var(--fc-fill-success)';
                        if (record.target_up === 0) {
                          backgroundColor = 'rgb(var(--fc-fill-5-rgb) / 0.6)';
                        }
                        const nowMs = Date.now();
                        const display = formatBeatTimeDisplay(val, nowMs, t);
                        const absoluteTitle = moment.unix(val).format('YYYY-MM-DD HH:mm:ss');
                        const textBlock = (
                          <div
                            className={classNames({
                              'text-soft': record.target_up === 0,
                              'text-title': record.target_up !== 0,
                            })}
                          >
                            {display.kind === 'relative' ? (
                              <div>{display.relativeLabel}</div>
                            ) : (
                              <>
                                <div>{display.absoluteDate}</div>
                                <div>{display.absoluteTime}</div>
                              </>
                            )}
                          </div>
                        );
                        return (
                          <div style={{ minWidth }}>
                            <Space size={8} align='center'>
                              <div className='w-[4px] h-[16px] rounded' style={{ backgroundColor }} />
                              {display.kind === 'relative' ? <Tooltip title={absoluteTitle}>{textBlock}</Tooltip> : textBlock}
                            </Space>
                          </div>
                        );
                      },
                    },
                    {
                      dataIndex: 'mem_util',
                      title: t('mem_util'),
                      render: (val: number, record) => {
                        if (record.collection?.kind === 'mysql') return ct('not_applicable');
                        if (record.collection) return record.collection.memory_percent == null ? ct('no_sample') : `${record.collection.memory_percent.toFixed(1)} %`;
                        const minWidth = getTextWidth(t('mem_util')) + 4;
                        if (record.cpu_num === -1 || !_.isNumber(val)) {
                          return (
                            <div style={{ minWidth }}>
                              <Unknown record={record} />
                            </div>
                          );
                        }
                        return (
                          <div style={{ minWidth }} className='w-[90px] leading-none'>
                            <div
                              className={classNames('leading-[18px]', {
                                'text-soft': record.target_up === 0,
                                'text-title': record.target_up !== 0,
                              })}
                            >
                              {val.toFixed(1)} %
                            </div>
                            <N9EProgress percent={val} strokeColor={getStrokeColor(val)} trailColor={getTrailColor(val)} status={record.target_up === 0 ? 'inactive' : 'default'} />
                          </div>
                        );
                      },
                    },
                    {
                      dataIndex: 'cpu_util',
                      title: 'CPU',
                      render: (val: number, record) => {
                        if (record.collection?.kind === 'mysql') return ct('not_applicable');
                        if (record.collection) return record.collection.cpu_percent == null ? ct('no_sample') : `${record.collection.cpu_percent.toFixed(1)} %`;
                        const minWidth = getTextWidth('CPU') + 4;
                        if (record.cpu_num === -1 || !_.isNumber(val)) {
                          return (
                            <div style={{ minWidth }}>
                              <Unknown record={record} />
                            </div>
                          );
                        }
                        return (
                          <div style={{ minWidth }} className='w-[90px] leading-none'>
                            <div
                              className={classNames('leading-[18px]', {
                                'text-soft': record.target_up === 0,
                                'text-title': record.target_up !== 0,
                              })}
                            >
                              {val.toFixed(1)} %
                            </div>
                            <N9EProgress percent={val} strokeColor={getStrokeColor(val)} trailColor={getTrailColor(val)} status={record.target_up === 0 ? 'inactive' : 'default'} />
                          </div>
                        );
                      },
                    },
                    {
                      dataIndex: 'offset',
                      title: (
                        <Space>
                          {t('offset')}
                          <Tooltip title={t('offset_tip')}>
                            <QuestionCircleOutlined />
                          </Tooltip>
                        </Space>
                      ),
                      render: (val, record) => {
                        if (record.collection) return ct('not_applicable');
                        const minWidth = getTextWidth(t('offset')) + 24;
                        if (record.cpu_num === -1 || !_.isNumber(val)) {
                          return (
                            <div style={{ minWidth }}>
                              <Unknown record={record} />
                            </div>
                          );
                        }
                        let backgroundColor = 'var(--fc-fill-error)';
                        if (Math.abs(val) < 2000) {
                          backgroundColor = 'var(--fc-fill-alert)';
                        }
                        if (Math.abs(val) < 1000) {
                          backgroundColor = 'var(--fc-fill-success)';
                        }
                        if (record.target_up === 0) {
                          backgroundColor = 'rgb(var(--fc-fill-5-rgb) / 0.6)';
                        }
                        return (
                          <div style={{ minWidth }}>
                            <Space size={8} align='start'>
                              <div className='w-[4px] h-[16px] rounded relative top-[2px]' style={{ backgroundColor }} />
                              <div
                                className={classNames({
                                  'text-soft': record.target_up === 0,
                                  'text-title': record.target_up !== 0,
                                })}
                              >
                                {timeFormatter(val, 'milliseconds', 2)?.text}
                              </div>
                            </Space>
                          </div>
                        );
                      },
                    },
                    {
                      dataIndex: 'remote_addr',
                      title: (
                        <Space>
                          {t('remote_addr')}
                          <Tooltip title={t('remote_addr_tip')}>
                            <QuestionCircleOutlined />
                          </Tooltip>
                        </Space>
                      ),
                      render: (val, record: Item) => {
                        if (record.collection) return ct('not_applicable');
                        const minWidth = getTextWidth(t('remote_addr')) + 24;
                        return (
                          <div
                            style={{ minWidth }}
                            className={classNames({
                              'text-soft': record.target_up === 0,
                              'text-title': record.target_up !== 0,
                            })}
                          >
                            {val}
                          </div>
                        );
                      },
                    },
                    {
                      dataIndex: 'note',
                      title: t('note'),
                      render: (val) => {
                        const minWidth = getTextWidth(t('note')) + 24;
                        const maxWidth = 100;
                        const displayVal = val ?? '-';
                        return (
                          <Tooltip title={displayVal === '-' ? undefined : displayVal}>
                            <div
                              style={{ minWidth, maxWidth }}
                              className={classNames('truncate', {
                                'text-soft': displayVal === '-',
                              })}
                            >
                              {displayVal}
                            </div>
                          </Tooltip>
                        );
                      },
                    },
                  ],
            ) as any[]
          }
        />}
      </div>
      <TargetMetaDrawer
        ident={metaDrawerIdent}
        drawerOnly
        drawerOpen={metaDrawerOpen}
        defaultActiveTab={metaDrawerTab}
        onDrawerOpenChange={(open) => {
          setMetaDrawerOpen(open);
          if (!open) setMetaDrawerIdent('');
        }}
        extraTabs={
          // 概览 / 拓扑 / 采集配置：一台机器的三件事各占一个页签。
          // 「在跟谁说话」和「配了什么采集」过去一个在别的抽屉里、一个是死胡同里的链接，
          // 现在收在同一个抽屉里，切页签就能来回看。
          // 开源构建下这两个组件都解析成空，所以那边给空数组，抽屉照旧不套 Tabs
          IS_PLUS && metaDrawerIdent
            ? [
                {
                  key: 'topology',
                  label: t('host_topology'),
                  children: <HostTopoDrawerTab ident={metaDrawerIdent} height='calc(100vh - 220px)' />,
                },
                {
                  key: 'collects',
                  label: t('collects_tab'),
                  children: <CollectsPanel ident={metaDrawerIdent} />,
                },
              ]
            : []
        }
      />
      {installVisible && installMeta && (
        <InstallCategraf
          meta={installMeta}
          onClose={(detected) => {
            setInstallVisible(false);
            // 只有确实检测到新机器才刷新，避免随手打开又关闭时无谓地重拉列表
            if (detected) setRefreshFlag(_.uniqueId('refreshFlag_'));
          }}
          detectedExtra={
            // 机器刚上报是用户动机最高的时刻，这里接力到「套大盘 → 开告警 → 配通知 → 验证送达」，
            // 而不是只给一个「配置采集」入口
            <NextStepsCard
              onCollect={installMeta.collect ? () => setCollectVisible(true) : undefined}
              onBeforeAction={() => {
                // 先关掉安装弹窗再开动作弹窗：否则 useTargetArrival 会在遮罩下继续轮询
                setInstallVisible(false);
                setRefreshFlag(_.uniqueId('refreshFlag_'));
              }}
            />
          }
        />
      )}
      {collectVisible && installMeta?.collect && (
        <CollectSetup
          meta={installMeta}
          defaultIdents={selectedIdents}
          onClose={() => setCollectVisible(false)}
          verifiedExtra={<NextStepsCard onBeforeAction={() => setCollectVisible(false)} />}
        />
      )}
      {upgradeTargetIdent && (
        <UpgradeAgent
          selectedIdents={[upgradeTargetIdent]}
          visible
          onVisibleChange={(v) => {
            if (!v) setUpgradeTargetIdent(null);
          }}
          onOk={() => {
            setUpgradeTargetIdent(null);
            setRefreshFlag(_.uniqueId('refreshFlag_'));
          }}
        />
      )}
    </>
  );
}
