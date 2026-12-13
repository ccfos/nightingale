import { basePrefix } from './basePrefix';

export const loginEntryPath = `${basePrefix}/login`;

export function loginReturnPath(value: unknown): string {
  const fallback = `${basePrefix}/`;
  if (typeof value !== 'string' || !value.startsWith('/') || value.startsWith('//') || /[\u0000-\u0020\u007f\\]/.test(value)) {
    return fallback;
  }

  const url = new URL(value, window.location.origin);
  if (url.origin !== window.location.origin || url.pathname.startsWith('//')) {
    return fallback;
  }
  const hasPrefix = url.pathname === basePrefix || url.pathname.startsWith(`${basePrefix}/`);
  return `${hasPrefix ? '' : basePrefix}${url.pathname}${url.search}${url.hash}`;
}
