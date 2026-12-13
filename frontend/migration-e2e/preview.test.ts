import { readFileSync } from 'node:fs';
import { test, expect } from '@playwright/test';

test.beforeAll(async ({ request }) => {
  const response = await request.get('/__preview/info');
  expect(response.ok()).toBe(true);
  const info = await response.json();
  expect(info.role).toBe('development');
  expect(info.ready).toBe(true);
  expect(info.buildId).toBe(process.env.N9E_E2E_BUILD_ID);
  expect(info.frontend.kind).toBe('in-tree');
});

test('anonymous API access is rejected', async ({ request }) => {
  const response = await request.get('/api/n9e/self/profile');
  expect(response.status()).toBe(401);
});

test('production UI rejects a bad password, signs in and survives route reloads', async ({ page }, testInfo) => {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('response', (response) => {
    const url = new URL(response.url());
    if (url.origin === new URL(process.env.N9E_E2E_BASE_URL!).origin && response.status() >= 400
        && !url.pathname.includes('/auth/login')) {
      errors.push(`${response.status()} ${url.pathname}`);
    }
  });
  const credentials = JSON.parse(readFileSync(process.env.N9E_E2E_CREDENTIALS_FILE!, 'utf8'));
  await page.goto('/login?admin');
  await page.locator('#username').fill(credentials.username);
  await page.locator('#password').fill('migration-deliberately-invalid-password');
  const rejected = page.waitForResponse((r) => r.url().includes('/auth/login') && r.request().method() === 'POST');
  await page.locator('button.ant-btn-primary').click();
  const failure = await (await rejected).json();
  expect(Boolean(failure.err)).toBe(true);
  await expect(page.locator('.ops-login-error')).toBeVisible();
  await expect(page).toHaveURL(/\/login/);

  let releaseProfile!: () => void;
  const profilePending = new Promise<void>((resolve) => {
    releaseProfile = resolve;
  });
  await page.route(
    '**/api/n9e/self/profile',
    async (route) => {
      await profilePending;
      await route.continue();
    },
    { times: 1 },
  );

  await page.locator('#password').fill(credentials.password);
  const accepted = page.waitForResponse((r) => r.url().includes('/auth/login') && r.request().method() === 'POST');
  const loader = page.locator('#app-loading');
  try {
    await page.locator('button.ant-btn-primary').click();
    // The app navigates immediately on success; Chromium may discard the response body.
    expect((await accepted).status()).toBe(200);
    await page.waitForURL((url) => !url.pathname.startsWith('/login'));
    const logo = loader.locator('.preloader__logo');
    await expect(logo).toBeVisible();
    await expect.poll(() => logo.evaluate((img) => img instanceof HTMLImageElement && img.naturalWidth > 0)).toBe(true);
    await expect(loader.locator('.preloader__bounce')).toHaveCSS('animation-name', 'preloader-bounce');
    await expect(logo).toHaveCSS('animation-name', 'preloader-squash');
  } finally {
    releaseProfile();
  }
  await expect(loader).toHaveCount(0);
  await expect.poll(() => page.evaluate(() => Boolean(localStorage.getItem('access_token')))).toBe(true);

  for (const route of ['/dashboards', '/alert-rules']) {
    const content = page.locator(route === '/dashboards' ? '.dashboards-v2' : '.alert-rules-list-container');
    const expectReady = async () => {
      await expect(page).toHaveURL((url) => url.pathname === route);
      await expect(page.locator('.preloader')).toHaveCount(0);
      await expect(content).toBeVisible();
      await expect(content).toContainText(/Name|名称/);
      await expect(content.locator('.ant-spin-spinning')).toHaveCount(0);
      await expect(page.locator('#username')).toHaveCount(0);
    };
    await page.goto(route);
    await expectReady();
    await page.reload();
    await expectReady();
  }
  await testInfo.attach('preview-build', {
    body: Buffer.from(JSON.stringify({ buildId: process.env.N9E_E2E_BUILD_ID })),
    contentType: 'application/json',
  });
  await testInfo.attach('authenticated-rules-page', {
    body: await page.screenshot(), contentType: 'image/png',
  });
  expect(errors).toEqual([]);
});

test('expired browser session returns to login', async ({ page, request }) => {
  const branded = (await (await request.get('/login')).text()).includes('id="login-destination"');
  const navigations: string[] = [];
  page.on('request', (request) => {
    if (request.isNavigationRequest()) navigations.push(new URL(request.url()).origin);
  });
  await page.addInitScript(() => {
    // Seed an expired session once; let the application's 401 handler clear it.
    if (!sessionStorage.getItem('migration-expired-session-seeded')) {
      localStorage.setItem('access_token', 'invalid-migration-token');
      sessionStorage.setItem('migration-expired-session-seeded', 'true');
    }
  });
  await page.goto('/dashboards');
  await expect(page).toHaveURL((url) => url.origin === new URL(process.env.N9E_E2E_BASE_URL!).origin && url.pathname === '/login');
  if (branded) {
    await expect(page.locator('#login-destination')).toBeVisible();
    await expect(page.getByRole('link', { name: /本地管理员登录|Local administrator login/ })).toBeVisible();
  } else {
    await expect(page.getByRole('heading', { name: /账号登录|Account login/ })).toBeVisible();
  }
  expect(new Set(navigations)).toEqual(new Set([new URL(process.env.N9E_E2E_BASE_URL!).origin]));
});

test('login services are aligned and unavailable options retain the current service', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('language', 'zh_CN'));
  await page.goto('/login?admin');
  const services = page.getByRole('navigation', { name: '运维系统' });
  const infrastructure = services.getByRole('button', { name: /基础架构运维/ });
  const compute = services.getByRole('button', { name: /算力运维/ });
  const database = services.getByRole('button', { name: /数据库运维/ });

  await expect(services.getByRole('button')).toHaveCount(3);
  const iconOffsets = await services.locator('button').evaluateAll((buttons) =>
    buttons.map((button) => button.querySelector('.ops-login-service-icon')!.getBoundingClientRect().left - button.getBoundingClientRect().left),
  );
  expect(iconOffsets).toHaveLength(3);
  expect(Math.max(...iconOffsets) - Math.min(...iconOffsets)).toBeLessThan(1);

  await compute.click();
  await expect(services.getByRole('status')).toContainText('未开通该运维服务，请联系致腾客服咨询');
  await expect(infrastructure).toHaveAttribute('aria-pressed', 'true');
  await expect(compute).toHaveAttribute('aria-pressed', 'false');

  await page.setViewportSize({ width: 320, height: 480 });
  await database.scrollIntoViewIfNeeded();
  await expect(database).toBeInViewport();
  await database.press('Enter');
  await expect(database).toHaveAttribute('aria-pressed', 'false');
  await expect(services.getByRole('status')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});

test('configured OIDC and local login use their separate real entry points', async ({ page, request }) => {
  const { dat } = await (await request.get('/api/n9e/auth/sso-config')).json();
  test.skip(!dat?.oidcDisplayName, 'This preview has no OIDC provider');
  await page.addInitScript(() => localStorage.setItem('language', 'zh_CN'));
  const handoff = await (await request.get('/login?redirect=%2Fdashboards')).text();
  if (handoff.includes('id="login-destination"')) {
    expect(handoff).not.toContain('/assets/');
    await page.goto('/login?redirect=%2Fdashboards');
    const entrance = new URL(page.url());
    await page.getByRole('link', { name: /本地管理员登录|Local administrator login/ }).click();
    await expect(page.locator('#password')).toBeVisible();
    expect(new URL(page.url()).origin).toBe(entrance.origin);
    expect(new URL(page.url()).searchParams.get('redirect')).toBe('/dashboards');
    await page.getByRole('link', { name: /返回账号登录|Back to account login/ }).click();
    await expect(page).toHaveURL(entrance.href);

    await page.route('**/protocol/openid-connect/auth?**', (route) =>
      route.fulfill({ headers: { 'referrer-policy': 'no-referrer' }, body: 'SSO authorization page' }),
    );
    const requested = page.waitForRequest((req) => new URL(req.url()).pathname.endsWith('/protocol/openid-connect/auth'));
    await page.locator('#login-destination').click();
    const auth = new URL((await requested).url());
    const callback = new URL(auth.searchParams.get('redirect_uri')!);
    expect(auth.searchParams.get('prompt')).toBe('login');
    expect(auth.searchParams.get('response_type')).toBe('code');
    expect(auth.searchParams.get('code_challenge_method')).toBe('S256');
    const cookies = await page.context().cookies(callback.origin);
    expect(cookies.some((cookie) => cookie.name === 'n9e_oidc_browser' && cookie.secure && cookie.httpOnly)).toBe(true);
    return;
  }
  await page.goto('/login?redirect=%2Fdashboards');
  await expect(page.getByRole('button', { name: '使用运维账号登录' })).toBeVisible();
  await expect(page.locator('#password')).toHaveCount(0);

  await page.getByRole('link', { name: /本地管理员登录/ }).click();
  await expect(page.getByRole('heading', { name: '本地管理员登录' })).toBeVisible();
  await expect(page.locator('#password')).toBeVisible();
  expect(new URL(page.url()).searchParams.get('redirect')).toBe('/dashboards');

  await page.getByRole('link', { name: /返回账号登录/ }).click();
  const oidc = page.getByRole('button', { name: '使用运维账号登录' });
  await expect(oidc).toBeVisible();
  await expect(page.locator('#password')).toHaveCount(0);

  const appOrigin = new URL(page.url()).origin;
  await page.route((url) => url.origin !== appOrigin, (route) => route.fulfill({ body: 'SSO authorization page' }));
  const [response, navigation] = await Promise.all([
    page.waitForResponse((res) => new URL(res.url()).pathname === '/api/n9e/auth/redirect'),
    page.waitForRequest((req) => req.isNavigationRequest() && new URL(req.url()).origin !== appOrigin),
    oidc.click(),
  ]);
  expect(response.ok()).toBe(true);
  expect(new URL(response.url()).searchParams.get('redirect')).toBe('/dashboards');
  const destination = new URL(navigation.url());
  expect(destination.searchParams.get('response_type')).toBe('code');
  await page.waitForURL((url) => url.origin === destination.origin && url.pathname === destination.pathname);
});

test('shows a waiting message before the login scripts are available and clears it after loading', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('language', 'zh_CN'));
  await page.clock.install();
  let releaseScripts!: () => void;
  const blocked = new Promise<void>((resolve) => {
    releaseScripts = resolve;
  });
  await page.route('**/assets/*.js', async (route) => {
    await blocked;
    await route.continue();
  });
  const loader = page.locator('#app-loading');
  try {
    await page.goto('/login?admin', { waitUntil: 'commit' });
    await expect(loader.getByText('正在加载页面…')).toBeVisible();
    await expect(page.locator('#username')).toHaveCount(0);
    await page.clock.fastForward(5100);
    await expect(loader.getByText(/网络较慢，页面仍在加载/)).toBeVisible();
    await expect(loader.getByRole('link', { name: '重新加载' })).toBeVisible();
  } finally {
    releaseScripts();
  }

  await expect(page.locator('#username')).toBeVisible();
  await expect(loader).toHaveCount(0);
});

test('a failed login bootstrap offers a reload that recovers the page', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('language', 'zh_CN'));
  let failScripts = true;
  await page.route('**/assets/*.js', (route) => (failScripts ? route.abort('failed') : route.continue()));
  await page.goto('/login?admin');
  const loader = page.locator('#app-loading');
  await expect(loader.getByText('页面加载失败，请重新加载。')).toBeVisible();
  failScripts = false;
  await loader.getByRole('link', { name: '重新加载' }).click();
  await expect(page.locator('#username')).toBeVisible();
  await expect(loader).toHaveCount(0);
});

test('a cold login only loads the sign-in entry and its dependencies', async ({ page }) => {
  const paths: string[] = [];
  page.on('request', (request) => paths.push(new URL(request.url()).pathname));
  await page.goto('/login?admin');
  await expect(page.locator('#username')).toBeVisible();
  await expect(page.locator('#app-loading')).toHaveCount(0);

  for (const file of ['node-sql-parser', 'placement.min.js', 'iconfont.js', 'widget.js']) {
    expect(paths.some((path) => path.includes(file)), file).toBe(false);
  }
  const bytes = await page.evaluate(() =>
    (performance.getEntriesByType('resource') as PerformanceResourceTiming[])
      .filter((resource) => /\.(?:js|css)$/.test(new URL(resource.name).pathname))
      .reduce((sum, resource) => sum + resource.encodedBodySize, 0),
  );
  expect(bytes).toBeGreaterThan(0);
  expect(bytes).toBeLessThan(1024 * 1024);
});

test('local login keeps a complete fallback until artwork is decoded', async ({ page }) => {
  let releaseImage!: () => void;
  const blocked = new Promise<void>((resolve) => {
    releaseImage = resolve;
  });
  await page.route('**/operations-background-*.webp', async (route) => {
    await blocked;
    await route.continue();
  });
  const artwork = page.locator('.ops-login-artwork');
  try {
    await page.goto('/login?admin', { waitUntil: 'domcontentloaded' });
    await expect(page.locator('#username')).toBeVisible();
    await expect(artwork).toBeAttached();
    await expect(artwork).toHaveCSS('visibility', 'hidden');
  } finally {
    releaseImage();
  }
  await expect(artwork).toHaveAttribute('data-ready', 'true');
  await expect(artwork).toBeVisible();
});
