import React, { useEffect, useRef, useState } from 'react';
import { Button } from 'antd';
import { MinusOutlined, PlusOutlined, VerticalAlignMiddleOutlined } from '@ant-design/icons';

const minZoom = 0.01;
const maxZoom = 4;

export default function ImageViewer({ blob, filename, label, actions }: { blob: Blob; filename: string; label: React.ReactNode; actions: React.ReactNode }) {
  const [src, setSrc] = useState('');
  const [image, setImage] = useState({ width: 0, height: 0 });
  const [zoom, setZoom] = useState<number>();
  const [windowSize, setWindowSize] = useState({ width: 0, height: 0 });
  const viewport = useRef<HTMLDivElement>(null);
  const drag = useRef<{ id: number; x: number; y: number; scrollX: number; scrollY: number }>();

  useEffect(() => {
    const url = URL.createObjectURL(blob);
    setSrc(url);
    return () => URL.revokeObjectURL(url);
  }, [blob]);
  useEffect(() => {
    const node = viewport.current!;
    const observer = new ResizeObserver(() => setWindowSize({ width: node.clientWidth, height: node.clientHeight }));
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  const fit = image.width && windowSize.width ? Math.min(1, Math.max(1, windowSize.width - 32) / image.width, Math.max(1, windowSize.height - 32) / image.height) : 1;
  const scale = zoom ?? fit;
  const changeZoom = (value: number) => setZoom(Math.max(minZoom, Math.min(maxZoom, value)));

  return (
    <div className='topology-image'>
      <div className='topology-preview-toolbar'>
        {label}
        <div className='topology-preview-controls'>
          <div className='topology-preview-group' aria-label='缩放'>
            <Button size='small' type='text' icon={<MinusOutlined />} aria-label='缩小图片' title='缩小' disabled={scale <= minZoom} onClick={() => changeZoom(scale / 1.25)} />
            <output className='topology-zoom'>{Math.round(scale * 100)}%</output>
            <Button size='small' type='text' icon={<PlusOutlined />} aria-label='放大图片' title='放大' disabled={scale >= maxZoom} onClick={() => changeZoom(scale * 1.25)} />
            <Button
              size='small'
              type={zoom === undefined ? 'primary' : 'text'}
              icon={<VerticalAlignMiddleOutlined />}
              aria-pressed={zoom === undefined}
              onClick={() => setZoom(undefined)}
            >
              适应窗口
            </Button>
            <Button size='small' type={zoom === 1 ? 'primary' : 'text'} aria-pressed={zoom === 1} onClick={() => setZoom(1)}>
              100%
            </Button>
          </div>
        </div>
        {actions}
      </div>
      <div
        className='topology-image-viewport'
        ref={viewport}
        tabIndex={0}
        role='region'
        aria-label='拓扑图预览'
        onPointerDown={(event) => {
          if (event.pointerType === 'touch' || event.button !== 0) return;
          const node = event.currentTarget;
          drag.current = { id: event.pointerId, x: event.clientX, y: event.clientY, scrollX: node.scrollLeft, scrollY: node.scrollTop };
          node.setPointerCapture(event.pointerId);
        }}
        onPointerMove={(event) => {
          const point = drag.current;
          if (!point || point.id !== event.pointerId) return;
          event.currentTarget.scrollLeft = point.scrollX + point.x - event.clientX;
          event.currentTarget.scrollTop = point.scrollY + point.y - event.clientY;
        }}
        onLostPointerCapture={() => {
          drag.current = undefined;
        }}
      >
        <div className='topology-image-canvas'>
          {src && (
            <img
              src={src}
              alt={filename}
              draggable={false}
              onLoad={(event) => setImage({ width: event.currentTarget.naturalWidth, height: event.currentTarget.naturalHeight })}
              style={image.width ? { width: Math.ceil(image.width * scale) } : { maxWidth: '100%' }}
            />
          )}
        </div>
      </div>
    </div>
  );
}
