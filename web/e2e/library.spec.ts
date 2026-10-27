import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import type { APIRequestContext, Page } from '@playwright/test';
import { randomUUID } from 'node:crypto';

const token = process.env.AXIOMDAM_TOKEN;
if (!token) throw new Error('AXIOMDAM_TOKEN must be configured for browser tests');
const authorization = { Authorization: `Bearer ${token}` };

async function signIn(page: Page) {
  await page.goto('/');
  await page.getByLabel('Access key', { exact: true }).fill(token!);
  await page.getByRole('button', { name: 'Open library', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'All assets', exact: true })).toBeVisible();
}

async function picture(page: Page, name: string, color = '#426e61'): Promise<Buffer> {
  const data = await page.evaluate(({ name, color }) => {
    const canvas = document.createElement('canvas');
    canvas.width = 1200;
    canvas.height = 900;
    const context = canvas.getContext('2d')!;
    context.fillStyle = color;
    context.fillRect(0, 0, 1200, 900);
    context.fillStyle = '#d8e4dd';
    context.fillRect(90, 85, 540, 540);
    context.fillStyle = '#d58d73';
    context.beginPath();
    context.arc(815, 400, 220, 0, Math.PI * 2);
    context.fill();
    context.fillStyle = '#fff';
    context.font = '28px sans-serif';
    context.fillText(name, 90, 780);
    return canvas.toDataURL('image/png').split(',')[1];
  }, { name, color });
  return Buffer.from(data, 'base64');
}

async function noOverflow(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true);
  const overflowingDialogs = await page.locator('dialog[open]').evaluateAll((dialogs) => dialogs.filter((dialog) => dialog.scrollWidth > dialog.clientWidth + 1).length);
  expect(overflowingDialogs).toBe(0);
}

async function accessible(page: Page) {
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa']).analyze();
  expect(result.violations.map((violation) => ({ id: violation.id, impact: violation.impact, nodes: violation.nodes.map((node) => node.target) }))).toEqual([]);
}

async function cleanup(request: APIRequestContext, ids: string[], collectionID?: string) {
  for (const id of ids) await request.delete(`/api/assets/${id}`, { headers: authorization }).catch(() => undefined);
  if (collectionID) await request.delete(`/api/collections/${collectionID}`, { headers: authorization }).catch(() => undefined);
}

test('storage capacity warning and settings remain accessible', async ({ page }, testInfo) => {
  await page.route('**/api/library', async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.storage = { total_bytes: 1024 ** 3, available_bytes: 100 * 1024 ** 2, used_percent: 90.2, available_inodes: 10000, state: 'critical' };
    await route.fulfill({ response, json: body });
  });
  await signIn(page);
  await expect(page.getByRole('alert').filter({ hasText: 'Storage critical' })).toBeVisible();
  await expect(page.getByText(/New uploads are paused/)).toBeVisible();
  await noOverflow(page);
  await accessible(page);
  if (testInfo.project.name === 'mobile') await page.getByRole('button', { name: 'Open navigation', exact: true }).click();
  await page.getByRole('button', { name: 'Library settings', exact: true }).click();
  await expect(page.getByText('Disk available', { exact: true })).toBeVisible();
  await expect(page.getByText('critical', { exact: true })).toBeVisible();
  await noOverflow(page);
  await accessible(page);
  await page.screenshot({ path: testInfo.outputPath('storage-capacity.png'), fullPage: true });
});

test('custom metadata filters compose with bounded field facets', async ({ page, request }, testInfo) => {
  const prefix = `Field facets ${randomUUID().slice(0, 8)}`;
  const ids: string[] = [];
  try {
    await signIn(page);
    for (const [title, metadata] of [
      [`${prefix} A`, { author: 'Studio', license: 'Owned' }],
      [`${prefix} B`, { author: 'Studio', license: 'CC-BY' }],
      [`${prefix} C`, { author: 'Independent', license: 'Owned' }],
    ] as const) {
      const content = await picture(page, title);
      const response = await request.post('/api/assets', { headers: authorization, multipart: {
        file: { name: `${title}.png`, mimeType: 'image/png', buffer: content },
      } });
      expect(response.status()).toBe(201);
      const imported = await response.json();
      ids.push(imported.asset.id);
      const updated = await request.patch(`/api/assets/${imported.asset.id}`, { headers: authorization, data: {
        title, description: '', tags: [], fields: metadata, favorite: false,
      } });
      expect(updated.status()).toBe(200);
    }
    await page.reload();
    await page.getByRole('searchbox', { name: 'Search assets' }).fill(prefix);
    await expect(page.locator('.asset-card')).toHaveCount(3);
    await page.getByRole('button', { name: 'Fields', exact: true }).click();
    await page.getByRole('button', { name: 'Add field filter', exact: true }).click();
    await page.getByRole('combobox', { name: 'Custom field author', exact: true }).selectOption('author');
    await page.getByRole('combobox', { name: 'Value for author', exact: true }).selectOption('Studio');
    await expect(page.locator('.asset-card')).toHaveCount(2);
    await page.getByRole('button', { name: 'Add field filter', exact: true }).click();
    await page.getByRole('combobox', { name: 'Custom field license', exact: true }).selectOption('license');
    await page.getByRole('combobox', { name: 'Value for license', exact: true }).selectOption('Owned');
    await expect(page.locator('.asset-card')).toHaveCount(1);
    await noOverflow(page);
    await accessible(page);
    await page.screenshot({ path: testInfo.outputPath('field-facets.png'), fullPage: true });
    await page.getByRole('button', { name: `Remove field filter author`, exact: true }).click();
    await expect(page.locator('.asset-card')).toHaveCount(2);
    const invalid = await request.get(`/api/assets?${new URLSearchParams([['field.author', 'one'], ['field.author', 'two']])}`, { headers: authorization });
    expect(invalid.status()).toBe(400);
  } finally { await cleanup(request, ids); }
});

test('asset relationships support both directions, errors and unlinking', async ({ page, request }, testInfo) => {
  const suffix = randomUUID().slice(0, 8);
  const sourceTitle = `Relation source ${suffix}`;
  const exportTitle = `Relation export ${suffix}`;
  const ids: string[] = [];
  try {
    await signIn(page);
    for (const title of [sourceTitle, exportTitle]) {
      const content = await picture(page, title);
      const response = await request.post('/api/assets', { headers: authorization, multipart: {
        file: { name: `${title}.png`, mimeType: 'image/png', buffer: content },
      } });
      expect(response.status()).toBe(201);
      ids.push((await response.json()).asset.id);
    }
    await page.reload();
    await page.getByRole('searchbox', { name: 'Search assets' }).fill(exportTitle);
    await page.getByRole('button', { name: `Open ${exportTitle}`, exact: true }).click();
    await page.getByRole('tab', { name: 'Relations', exact: true }).click();
    await page.getByRole('searchbox', { name: 'Search assets to relate' }).fill(sourceTitle);
    await page.getByRole('combobox', { name: 'Target asset', exact: true }).selectOption(ids[0]);
    await page.getByRole('button', { name: 'Add relationship', exact: true }).click();
    await expect(page.locator('.relation-list').getByText('Derived from', { exact: true })).toBeVisible();
    await page.getByRole('combobox', { name: 'Target asset', exact: true }).selectOption(ids[0]);
    await page.getByRole('button', { name: 'Add relationship', exact: true }).click();
    await expect(page.getByRole('alert').filter({ hasText: 'This relationship already exists' })).toBeVisible();
    await page.getByLabel('Relationship', { exact: true }).selectOption('used_in');
    await page.getByRole('button', { name: 'Add relationship', exact: true }).click();
    await expect(page.locator('.relation-list').getByText('Used in', { exact: true })).toBeVisible();
    await noOverflow(page);
    await accessible(page);
    await page.screenshot({ path: testInfo.outputPath('relationships.png'), fullPage: true });
    await page.getByRole('tab', { name: 'Details', exact: true }).click();
    await page.getByLabel('Description', { exact: true }).fill('Unsaved relationship navigation check');
    await page.getByRole('tab', { name: 'Relations', exact: true }).click();
    await page.getByRole('button', { name: `Open related asset ${sourceTitle}`, exact: true }).first().click();
    await expect(page.getByRole('alert').filter({ hasText: 'Save your changes before opening another asset' })).toBeVisible();
    await expect(page.getByRole('heading', { name: exportTitle, exact: true })).toBeVisible();
    await page.getByRole('tab', { name: 'Details', exact: true }).click();
    await page.getByRole('button', { name: 'Save changes', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Save changes', exact: true })).toBeDisabled();
    await page.getByRole('tab', { name: 'Relations', exact: true }).click();
    await page.getByRole('button', { name: `Open related asset ${sourceTitle}`, exact: true }).first().click();
    await expect(page.getByRole('heading', { name: sourceTitle, exact: true })).toBeVisible();
    await page.getByRole('tab', { name: 'Relations', exact: true }).click();
    await expect(page.locator('.relation-list').getByText('Source for', { exact: true })).toBeVisible();
    await expect(page.locator('.relation-list').getByText('Uses', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: `Remove relationship with ${exportTitle}`, exact: true }).first().click();
    await expect(page.locator('.relation-list > li')).toHaveCount(1);
    await page.getByRole('button', { name: `Remove relationship with ${exportTitle}`, exact: true }).click();
    await expect(page.getByText('No relationships', { exact: true })).toBeVisible();
  } finally { await cleanup(request, ids); }
});

test('upload, deduplicate, edit, version, share, revoke, trash and restore', async ({ page, request, browser }, testInfo) => {
  const name = `Studio study ${randomUUID().slice(0, 8)}`;
  const title = `${name} revised`;
  const ids: string[] = [];
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));
  let collectionID: string | undefined;
  let publicContext;
  try {
    await signIn(page);
    await noOverflow(page);
    const content = await picture(page, name);
    await page.getByRole('button', { name: 'Upload files', exact: true }).click();
    const uploadResponse = page.waitForResponse((response) => new URL(response.url()).pathname === '/api/assets' && response.request().method() === 'POST');
    await page.getByLabel('Choose files to upload').setInputFiles({ name: `${name}.png`, mimeType: 'image/png', buffer: content });
    const imported = await (await uploadResponse).json();
    ids.push(imported.asset.id);
    await expect(page.getByText('1 of 1 imported', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Done', exact: true }).click();
    await page.getByRole('searchbox', { name: 'Search assets' }).fill(name);
    await expect(page.getByRole('button', { name: `Open ${name}`, exact: true })).toBeVisible();
    await expect(page.locator('.asset-card')).toHaveCount(1);
    const thumbnail = page.getByRole('button', { name: `Open ${name}`, exact: true }).getByRole('img');
    await expect(thumbnail).toBeVisible();
    expect(await thumbnail.evaluate((image) => (image as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);
    await page.screenshot({ path: testInfo.outputPath('library.png'), fullPage: true });
    await noOverflow(page);
    await accessible(page);

    await page.getByRole('button', { name: 'Upload files', exact: true }).click();
    await page.getByLabel('Choose files to upload').setInputFiles({ name: 'renamed.png', mimeType: 'image/png', buffer: content });
    await expect(page.getByText('Already in library', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Done', exact: true }).click();
    await page.getByRole('button', { name: `Open ${name}`, exact: true }).click();
    await page.getByLabel('Title', { exact: true }).fill(title);
    await page.getByLabel('Description', { exact: true }).fill('A private campaign reference');
    await page.getByPlaceholder('Add a tag').fill('campaign');
    await page.getByRole('button', { name: 'Add tag', exact: true }).click();
    await page.getByRole('checkbox', { name: 'Favorite', exact: true }).check();
    await page.getByRole('button', { name: 'Add custom field', exact: true }).click();
    await page.getByLabel('Field name', { exact: true }).fill('author');
    await page.getByLabel('Value for author', { exact: true }).fill('Studio');
    await page.getByRole('button', { name: 'Save changes', exact: true }).click();
    await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath('details.png'), fullPage: true });
    await noOverflow(page);
    await accessible(page);
    await page.getByRole('tab', { name: /Versions/ }).click();
    const nextContent = await picture(page, name, '#354f70');
    const chooserPromise = page.waitForEvent('filechooser');
    await page.getByRole('button', { name: 'New version', exact: true }).click();
    await (await chooserPromise).setFiles({ name: `${name}-v2.png`, mimeType: 'image/png', buffer: nextContent });
    await expect(page.getByText(`${name}-v2.png`, { exact: true })).toBeVisible();
    await expect(page.getByRole('tab', { name: 'Versions (2)', exact: true })).toBeVisible();
    const original = await request.get(`/api/assets/${ids[0]}/versions/${imported.asset.current_version.id}/file`, { headers: authorization });
    expect(await original.body()).toEqual(content);
    await page.getByRole('tab', { name: 'Sharing', exact: true }).click();
    await page.getByRole('button', { name: 'Create link', exact: true }).click();
    const link = await page.getByLabel('Share link', { exact: true }).inputValue();
    expect(new URL(link).pathname).toMatch(/^\/s\/.+/);
    publicContext = await browser.newContext({ viewport: page.viewportSize()! });
    const sharedPage = await publicContext.newPage();
    await sharedPage.goto(link);
    await expect(sharedPage.getByRole('heading', { name: title, exact: true })).toBeVisible();
    await expect(sharedPage.getByText('SHARED ASSET / VERSION 2', { exact: true })).toBeVisible();
    await noOverflow(sharedPage);
    await accessible(sharedPage);
    await sharedPage.screenshot({ path: testInfo.outputPath('shared.png'), fullPage: true });
    const publicFile = await publicContext.request.get(link.replace('/s/', '/api/public/shares/') + '/file?download=1');
    expect(await publicFile.body()).toEqual(nextContent);
    await page.getByRole('button', { name: 'Revoke', exact: true }).click();
    await expect(page.getByText('Revoked', { exact: true })).toBeVisible();
    await sharedPage.reload();
    await expect(sharedPage.getByRole('heading', { name: 'Link unavailable', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Move asset to trash', exact: true }).click();
    await page.getByRole('button', { name: 'Move to trash', exact: true }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    if (testInfo.project.name === 'mobile') await page.getByRole('button', { name: 'Open navigation', exact: true }).click();
    await page.getByRole('button', { name: /^Trash\s*\d/ }).click();
    await page.getByRole('searchbox', { name: 'Search assets' }).fill(name);
    await page.getByRole('button', { name: `Open ${title}`, exact: true }).click();
    await page.getByRole('button', { name: 'Restore asset', exact: true }).click();
    await expect(page.getByText('In trash', { exact: true })).toHaveCount(0);
    await page.getByRole('button', { name: 'Close dialog', exact: true }).click();
    expect(errors).toEqual([]);
  } finally {
    await publicContext?.close();
    await cleanup(request, ids, collectionID);
  }
});

test('collection, list view, bulk membership and empty search', async ({ page, request }, testInfo) => {
  const name = `Collection ${randomUUID().slice(0, 8)}`;
  const assetName = `Reference ${randomUUID().slice(0, 8)}`;
  const ids: string[] = [];
  let collectionID: string | undefined;
  try {
    await signIn(page);
    const image = await picture(page, assetName, '#764845');
    const body = await request.post('/api/assets', { headers: authorization, multipart: { file: { name: `${assetName}.png`, mimeType: 'image/png', buffer: image } } });
    const imported = await body.json();
    ids.push(imported.asset.id);
    await page.reload();
    if (testInfo.project.name === 'mobile') await page.getByRole('button', { name: 'Open navigation', exact: true }).click();
    await page.getByRole('button', { name: 'Create collection', exact: true }).click();
    await page.getByLabel('Collection name', { exact: true }).fill(name);
    const created = page.waitForResponse((response) => response.url().endsWith('/api/collections') && response.request().method() === 'POST');
    await page.getByRole('dialog').getByRole('button', { name: 'Create collection', exact: true }).click();
    collectionID = (await (await created).json()).id;
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
    if (testInfo.project.name === 'mobile') await page.getByRole('button', { name: 'Open navigation', exact: true }).click();
    await page.getByRole('button', { name: /^All assets\s*\d/ }).click();
    await expect(page.getByRole('heading', { name: 'All assets', exact: true })).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search assets' }).fill(assetName);
    await page.getByRole('checkbox', { name: `Select ${assetName}`, exact: true }).check();
    await page.getByRole('button', { name: 'Add to collection', exact: true }).click();
    await page.getByRole('dialog').getByRole('combobox').selectOption(collectionID!);
    await page.getByRole('button', { name: 'Add assets', exact: true }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await page.getByRole('button', { name: 'List view', exact: true }).click();
    await expect(page.getByRole('button', { name: new RegExp(assetName) }).first()).toBeVisible();
    await noOverflow(page);
    await page.screenshot({ path: testInfo.outputPath('list.png'), fullPage: true });
    await page.getByRole('searchbox', { name: 'Search assets' }).fill('no-match-' + randomUUID());
    await expect(page.getByRole('heading', { name: 'No matching assets', exact: true })).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath('empty-search.png'), fullPage: true });
    await noOverflow(page);
    await accessible(page);
  } finally { await cleanup(request, ids, collectionID); }
});