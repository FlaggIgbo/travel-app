import { expect, test } from '@playwright/test';

const RATE_LIMIT_BODY = (retryAfter: number) =>
  JSON.stringify({ error: 'Too many requests', retryAfter });

test.describe('Rate limit client feedback', () => {
  test('flight search shows 429 retry time and does not auto-retry', async ({ page }) => {
    let calls = 0;
    await page.route('**/api/llm/flights/search', async (route) => {
      calls++;
      await route.fulfill({
        status: 429,
        contentType: 'application/json',
        headers: { 'Retry-After': '42' },
        body: RATE_LIMIT_BODY(42),
      });
    });

    // Search is gated on FlightClaw; mock a connected status so the search fires.
    await page.route('**/api/auth/flightclaw/status**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ connected: true, status: 'connected' }),
      })
    );

    await page.goto('/');
    await expect(page.locator('.fc-status-pill.connected')).toBeVisible();
    await page.locator('.prompt-chip').first().click();
    await expect(page.locator('.error-banner')).toContainText(
      'Too many requests. Try again in 42 seconds'
    );
    await page.waitForTimeout(300);
    expect(calls).toBe(1);
  });

  test('flight search surfaces 503 when the cache/limiter store is unavailable', async ({ page }) => {
    await page.route('**/api/auth/flightclaw/status**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ connected: true, status: 'connected' }),
      })
    );
    let calls = 0;
    await page.route('**/api/llm/flights/search', async (route) => {
      calls++;
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        headers: { 'Retry-After': '5' },
        body: JSON.stringify({ error: 'Rate limit or cache temporarily unavailable', retryAfter: 5 }),
      });
    });

    await page.goto('/');
    await expect(page.locator('.fc-status-pill.connected')).toBeVisible();
    await page.locator('.prompt-chip').first().click();
    await expect(page.locator('.error-banner')).toContainText(
      'Search is temporarily unavailable. Try again in 5 seconds'
    );
    expect(calls).toBe(1);
  });

  test('flight lookup shows 429 retry time and does not auto-retry', async ({ page }) => {
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    await page.locator('button.preset', { hasText: 'Alex Rivers (Seeded)' }).click();
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');
    await expect(page.locator('header.bookings-header')).toBeVisible();

    await page.locator('header.bookings-header .action-btn-primary', { hasText: '+ Add Reservation' }).click();
    await expect(page.locator('.modal-card')).toBeVisible();

    let calls = 0;
    await page.route('**/api/flights/lookup**', async (route) => {
      calls++;
      await route.fulfill({
        status: 429,
        contentType: 'application/json',
        headers: { 'Retry-After': '17' },
        body: RATE_LIMIT_BODY(17),
      });
    });

    const lookupInput = page.locator('.flight-lookup-row input[type="text"]').first();
    await lookupInput.fill('DL 112');
    await lookupInput.press('Enter');
    await expect(page.locator('.lookup-error').first()).toContainText(
      'Too many requests. Try again in 17 seconds'
    );
    const afterFirstRequest = calls;
    expect(afterFirstRequest).toBe(1);
    await page.waitForTimeout(300);
    expect(calls).toBe(afterFirstRequest);
  });

  test('confirmation PDF upload shows 429 retry time and does not auto-retry', async ({ page }) => {
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    await page.fill('#f-name', 'Rate Limit PDF User');
    await page.fill('#f-email', `ratelimit.pdf.${Date.now()}@example.com`);
    await page.fill('#f-id', `google-ratelimit-pdf-${Date.now()}`);
    await page.check('#f-verified');
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');

    await page.locator('header.bookings-header .action-btn-primary', { hasText: '+ Add Reservation' }).click();
    await expect(page.locator('.modal-card')).toBeVisible();

    let calls = 0;
    await page.route('**/api/bookings/parse-confirmation', async (route) => {
      calls++;
      await route.fulfill({
        status: 429,
        contentType: 'application/json',
        headers: { 'Retry-After': '9' },
        body: RATE_LIMIT_BODY(9),
      });
    });

    await page.locator('.pdf-file-input').setInputFiles({
      name: 'confirmation.pdf',
      mimeType: 'application/pdf',
      buffer: Buffer.from('%PDF-1.4\n%%EOF\n'),
    });
    await page.locator('.btn-pdf-autofill').click();
    await expect(page.locator('.pdf-status-err')).toContainText(
      'Too many requests. Try again in 9 seconds'
    );
    await page.waitForTimeout(300);
    expect(calls).toBe(1);
  });
});
