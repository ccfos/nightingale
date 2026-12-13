import React, { useState } from 'react';
import { Alert, Form, Input, Modal, Select } from 'antd';
import { errorText } from '@/pages/archiveManagement/services';
import { attachPreview, categories, Diagram, Metadata, update, upload, Version } from './services';

type Props = {
  mode: 'create' | 'version' | 'edit' | 'preview';
  diagram?: Diagram;
  version?: Version;
  onClose: () => void;
  onSaved: (version?: Version) => void;
};

const formats = '.pdf,.png,.jpg,.jpeg';
const maxBytes = 50 * 1024 * 1024;
const titles = { create: '上传拓扑图', version: '上传新版本', edit: '编辑图纸信息', preview: '补传预览' };

export default function DiagramDialog({ mode, diagram, version, onClose, onSaved }: Props) {
  const [base] = useState(diagram);
  const [form] = Form.useForm<Metadata>();
  const [source, setSource] = useState<File>();
  const [preview, setPreview] = useState<File>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const isEdraw = source?.name.toLowerCase().endsWith('.eddx');
  const isVisio = /\.vsdx?$/i.test(source?.name || '');

  async function submit(metadata: Metadata) {
    setError('');
    if (mode !== 'edit' && ((mode === 'preview' && !preview) || (mode !== 'preview' && !source))) {
      setError(mode === 'preview' ? '请选择预览文件' : '请选择原件');
      return;
    }
    if ([source, preview].some((file) => file && file.size > maxBytes)) {
      setError('单个文件不能超过 50 MiB');
      return;
    }
    setBusy(true);
    try {
      if (mode === 'edit' && base) {
        await update(base, metadata);
        onSaved();
        return;
      }
      const data = new FormData();
      if (preview) data.set('preview', preview);
      if (mode === 'preview' && version) {
        await attachPreview(version, data);
        onSaved();
        return;
      }
      if (source) data.set('file', source);
      if (mode === 'create') {
        data.set('title', metadata.title);
        data.set('site', metadata.site || '');
        data.set('category', metadata.category);
        data.set('description', metadata.description || '');
      }
      onSaved(await upload(data, base));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={titles[mode]} visible onCancel={busy ? undefined : onClose} onOk={() => form.submit()} confirmLoading={busy} maskClosable={!busy} closable={!busy}>
      <Form form={form} layout='vertical' initialValues={mode === 'edit' ? base : { category: 'network' }} onFinish={submit} disabled={busy}>
        {error && <Alert type='error' message={error} showIcon className='mb-4' />}
        {mode !== 'edit' && mode !== 'preview' && (
          <Form.Item label='原件' htmlFor='topology-source' required extra='支持 PDF、PNG、JPEG、VSD、VSDX 和 EDDX，单个文件最多 50 MiB。'>
            <Input
              id='topology-source'
              type='file'
              accept={`${formats},.vsd,.vsdx,.eddx`}
              onChange={(event) => {
                const file = event.target.files?.[0];
                setSource(file);
                if (file && mode === 'create' && !form.getFieldValue('title')) form.setFieldsValue({ title: file.name.replace(/\.[^.]+$/, '') });
              }}
            />
          </Form.Item>
        )}
        {(mode === 'create' || mode === 'edit') && (
          <>
            <Form.Item label='名称' name='title' rules={[{ required: true, whitespace: true, message: '请输入图纸名称' }, { max: 255 }]}>
              <Input maxLength={255} />
            </Form.Item>
            <Form.Item label='院区' name='site'>
              <Input maxLength={100} placeholder='例如东院区' />
            </Form.Item>
            <Form.Item label='类型' name='category' rules={[{ required: true }]}>
              <Select options={categories} />
            </Form.Item>
            <Form.Item label='说明' name='description'>
              <Input.TextArea maxLength={2000} rows={2} />
            </Form.Item>
          </>
        )}
        {mode !== 'edit' && (
          <Form.Item
            label='预览件'
            htmlFor='topology-preview'
            required={mode === 'preview'}
            extra={isEdraw ? '选择从亿图导出的 PDF 或图片。也可以先保存原件，随后补传。' : isVisio ? '留空时自动转为 PDF，也可指定已有的 PDF 或图片。' : '支持 PDF、PNG 和 JPEG。'}
          >
            <Input id='topology-preview' type='file' accept={formats} onChange={(event) => setPreview(event.target.files?.[0])} />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}
