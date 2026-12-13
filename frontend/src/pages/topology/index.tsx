import React, { Suspense, useContext, useEffect, useRef, useState } from 'react';
import { Alert, Button, Descriptions, Input, Modal, Select, Space, Spin, Table, Tag, message } from 'antd';
import { ApartmentOutlined, CloseOutlined, DownloadOutlined, FullscreenExitOutlined, FullscreenOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { Link, useHistory, useParams } from 'react-router-dom';
import { CommonStateContext } from '@/App';
import PageLayout from '@/components/pageLayout';
import { downloadBlob, errorText } from '@/pages/archiveManagement/services';
import '@/pages/archiveManagement/style.less';
import DiagramDialog from './DiagramDialog';
import ImageViewer from './ImageViewer';
import { categories, categoryLabel, detail, Detail, Diagram, fileBlob, list, remove, retry, Status, timeLabel, topologyPath, Version } from './services';
import './style.less';

const PdfReader = React.lazy(() => import('@/pages/archiveManagement/PdfReader'));

const statusLabels: Record<Status, [string, string]> = {
  ready: ['可查看', 'green'],
  converting: ['转换中', 'processing'],
  needs_preview: ['待补预览', 'gold'],
  failed: ['转换失败', 'red'],
};

function isUnavailable(error: any) {
  return [401, 403, 404].includes(error?.status ?? error?.response?.status);
}

function StatusTag({ status }: { status: Status }) {
  const [label, color] = statusLabels[status];
  return <Tag color={color}>{label}</Tag>;
}

function DiagramList({ canManage }: { canManage: boolean }) {
  const history = useHistory();
  const [result, setResult] = useState<{ list: Diagram[]; total: number }>({ list: [], total: 0 });
  const [query, setQuery] = useState({ page: 1, limit: 20, q: '', site: '', category: '' });
  const [refresh, setRefresh] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [creating, setCreating] = useState(false);

  useEffect(() => {
    let active = true;
    let timer: number | undefined;
    const params = new URLSearchParams(Object.entries(query).map(([key, value]) => [key, String(value)]));
    async function load() {
      try {
        const next = await list(params);
        if (!active) return;
        setResult(next);
        setError('');
        if (next.list.some((diagram) => diagram.latest_status === 'converting')) timer = window.setTimeout(load, 2500);
      } catch (e) {
        if (!active) return;
        if (isUnavailable(e)) setResult({ list: [], total: 0 });
        setError(errorText(e));
      } finally {
        if (active) setLoading(false);
      }
    }
    setLoading(true);
    load();
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [query, refresh]);

  return (
    <PageLayout
      title='拓扑图'
      icon={<ApartmentOutlined />}
      rightArea={
        canManage && (
          <Button type='primary' icon={<PlusOutlined />} onClick={() => setCreating(true)}>
            上传拓扑图
          </Button>
        )
      }
    >
      <div className='topology-content'>
        <Space wrap>
          <Input.Search placeholder='搜索图纸名称' aria-label='搜索图纸名称' allowClear onSearch={(q) => setQuery((old) => ({ ...old, q, page: 1 }))} />
          <Input.Search placeholder='按院区筛选' aria-label='按院区筛选' allowClear onSearch={(site) => setQuery((old) => ({ ...old, site, page: 1 }))} />
          <Select
            placeholder='图纸类型'
            aria-label='图纸类型'
            allowClear
            options={categories}
            style={{ minWidth: 140 }}
            onChange={(category) => setQuery((old) => ({ ...old, category: category || '', page: 1 }))}
          />
          <Button icon={<ReloadOutlined />} onClick={() => setRefresh((n) => n + 1)}>
            刷新
          </Button>
        </Space>
        {error && <Alert type='error' message={error} showIcon />}
        <Table<Diagram>
          rowKey='id'
          loading={loading}
          dataSource={result.list}
          pagination={{
            current: query.page,
            pageSize: query.limit,
            total: result.total,
            showSizeChanger: true,
            onChange: (page, limit) => setQuery((old) => ({ ...old, page: limit === old.limit ? page : 1, limit })),
          }}
          columns={[
            { title: '名称', dataIndex: 'title', render: (title, row) => <Link to={`${topologyPath}/${row.id}`}>{title}</Link> },
            { title: '院区', dataIndex: 'site', render: (site) => site || '—' },
            { title: '类型', dataIndex: 'category', render: categoryLabel },
            {
              title: '预览状态',
              render: (_, row) => (
                <Space>
                  {row.current_version_id !== 0 && row.latest_status !== 'ready' && <StatusTag status='ready' />}
                  <StatusTag status={row.latest_status} />
                </Space>
              ),
            },
            { title: '更新人', dataIndex: 'updated_by' },
            { title: '更新时间', dataIndex: 'updated_at', render: timeLabel },
          ]}
        />
      </div>
      {creating && <DiagramDialog mode='create' onClose={() => setCreating(false)} onSaved={(version) => history.push(`${topologyPath}/${version!.diagram_id}`)} />}
    </PageLayout>
  );
}

function Preview({
  version,
  label,
  downloading,
  onDownload,
  onClose,
}: {
  version: Version;
  label: React.ReactNode;
  downloading: boolean;
  onDownload: () => void;
  onClose: () => void;
}) {
  const frame = useRef<HTMLElement>(null);
  const [nativeFullscreen, setNativeFullscreen] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const fullscreen = nativeFullscreen || expanded;
  const fullscreenLabel = fullscreen ? '退出全屏' : '全屏查看';

  useEffect(() => {
    const syncFullscreen = () => setNativeFullscreen(document.fullscreenElement === frame.current);
    document.addEventListener('fullscreenchange', syncFullscreen);
    return () => document.removeEventListener('fullscreenchange', syncFullscreen);
  }, []);

  useEffect(() => {
    if (!expanded) return;
    const escape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setExpanded(false);
    };
    document.addEventListener('keydown', escape);
    return () => document.removeEventListener('keydown', escape);
  }, [expanded]);

  async function toggleFullscreen() {
    if (nativeFullscreen) {
      await document.exitFullscreen();
    } else if (expanded) {
      setExpanded(false);
    } else if (frame.current?.requestFullscreen) {
      try {
        await frame.current.requestFullscreen();
      } catch {
        setExpanded(true);
      }
    } else {
      setExpanded(true);
    }
  }
  const [blob, setBlob] = useState<Blob>();
  const [error, setError] = useState('');
  useEffect(() => {
    let active = true;
    fileBlob(version, 'preview').then(
      (file) => {
        if (active) setBlob(file);
      },
      (e) => {
        if (active) setError(errorText(e));
      },
    );
    return () => {
      active = false;
    };
  }, [version.id]);
  const actions = (
    <div className='topology-preview-actions'>
      <Button size='small' type='text' icon={<DownloadOutlined />} loading={downloading} aria-label='下载原件' title='下载原件' onClick={onDownload} />
      <Button
        size='small'
        type='text'
        icon={fullscreen ? <FullscreenExitOutlined /> : <FullscreenOutlined />}
        aria-label={fullscreenLabel}
        title={fullscreenLabel}
        onClick={toggleFullscreen}
      />
      <Button size='small' type='text' icon={<CloseOutlined />} aria-label='收起预览' title='收起预览' onClick={onClose} />
    </div>
  );
  const placeholder = (
    <>
      <div className='topology-preview-toolbar'>
        {label}
        {actions}
      </div>
      <div className='topology-preview-placeholder'>{error ? <Alert type='error' message={error} showIcon /> : <Spin />}</div>
    </>
  );

  return (
    <section ref={frame} className={expanded ? 'topology-preview topology-preview-expanded' : 'topology-preview'} aria-label='图纸阅读区'>
      {!blob ? (
        placeholder
      ) : version.preview.mime === 'application/pdf' ? (
        <Suspense fallback={placeholder}>
          <PdfReader blob={blob} topology={{ label, actions }} />
        </Suspense>
      ) : (
        <ImageViewer blob={blob} filename={version.preview.name} label={label} actions={actions} />
      )}
    </section>
  );
}

function DiagramDetail({ id, canManage }: { id: number; canManage: boolean }) {
  const history = useHistory();
  const [data, setData] = useState<Detail>();
  const [error, setError] = useState('');
  const [page, setPage] = useState(1);
  const [refresh, setRefresh] = useState(0);
  const [selected, setSelected] = useState<Version>();
  const [dialog, setDialog] = useState<'edit' | 'version' | Version>();
  const [working, setWorking] = useState<number>();
  const current = data?.current_version_id;
  const previewAnchor = useRef<HTMLDivElement>(null);
  const historyHeading = useRef<HTMLHeadingElement>(null);

  function closePreview() {
    setSelected(undefined);
    requestAnimationFrame(() => historyHeading.current?.focus());
  }

  useEffect(() => {
    if (!selected) return;
    previewAnchor.current?.scrollIntoView({ block: 'start' });
    previewAnchor.current?.focus({ preventScroll: true });
  }, [selected]);

  useEffect(() => {
    let active = true;
    let timer: number | undefined;
    async function load() {
      try {
        const next = await detail(id, page);
        if (!active) return;
        setData(next);
        setError('');
        if (next.latest_status === 'converting' || next.versions.some((version) => version.status === 'converting')) timer = window.setTimeout(load, 2000);
      } catch (e) {
        if (!active) return;
        if (isUnavailable(e)) {
          setData(undefined);
          setSelected(undefined);
        }
        setError(errorText(e));
      }
    }
    load();
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [id, page, refresh]);

  function reload() {
    setRefresh((n) => n + 1);
  }

  async function download(version: Version) {
    setWorking(version.id);
    try {
      await downloadBlob(await fileBlob(version, 'original'), version.source.name);
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setWorking(undefined);
    }
  }

  async function retryConversion(version: Version) {
    setWorking(version.id);
    try {
      await retry(version);
      reload();
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setWorking(undefined);
    }
  }

  function deleteDiagram() {
    if (!data) return;
    Modal.confirm({
      title: `移除「${data.title}」？`,
      content: '图纸将从列表中移除，已有文件与版本会保留在服务器。',
      async onOk() {
        try {
          await remove(data!);
          history.push(topologyPath);
        } catch (e) {
          message.error(errorText(e));
          throw e;
        }
      },
    });
  }

  return (
    <PageLayout title={data?.title || '拓扑图'} icon={<ApartmentOutlined />} showBack backPath={topologyPath}>
      <div className='topology-content topology-detail'>
        {error && (
          <Alert
            type='error'
            message={error}
            showIcon
            action={
              <Button size='small' onClick={reload}>
                刷新
              </Button>
            }
          />
        )}
        {!data && !error && <Spin />}
        {data && (
          <>
            <div className='topology-detail-summary'>
              <Descriptions className='topology-detail-info' size='small' column={{ xs: 1, sm: 2, md: 3 }}>
                <Descriptions.Item label='院区'>{data.site || '—'}</Descriptions.Item>
                <Descriptions.Item label='类型'>{categoryLabel(data.category)}</Descriptions.Item>
                <Descriptions.Item label='更新时间'>{timeLabel(data.updated_at)}</Descriptions.Item>
                {data.description && (
                  <Descriptions.Item label='说明' span={3}>
                    {data.description}
                  </Descriptions.Item>
                )}
              </Descriptions>
              {canManage && (
                <div className='topology-detail-actions' role='group' aria-label='图纸管理'>
                  <Button onClick={() => setDialog('edit')}>编辑信息</Button>
                  <Button danger onClick={deleteDiagram}>
                    移除图纸
                  </Button>
                  <Button type='primary' icon={<PlusOutlined />} onClick={() => setDialog('version')}>
                    上传新版本
                  </Button>
                </div>
              )}
            </div>
            {selected ? (
              <div id='topology-version-preview' className='topology-preview-anchor' ref={previewAnchor} tabIndex={-1}>
                <Preview
                  key={selected.id}
                  version={selected}
                  downloading={working === selected.id}
                  onDownload={() => download(selected)}
                  onClose={closePreview}
                  label={
                    <div className='topology-preview-label'>
                      <strong>查看版本 v{selected.sequence}</strong>
                      {current === selected.id ? (
                        <Tag>当前版</Tag>
                      ) : data.current ? (
                        <Button size='small' type='link' onClick={() => setSelected(data.current || undefined)}>
                          查看当前版
                        </Button>
                      ) : null}
                    </div>
                  }
                />
              </div>
            ) : (
              <>
                {!current && <Alert type='info' showIcon message={data.latest_status === 'converting' ? '正在生成在线预览。' : '暂时没有可在线查看的版本。'} />}
                <h3 ref={historyHeading} tabIndex={-1}>
                  版本历史
                </h3>
                <Table<Version>
                  rowKey='id'
                  size='small'
                  dataSource={data.versions}
                  pagination={{ current: page, pageSize: 20, total: data.total, showSizeChanger: false, onChange: setPage }}
                  columns={[
                    {
                      title: '版本',
                      render: (_, version) => (
                        <Space>
                          v{version.sequence}
                          {current === version.id && <Tag color='blue'>当前版</Tag>}
                        </Space>
                      ),
                    },
                    { title: '原件', render: (_, version) => version.source.name },
                    { title: '预览状态', render: (_, version) => <StatusTag status={version.status} /> },
                    { title: '上传人', dataIndex: 'created_by' },
                    { title: '上传时间', dataIndex: 'created_at', render: timeLabel },
                    {
                      title: '操作',
                      render: (_, version) => (
                        <Space wrap size={4}>
                          {version.status === 'ready' && (
                            <Button type='link' onClick={() => setSelected(version)}>
                              在线查看
                            </Button>
                          )}
                          <Button type='link' loading={working === version.id} onClick={() => download(version)}>
                            下载原件
                          </Button>
                          {canManage && version.status !== 'ready' && (
                            <Button type='link' onClick={() => setDialog(version)}>
                              补传预览
                            </Button>
                          )}
                          {canManage && version.status === 'failed' && (
                            <Button type='link' disabled={working === version.id} onClick={() => retryConversion(version)}>
                              重试转换
                            </Button>
                          )}
                        </Space>
                      ),
                    },
                  ]}
                />
              </>
            )}
          </>
        )}
      </div>
      {data && dialog && (
        <DiagramDialog
          mode={typeof dialog === 'string' ? dialog : 'preview'}
          diagram={data}
          version={typeof dialog === 'object' ? dialog : undefined}
          onClose={() => setDialog(undefined)}
          onSaved={() => {
            setDialog(undefined);
            if (page === 1) reload();
            else setPage(1);
          }}
        />
      )}
    </PageLayout>
  );
}

export default function Topology() {
  const { perms, profile } = useContext(CommonStateContext);
  const { id } = useParams<{ id?: string }>();
  const canManage = !!(profile?.roles?.includes('Admin') || perms?.includes('/targets/topology/manage'));
  return id ? <DiagramDetail key={id} id={Number(id)} canManage={canManage} /> : <DiagramList canManage={canManage} />;
}
