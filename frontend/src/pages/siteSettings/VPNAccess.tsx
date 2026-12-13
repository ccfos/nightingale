import React, { useContext, useEffect, useState } from 'react';
import { Alert, Button, Card, Descriptions, Form, Input, Popconfirm, Space, Spin, Switch, Tag, Typography } from 'antd';
import { useTranslation } from 'react-i18next';
import { CommonStateContext } from '@/App';
import { managedSiteSession } from '@/utils/managedSite';
import { RequestMethod } from '@/store/common';
import request from '@/utils/request';

type Status = {
  configured?: boolean;
  enabled: boolean;
  state: string;
  siteId?: string;
  siteName?: string;
  customerName?: string;
  tunnelAddress?: string;
  server?: string;
  protocol?: string;
  expiresAt?: string;
  problem?: string;
};

export default function VPNAccess() {
  const { t } = useTranslation('siteInfo');
  const { profile } = useContext(CommonStateContext);
  const [form] = Form.useForm<{ code: string }>();
  const [status, setStatus] = useState<Status>();
  const [toggling, setToggling] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState('');
  const [testing, setTesting] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [testResult, setTestResult] = useState<Status>();
  const visible = profile?.admin && !managedSiteSession;

  useEffect(() => {
    if (!visible || deleting || toggling) return;
    let active = true;
    const load = () =>
      request('/api/n9e/site-vpn/status', { method: RequestMethod.Get, silence: true })
        .then(({ dat }: { dat: Status }) => {
          if (active) setStatus(dat);
        })
        .catch(() => {
          if (active) {
            setStatus({ configured: true, enabled: true, state: 'unavailable', problem: 'connector_unavailable' });
          }
        });
    load();
    const timer = window.setInterval(load, 5000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [visible, deleting, toggling]);

  if (!visible) return null;
  if (!status) return <Spin />;

  const testConnection = async () => {
    setTesting(true);
    setTestResult(undefined);
    try {
      const { dat }: { dat: Status } = await request('/api/n9e/site-vpn/test', { method: RequestMethod.Post, silence: true });
      setStatus(dat);
      setTestResult(dat);
    } catch {
      setTestResult({ enabled: true, state: 'unavailable' });
    } finally {
      setTesting(false);
    }
  };

  const deleteConnection = async () => {
    setDeleting(true);
    setFailure('');
    setTestResult(undefined);
    try {
      const { dat }: { dat: Status } = await request('/api/n9e/site-vpn/connection', { method: RequestMethod.Delete, silence: true });
      setStatus(dat);
      form.resetFields();
    } catch (error) {
      const reason = (error as { message?: string } | undefined)?.message;
      setFailure(reason || 'delete_failed');
    } finally {
      setDeleting(false);
    }
  };

  return (
    <Card>
      <Space direction='vertical' style={{ width: '100%' }}>
        <Space>
          <Typography.Text>{t('vpn.enable')}</Typography.Text>
          <Switch
            aria-label={t('vpn.enable')}
            checked={status.enabled}
            loading={toggling}
            disabled={!status.configured || busy || testing || deleting || status.state === 'unavailable'}
            onChange={async (enabled) => {
              setToggling(true);
              setFailure('');
              setTestResult(undefined);
              try {
                const { dat }: { dat: Status } = await request('/api/n9e/site-vpn/enabled', {
                  method: RequestMethod.Put, data: { enabled }, silence: true,
                });
                setStatus(dat);
              } catch (error) {
                setFailure((error as { message?: string } | undefined)?.message || 'toggle_failed');
              } finally {
                setToggling(false);
              }
            }}
          />
        </Space>
        {!status.configured && <Alert type='info' showIcon message={t('vpn.notConfigured')} />}
        {status.configured && !status.enabled && <Alert type='info' showIcon message={t('vpn.disabled')} />}
        <Space wrap>
          <Tag color={status.state === 'connected' ? 'success' : 'default'}>{t(`vpn.state.${status.state}`, { defaultValue: t('vpn.state.unavailable') })}</Tag>
          {status.server && <Typography.Text>{t('vpn.server')} {status.server} ({status.protocol?.toUpperCase()})</Typography.Text>}
          {status.expiresAt && <span>{t('vpn.expiresAt', { time: new Date(status.expiresAt).toLocaleString() })}</span>}
        </Space>
        {status.siteId && (
          <Descriptions size='small' column={{ xs: 1, sm: 2, md: 3 }}>
            <Descriptions.Item label={t('vpn.customerName')}>{status.customerName || t('vpn.siteNameMissing')}</Descriptions.Item>
            {status.siteName && <Descriptions.Item label={t('vpn.siteName')}>{status.siteName}</Descriptions.Item>}
            <Descriptions.Item label={t('vpn.tunnelAddress')}>{status.tunnelAddress || '—'}</Descriptions.Item>
            <Descriptions.Item label={t('vpn.siteId')}>{status.siteId}</Descriptions.Item>
          </Descriptions>
        )}
        {(failure || status.problem) && (
          <Alert type='warning' showIcon message={t(`vpn.problem.${failure || status.problem}`, { defaultValue: t('vpn.problem.enrollment_rejected') })} />
        )}
        <Typography.Text type='secondary'>{t('vpn.description')}</Typography.Text>
        <Form
          form={form}
          layout='inline'
          onFinish={async ({ code }) => {
            setBusy(true);
            setFailure('');
            setTestResult(undefined);
            try {
              const result = await request('/api/n9e/site-vpn/pair', {
                method: RequestMethod.Post,
                data: { code: code.trim() },
                silence: true,
              });
              setStatus(result.dat);
              form.resetFields();
            } catch (error) {
              const reason = (error as { message?: string } | undefined)?.message;
              setFailure(reason || 'enrollment_rejected');
            } finally {
              setBusy(false);
            }
          }}
        >
          <Form.Item name='code' label={t('vpn.code')} rules={[{ required: true, whitespace: true, message: t('vpn.problem.invalid_code') }]}>
            <Input.Password autoComplete='off' disabled={!status.enabled || toggling} />
          </Form.Item>
          <Button type='primary' htmlType='submit' loading={busy} disabled={!status.enabled || toggling || testing || deleting || status.state === 'unavailable'}>
            {t('vpn.pair')}
          </Button>
        </Form>
        <Space wrap>
          <Button loading={testing} disabled={!status.enabled || toggling || busy || deleting || !status.siteId || status.state === 'unavailable'} onClick={testConnection}>
            {t('vpn.test')}
          </Button>
          {(status.siteId || status.problem === 'storage_error') && (
            <Popconfirm
              title={t('vpn.deleteConfirm')}
              okText={t('vpn.delete')}
              cancelText={t('common:btn.cancel')}
              okButtonProps={{ danger: true }}
              onConfirm={deleteConnection}
              disabled={toggling || busy || testing || deleting}
            >
              <Button danger loading={deleting} disabled={toggling || busy || testing}>
                {t('vpn.delete')}
              </Button>
            </Popconfirm>
          )}
        </Space>
        {testResult && (
          <Alert
            showIcon
            type={testResult.state === 'connected' ? 'success' : 'error'}
            message={
              testResult.state === 'connected'
                ? t('vpn.testOK')
                : t(`vpn.state.${testResult.state}`, { defaultValue: t('vpn.testFailed') })
            }
          />
        )}
      </Space>
    </Card>
  );
}
