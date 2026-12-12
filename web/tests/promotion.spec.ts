import { expect, test } from '@playwright/test';

test('VPN offer follows homepage settings and language', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  const vpnUrl = 'https://t.me/VirtualKKK_Bot';
  let enabled = true;
  await page.route('**/api/config', route => route.fulfill({ json: enabled ? { vpnUrl } : {} }));
  await page.goto('/');
  const offer = page.locator('.vpn-offer');
  await expect(offer).toHaveAccessibleName('5 дней бесплатного VPN');
  await expect(offer).toHaveAttribute('href', vpnUrl);
  await expect(offer).toHaveAttribute('target', '_blank');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.getByRole('button', { name: 'Switch to English' }).click();
  await expect(offer).toHaveAccessibleName('5 days of free VPN');
  await page.getByRole('button', { name: 'Receive', exact: true }).click();
  await expect(offer).toHaveCount(0);
  enabled = false;
  await page.getByRole('button', { name: 'KKK Share' }).click();
  await expect(offer).toHaveCount(0);
});
