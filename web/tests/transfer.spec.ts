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
  await page.locator('input[type=file]').setInputFiles({ name: 'Доклад.txt', mimeType: 'text/plain', buffer: Buffer.from(contents) });
  await page.getByRole('button', { name: 'Поделиться', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Передача готова' })).toBeVisible();
  await expect(page.getByText('Угроз не обнаружено')).toBeVisible();
  const code = (await page.locator('.digits').textContent())!.replace(' ', '');
  expect(code).toMatch(/^\d{6}$/);

  const other = await browser.newContext();
  try {
    const recipient = await other.newPage();
    await recipient.goto(new URL('/', page.url()).href);
    await recipient.getByRole('button', { name: /^Принять/ }).click();
    await expect(recipient.getByLabel('Шестизначный код')).toBeFocused();
    await recipient.getByLabel('Никнейм отправителя').fill(nickname.toUpperCase());
    await recipient.getByLabel('Шестизначный код').fill(code.slice(0, 3) + '-' + code.slice(3));
    await recipient.getByRole('button', { name: 'Принять', exact: true }).click();
    await expect(recipient.getByRole('heading', { name: 'Доклад.txt' })).toBeVisible();
    const [download] = await Promise.all([
      recipient.waitForEvent('download'),
      recipient.getByRole('link', { name: 'Скачать файл' }).click(),
    ]);
    expect(download.suggestedFilename()).toBe('Доклад.txt');
    expect(await readFile(await download.path(), 'utf8')).toBe(contents);
    await page.getByText('История активности').click();
    await expect(page.getByText('Сервер закончил отправку файла')).toBeVisible();
    await recipient.getByRole('button', { name: 'Завершить сеанс' }).click();
    await expect(recipient.getByRole('heading', { name: /Файлы и текст/ })).toBeVisible();
  } finally { await other.close(); }

  await page.getByText('Управление передачей').click();
  await page.getByRole('button', { name: 'Удалить', exact: true }).click();
  await page.getByRole('button', { name: 'Да, удалить' }).click();
  await expect(page.getByRole('heading', { name: /Файлы и текст/ })).toBeVisible();
});

test('direct link uses fragment, password, and displays text literally', async ({ page, request, baseURL }) => {
  const base = baseURL!;
  const nickname = unique();
  const secret = 'a separate password';
  const contents = 'Первая строка\n  const name = "тест";\n<em>literal markup</em>';
  await sender(page, nickname);
  await page.getByRole('button', { name: 'Текст', exact: true }).click();
  await page.getByLabel('Текст, ссылка или код').fill(contents);
  await page.getByText('Настройки передачи').click();
  await page.getByLabel('Пароль', { exact: true }).fill(secret);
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
    await page.goto(`${base}/#r=${result.link}`);
    await expect(page.getByRole('heading', { name: 'Введите пароль' })).toBeVisible();
    expect(new URL(page.url()).hash).toBe('');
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
  await page.getByLabel('Шестизначный код').fill('000000');
  await page.getByRole('button', { name: 'Принять', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('Передача не найдена');
  const response = await request.post('/api/transfers', { data: {} });
  expect(response.status()).toBe(403);
});

test('mobile layout, keyboard focus, language and theme', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto('/');
  await expect(page.getByRole('button', { name: /^Поделиться/ })).toBeVisible();
  await expect(page.getByRole('button', { name: /^Принять/ })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  await page.getByRole('button', { name: 'Switch to English' }).click();
  await expect(page.getByRole('heading', { name: /Files and text/ })).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.getByRole('button', { name: 'Light theme' }).click();
  await page.reload();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
});
