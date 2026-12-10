import { expect, test } from '@playwright/test';
import type { APIRequestContext, Page } from '@playwright/test';
import { readFile } from 'node:fs/promises';

let counter = 0;
const unique = () => `college_${Date.now()}_${++counter}`;

async function sender(page: Page, nickname: string) {
  await page.goto('/');
  await page.getByRole('button', { name: /^Поделиться/ }).click();
  await page.getByLabel('Ваш никнейм').fill(nickname);
}

async function setupDirect(request: APIRequestContext, base: string, override: object = {}) {
  const text = 'sample from Playwright';
  const create = await request.post('/api/transfers', {
    headers: { Origin: base }, data: { nickname: unique(), kind: 'text', size: Buffer.byteLength(text), ...override },
  });
  expect(create.status()).toBe(201);
  const owner = await create.json();
  const upload = await request.put(`/api/transfers/${owner.id}/content`, {
    headers: { Origin: base, Authorization: `Bearer ${owner.owner}`, 'Content-Type': 'application/octet-stream' },
    data: Buffer.from(text),
  });
  expect(upload.status()).toBe(200);
  return { owner, result: await upload.json(), text };
}

async function discard(request: APIRequestContext, base: string, owner: { id: string; owner: string }) {
  await request.delete(`/api/transfers/${owner.id}`, { headers: { Origin: base, Authorization: `Bearer ${owner.owner}` } });
}

test('two browsers transfer a scanned file using the six-digit code', async ({ browser, page }) => {
  const nickname = unique();
  const contents = 'College transfer — example\n';
  await sender(page, nickname);
  await page.getByText('Настройки передачи').click();
  const autoApprove = page.getByRole('checkbox', { name: 'Автоподтверждение' });
  await expect(autoApprove).toBeChecked();
  await autoApprove.uncheck();
  await page.locator('input[type=file]').setInputFiles({ name: 'Доклад.txt', mimeType: 'text/plain', buffer: Buffer.from(contents) });
  await page.getByRole('button', { name: 'Поделиться', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Передача готова' })).toBeVisible();
  const code = (await page.locator('.digits').textContent())!.replace(' ', '');
  expect(code).toMatch(/^\d{6}$/);
  await page.getByRole('button', { name: 'Скрыть код' }).click();
  await expect(page.locator('.digits')).toHaveText('••• •••');
  await page.getByRole('button', { name: 'Показать код' }).click();
  await expect(page.locator('.digits')).toHaveText(code.slice(0, 3) + ' ' + code.slice(3));

  const other = await browser.newContext();
  try {
    const recipient = await other.newPage();
    await recipient.goto(new URL('/', page.url()).href);
    await recipient.getByRole('button', { name: /^Принять/ }).click();
    await expect(recipient.getByLabel('Шестизначный код')).toBeFocused();
    await recipient.getByLabel('Никнейм отправителя').fill(nickname.toUpperCase());
    await recipient.getByLabel('Ваш никнейм (по желанию)').fill('test_receiver');
    await recipient.evaluate(() => {
      const form = document.querySelector('.receive-panel')!;
      new MutationObserver(() => {
        if (form.getAttribute('data-code-feedback') === 'valid') document.body.dataset.validCodeObserved = 'true';
      }).observe(form, { attributes: true, attributeFilter: ['data-code-feedback'] });
    });
    await recipient.getByLabel('Шестизначный код').fill(code.slice(0, 3) + '-' + code.slice(3));
    await expect(recipient.getByRole('heading', { name: 'Ждём разрешения' })).toBeVisible();
    await expect(recipient.locator('body')).toHaveAttribute('data-valid-code-observed', 'true');
    await expect(recipient.getByRole('link', { name: 'Скачать файл' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Разрешить передачу' }).click();
    await expect(recipient.getByRole('heading', { name: 'Доклад.txt' })).toBeVisible();
    const [download] = await Promise.all([
      recipient.waitForEvent('download'),
      recipient.getByRole('link', { name: 'Скачать файл' }).click(),
    ]);
    expect(download.suggestedFilename()).toBe('Доклад.txt');
    expect(await readFile(await download.path(), 'utf8')).toBe(contents);
    await expect(page.getByRole('heading', { name: 'Кто получил файл' })).toBeVisible();
    await expect(page.getByText('test_receiver', { exact: true })).toBeVisible();
    await expect(page.locator('.activity')).toContainText(/\/(24|48)/);
    await recipient.getByRole('button', { name: 'Завершить сеанс' }).click();
    await expect(recipient.getByRole('heading', { name: /Файлы и текст/ })).toBeVisible();
  } finally { await other.close(); }

  await page.getByText('Управление передачей').click();
  await page.getByRole('button', { name: 'Удалить', exact: true }).click();
  await page.getByRole('button', { name: 'Да, удалить' }).click();
  await expect(page.getByRole('heading', { name: /Файлы и текст/ })).toBeVisible();
});

test('direct short link keeps password protection and displays text literally', async ({ page, request, baseURL }) => {
  const base = baseURL!;
  const nickname = unique();
  const secret = 'a separate password';
  const contents = 'Первая строка\n  const name = "тест";\n<em>literal markup</em>';
  await sender(page, nickname);
  await page.getByRole('button', { name: 'Текст', exact: true }).click();
  await page.getByLabel('Текст, ссылка или код').fill(contents);
  await page.getByText('Настройки передачи').click();
  await page.getByLabel('Пароль', { exact: true }).fill(secret);
  await page.getByRole('checkbox', { name: 'Автоподтверждение' }).check();
  const [created, ready] = await Promise.all([
    page.waitForResponse((response) => response.url().endsWith('/api/transfers') && response.request().method() === 'POST'),
    page.waitForResponse((response) => response.url().endsWith('/content') && response.request().method() === 'PUT'),
    page.getByRole('button', { name: 'Поделиться', exact: true }).click(),
  ]);
  const result = await ready.json();
  const owner = await created.json();
  try {
    await page.getByRole('button', { name: 'QR-код' }).click();
    await expect(page.getByRole('img', { name: 'QR-код прямой ссылки' })).toHaveAttribute('src', /^data:image\/png/);
    expect(result.link).toMatch(/^[A-Za-z0-9_-]{8}$/);
    await expect(page.getByText(`${base}/${result.link}`, { exact: true })).toBeVisible();
    await page.goto(`${base}/${result.link}`);
    await expect(page.getByRole('heading', { name: 'Введите пароль' })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe('/');
    await page.getByLabel('Пароль отправителя').fill('wrong password');
    await page.getByRole('button', { name: 'Принять', exact: true }).click();
    await expect(page.getByRole('alert')).toContainText('Пароль не подошёл');
    await page.getByLabel('Пароль отправителя').fill(secret);
    await page.getByRole('button', { name: 'Принять', exact: true }).click();
    await page.getByRole('button', { name: 'Открыть текст' }).click();
    expect(await page.getByLabel('Полученный текст').textContent()).toBe(contents);
    await expect(page.getByLabel('Полученный текст').locator('em')).toHaveCount(0);
  } finally { await discard(request, base, owner); }
});

test('two existing recipient sessions cannot both claim a single-use transfer', async ({ playwright, request, baseURL }) => {
  const base = baseURL!;
  const { owner, result } = await setupDirect(request, base, { maxClaims: 1 });
  const a = await playwright.request.newContext({ baseURL: base, extraHTTPHeaders: { Origin: base } });
  const b = await playwright.request.newContext({ baseURL: base, extraHTTPHeaders: { Origin: base } });
  try {
    const links = await Promise.all([a, b].map((client) => client.post('/api/receive', { data: { link: result.link } })));
    expect(links.map((r) => r.status())).toEqual([200, 200]);
    const read = (client: APIRequestContext) => client.post(`/api/receive/${owner.id}/text`, { data: {} });
    const claims = await Promise.all([read(a), read(b)]);
    expect(claims.map((r) => r.status()).sort()).toEqual([200, 410]);
    const winner = claims[0].ok() ? a : b;
    expect((await read(winner)).ok()).toBeTruthy();
    const revoke = await request.post(`/api/transfers/${owner.id}/manage`, {
      headers: { Origin: base, Authorization: `Bearer ${owner.owner}` }, data: { action: 'revoke' },
    });
    expect(revoke.ok()).toBeTruthy();
    expect((await read(winner)).status()).toBe(404);
  } finally {
    await Promise.all([a.dispose(), b.dispose()]);
    await discard(request, base, owner);
  }
});

test('invalid code gives a useful error and no cross-origin creation', async ({ page, request }) => {
  await page.goto('/');
  await page.getByRole('button', { name: /^Принять/ }).click();
  await page.getByLabel('Никнейм отправителя').fill(unique());
  const autoCheck = page.waitForResponse(response => response.url().endsWith('/api/receive') && response.status() === 404);
  const codeField = page.getByLabel('Шестизначный код');
  await codeField.fill('000000');
  await autoCheck;
  await expect(codeField).toHaveValue('000000');
  await expect(page.getByRole('alert')).toHaveCount(0);
  await page.getByRole('button', { name: 'Принять', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('Передача не найдена');
  await expect(codeField).toHaveValue('');
  await expect(codeField).toHaveAttribute('aria-invalid', 'true');
  await expect(codeField).toBeFocused();
  const response = await request.post('/api/transfers', { data: {} });
  expect(response.status()).toBe(403);
});

test('mobile layout, keyboard focus, language and theme', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 800 });
  await page.goto('/');
  await expect(page.getByRole('button', { name: /^Поделиться/ })).toBeVisible();
  await expect(page.getByRole('button', { name: /^Принять/ })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.getByRole('button', { name: 'Switch to English' }).click();
  await expect(page.getByRole('heading', { name: /Files and text/ })).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.getByRole('button', { name: 'Light theme' }).click();
  await page.reload();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
});

test('snow respects reduced motion and the About page opens directly', async ({ browser, page }) => {
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Снег' })).toHaveCount(0);
  await expect(page.locator('.snow-layer')).toBeVisible();
  await page.getByRole('link', { name: 'О проекте' }).click();
  await expect(page).toHaveURL(/\/about$/);
  await expect(page.getByRole('heading', { name: 'О проекте' })).toBeVisible();

  const reduced = await browser.newContext({ reducedMotion: 'reduce' });
  try {
    const still = await reduced.newPage();
    await still.goto(new URL('/', page.url()).href);
    await expect(still.locator('.snow-layer')).toBeHidden();
  } finally { await reduced.close(); }
});

test('server sets guest expiry when ready and rejects longer durations', async ({ request, baseURL }) => {
  const base = baseURL!;
  const invalid = await request.post('/api/transfers', {
    headers: { Origin: base }, data: { nickname: unique(), kind: 'text', size: 12, minutes: 60 },
  });
  expect(invalid.status()).toBe(400);
  const started = Date.now();
  const { owner, result } = await setupDirect(request, base);
  try {
    const expiry = Date.parse(result.transfer.expires);
    expect(expiry).toBeGreaterThanOrEqual(started + 58_000);
    expect(expiry).toBeLessThanOrEqual(Date.now() + 62_000);
  } finally { await discard(request, base, owner); }
});

test('a pending session cannot read text, and owner approval only grants its assigned session', async ({ playwright, request, baseURL }) => {
  const base = baseURL!;
  const { owner, result, text } = await setupDirect(request, base, { autoApprove: false });
  const a = await playwright.request.newContext({ baseURL: base, extraHTTPHeaders: { Origin: base } });
  const b = await playwright.request.newContext({ baseURL: base, extraHTTPHeaders: { Origin: base } });
  try {
    for (const [client, recipient] of [[a, 'guest_one'], [b, 'guest_two']] as const) {
      const open = await client.post('/api/receive', { data: { link: result.link, recipient } });
      expect(await open.json()).toEqual({ id: owner.id, expires: result.transfer.expires, pending: true });
      const read = await client.post(`/api/receive/${owner.id}/text`, { data: {} });
      expect(read.status()).toBe(403);
      expect(await read.json()).toEqual({ error: 'approval_required' });
    }
    const events = await fetch(`${base}/api/transfers/${owner.id}/events`, { headers: { Authorization: `Bearer ${owner.owner}` } });
    const stream = events.body!.getReader();
    let snapshot: { approvals: { id: string; recipient: string }[] };
    try {
      let event = '';
      const decoder = new TextDecoder();
      while (!event.includes('\n\n')) {
        const part = await stream.read();
        if (part.done) throw new Error('Owner event stream ended');
        event += decoder.decode(part.value, { stream: true });
      }
      snapshot = JSON.parse(event.split('\n\n')[0].slice('data: '.length));
    } finally { await stream.cancel(); }
    const approvalId = snapshot.approvals.find(item => item.recipient === 'guest_one')!.id;
    const management = `/api/transfers/${owner.id}/manage`;
    const approve = { action: 'approve', request: approvalId };
    expect((await a.post(management, { data: approve })).status()).toBe(404);
    const headers = { Origin: base, Authorization: `Bearer ${owner.owner}` };
    expect((await request.post(management, { headers, data: approve })).ok()).toBeTruthy();
    expect((await a.get(`/api/receive/${owner.id}/status`)).ok()).toBeTruthy();
    expect(await (await a.post(`/api/receive/${owner.id}/text`, { data: {} })).json()).toEqual({ text });
    expect((await b.post(`/api/receive/${owner.id}/text`, { data: {} })).status()).toBe(403);

    expect((await request.post(management, { headers, data: { action: 'approval-mode', autoApprove: true } })).ok()).toBeTruthy();
    expect(await (await b.post(`/api/receive/${owner.id}/text`, { data: {} })).json()).toEqual({ text });
  } finally {
    await Promise.all([a.dispose(), b.dispose()]);
    await discard(request, base, owner);
  }
});
