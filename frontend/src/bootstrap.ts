import { basePrefix } from './utils/basePrefix';

function loadLegacyScript(path: string) {
  return new Promise<void>((resolve) => {
    const script = document.createElement('script');
    script.src = basePrefix + path;
    script.onload = () => resolve();
    script.onerror = () => resolve();
    document.head.append(script);
  });
}

async function boot() {
  const path = window.location.pathname.replace(/\/$/, '');
  const useFullApp = import.meta.env.MODE === 'advanced' || import.meta.env.VITE_IS_PRO === 'true' || import.meta.env.VITE_IS_ENT === 'true';
  if (!useFullApp && path === `${basePrefix}/login`) {
    const { mountLogin } = await import('./loginEntry');
    await mountLogin();
    return;
  }

  // These globals are only used by the dashboard, chart and SQL features.
  const [{ mountApp }] = await Promise.all([import('./main'), loadLegacyScript('/js/node-sql-parser@4.10.0_umd_mysql.umd.js'), loadLegacyScript('/js/placement.min.js')]);
  mountApp();

  if (!import.meta.env.VITE_IS_PRO) {
    void loadLegacyScript('/js/widget.js');
  }
}

void boot().catch((error) => {
  const loading = document.getElementById('app-loading');
  if (loading) loading.dataset.state = 'failed';
  console.error('Page startup failed', error);
});
