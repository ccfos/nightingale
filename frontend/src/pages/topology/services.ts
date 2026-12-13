import request from '@/utils/request';

export const topologyPath = '/targets/topology';
export const categories = [
  { value: 'network', label: '网络拓扑' },
  { value: 'server', label: '服务器拓扑' },
  { value: 'logical', label: '逻辑拓扑' },
  { value: 'other', label: '其他' },
];
export const categoryLabel = (key: string) => categories.find((category) => category.value === key)?.label || key;

export type Status = 'ready' | 'converting' | 'needs_preview' | 'failed';
export type Metadata = { title: string; site?: string; category: string; description?: string };
export type Diagram = Metadata & {
  id: number;
  revision: number;
  updated_at: number;
  updated_by: string;
  latest_version_id: number;
  latest_status: Status;
  current_version_id: number;
};
type DiagramFile = { name: string; mime: string; size: number; sha256: string };
export type Version = {
  id: number;
  diagram_id: number;
  sequence: number;
  source: DiagramFile;
  preview: DiagramFile;
  status: Status;
  created_at: number;
  created_by: string;
};
export type Detail = Diagram & { versions: Version[]; total: number; current: Version | null };

const base = '/api/n9e/topology';
async function api<T>(path: string, method = 'GET', data?: FormData | Record<string, unknown>) {
  const result = await request(base + path, {
    method,
    data,
    ...(data instanceof FormData ? { requestType: 'form' } : {}),
    silence: true,
  });
  if (!result || result.err !== '') throw new Error(result?.err || '请求失败');
  return result.dat as T;
}

export const list = (query: URLSearchParams) => api<{ list: Diagram[]; total: number }>(`?${query}`);
export const detail = (id: number, page: number) => api<Detail>(`/${id}?page=${page}`);
export function upload(data: FormData, diagram?: Diagram) {
  if (diagram) data.set('revision', String(diagram.revision));
  return api<Version>(diagram ? `/${diagram.id}/versions` : '', 'POST', data);
}
export const update = (diagram: Diagram, metadata: Metadata) => api<void>(`/${diagram.id}`, 'PUT', { ...metadata, revision: diagram.revision });
export const remove = (diagram: Diagram) => api<void>(`/${diagram.id}?revision=${diagram.revision}`, 'DELETE');
export const attachPreview = (version: Version, data: FormData) => api<void>(`/${version.diagram_id}/versions/${version.id}/preview`, 'POST', data);
export const retry = (version: Version) => api<void>(`/${version.diagram_id}/versions/${version.id}/retry`, 'POST');
export const fileBlob = (version: Version, kind: 'preview' | 'original') =>
  request(base + `/${version.diagram_id}/versions/${version.id}/${kind}`, { responseType: 'blob', silence: true }) as Promise<Blob>;
export const timeLabel = (time: number) => new Date(time).toLocaleString();
