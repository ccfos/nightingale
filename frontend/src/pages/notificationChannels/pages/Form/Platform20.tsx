import React from 'react';
import { Form, Input } from 'antd';
import { useTranslation } from 'react-i18next';

import { NS } from '../../constants';

const config = ['request_config', 'platform20_request_config'];

export default function Platform20() {
  const { t } = useTranslation(NS);
  const form = Form.useFormInstance();
  const requestType = Form.useWatch('request_type', form);
  const enabled = Form.useWatch('enable', form);

  if (requestType !== 'platform20') return null;

  return (
    <>
      <Form.Item name={[...config, 'endpoint']} label={t('platform20.endpoint')} rules={[{ required: !!enabled, whitespace: true }]}>
        <Input placeholder='https://gva.example.com/api/site-control/alerts/ingest' autoComplete='off' />
      </Form.Item>
      <Form.Item name={[...config, 'token']} label={t('platform20.token')} rules={[{ required: !!enabled, whitespace: true }]}>
        <Input.Password autoComplete='new-password' />
      </Form.Item>
    </>
  );
}
