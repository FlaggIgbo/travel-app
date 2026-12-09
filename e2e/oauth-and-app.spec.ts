import { expect, test } from '@playwright/test';

test.describe('Travel App E2E — Mock OAuth HTML Flows & Core App', () => {
  test('Google OAuth login flow via mock HTML consent page loads seeded bookings and supports logout', async ({
    page,
    request,
  }) => {
    // 1. Unauthenticated access to /bookings is gated and API returns 401
    const unauthApiRes = await request.get('/api/bookings');
    expect(unauthApiRes.status()).toBe(401);

    await page.goto('/bookings');
    await expect(page.locator('.auth-gate-card')).toBeVisible();
    await expect(page.locator('.auth-gate-card h1')).toContainText('Sign in to Manage Bookings');

    // 2. Click "Continue with Google" -> hits local Mock Google OAuth HTML page
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');

    await expect(page.locator('h1')).toContainText('Continue to Travel App with Google');
    await expect(page.locator('form[action="/api/auth/mock/google/approve"]')).toBeVisible();

    // 3. Select seeded Alex Rivers preset and approve
    await page.locator('button.preset', { hasText: 'Alex Rivers (Seeded)' }).click();
    await expect(page.locator('#f-email')).toHaveValue('alex@travelapp.demo');
    await expect(page.locator('#f-verified')).toBeChecked();

    await page.locator('button.btn-approve').click();

    // 4. Redirected back to /bookings with active session and seeded reservations
    await page.waitForURL('**/bookings');
    await expect(page.locator('.bookings-page')).toBeVisible();
    await expect(page.locator('.user-pill .user-name')).toHaveText('Alex Rivers');
    await expect(page.locator('.booking-card').first()).toBeVisible();

    const meRes = await page.request.get('/api/auth/me');
    expect(meRes.ok()).toBeTruthy();
    const me = await meRes.json();
    expect(me.authenticated).toBe(true);
    expect(me.user.email).toBe('alex@travelapp.demo');

    // 5. Sign out invalidates session and returns to auth gate
    await page.locator('header.top-nav .user-pill').click();
    await page.locator('header.top-nav .account-dropdown .dropdown-item.danger', { hasText: 'Sign Out' }).click();
    await expect(page.locator('.auth-gate-card')).toBeVisible();
    await expect(page.locator('header.top-nav .signin-btn')).toHaveText('Sign In');

    const postLogoutMe = await (await page.request.get('/api/auth/me')).json();
    expect(postLogoutMe.authenticated).toBe(false);
  });

  test('GitHub OAuth login flow via mock HTML page creates isolated user, persists booking, and links Google by verified email', async ({
    page,
  }) => {
    // 1. Open Sign In modal from home navbar and start GitHub OAuth
    await page.goto('/');
    await page.locator('header.top-nav .signin-btn', { hasText: 'Sign In' }).click();
    await expect(page.locator('.auth-modal')).toBeVisible();

    await page.locator('.oauth-btn.oauth-github').click();
    await page.waitForURL('**/api/auth/mock/github/authorize**');
    await expect(page.locator('h1')).toContainText('Continue to Travel App with GitHub');

    // 2. Sign in as a brand-new user via the mock GitHub HTML form
    const uniqueEmail = `jordan.${Date.now()}@example.com`;
    await page.fill('#f-name', 'Jordan Rivera');
    await page.fill('#f-email', uniqueEmail);
    await page.fill('#f-id', String(Math.floor(300000 + Math.random() * 600000)));
    await page.check('#f-verified');
    await page.locator('button.btn-approve').click();

    // 3. New user sees empty user-scoped bookings
    await page.waitForURL('**/bookings');
    await expect(page.locator('.user-pill .user-name')).toHaveText('Jordan Rivera');
    await expect(page.locator('.empty-state')).toBeVisible();

    // 4. Create a reservation through the modal UI
    await page.locator('.empty-state button', { hasText: '+ Add First Reservation' }).click();
    await expect(page.locator('.modal-card')).toBeVisible();
    await page.locator('.modal-form input[placeholder*="DL-88912"]').fill('GH-77421');
    await page.locator('.modal-form input[placeholder*="Delta"]').fill('Amtrak');
    await page.locator('.modal-form input[placeholder*="JFK, NYP"]').fill('NYP');
    await page.locator('.modal-form input[placeholder*="LHR, WAS"]').fill('BOS');
    await page.locator('.modal-form button[type="submit"]').click();

    await expect(page.locator('.booking-card')).toHaveCount(1);
    await expect(page.locator('.booking-card')).toContainText('GH-77421');

    // 5. Sign out and sign in via Mock Google OAuth HTML page with the same verified email
    await page.locator('header.top-nav .user-pill').click();
    await page.locator('header.top-nav .account-dropdown .dropdown-item.danger', { hasText: 'Sign Out' }).click();
    await expect(page.locator('.auth-gate-card')).toBeVisible();

    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    await page.fill('#f-name', 'Jordan Rivera');
    await page.fill('#f-email', uniqueEmail);
    await page.fill('#f-id', `google-sub-${Date.now()}`);
    await page.check('#f-verified');
    await page.locator('button.btn-approve').click();

    // 6. Account linked — same reservation is visible
    await page.waitForURL('**/bookings');
    await expect(page.locator('.booking-card')).toHaveCount(1);
    await expect(page.locator('.booking-card')).toContainText('GH-77421');
  });

  test('4xx OAuth provider errors on mock HTML page show credentials error and block login', async ({
    page,
    context,
  }) => {
    const errorScenarios = [
      {
        label: 'Google 401 Invalid Credentials (token endpoint)',
        provider: 'google' as const,
        buttonText: 'Continue with Google',
        errorTestId: 'mock-error-401',
      },
      {
        label: 'Google 400 Invalid Grant (token endpoint)',
        provider: 'google' as const,
        buttonText: 'Continue with Google',
        errorTestId: 'mock-error-400',
      },
      {
        label: 'GitHub 403 Userinfo Forbidden (userinfo endpoint)',
        provider: 'github' as const,
        buttonText: 'Continue with GitHub',
        errorTestId: 'mock-error-403',
      },
    ];

    for (const scenario of errorScenarios) {
      await test.step(scenario.label, async () => {
        await page.goto('/bookings');
        await expect(page.locator('.auth-gate-card')).toBeVisible();

        // Start OAuth and land on the mock provider HTML consent screen
        await page.locator('.auth-gate-actions button', { hasText: scenario.buttonText }).click();
        await page.waitForURL(`**/api/auth/mock/${scenario.provider}/authorize**`);

        // Trigger the simulated 4xx OAuth error directly from the mock HTML page
        await page.locator(`[data-testid="${scenario.errorTestId}"]`).click();

        // Redirected back to /bookings with auth modal displaying the credentials error
        await page.waitForURL('**/bookings**');
        await expect(page.locator('.auth-modal')).toBeVisible();
        await expect(page.locator('.auth-modal .auth-error[role="alert"]')).toContainText(
          'OAuth credentials error'
        );

        // User MUST NOT be authenticated: no travel_session cookie, /api/auth/me false, /api/bookings 401
        const cookies = await context.cookies();
        const sessionCookie = cookies.find((c) => c.name === 'travel_session' && c.value !== '');
        expect(sessionCookie).toBeUndefined();

        const meRes = await page.request.get('/api/auth/me');
        const me = await meRes.json();
        expect(me.authenticated).toBe(false);
        expect(me.user).toBeNull();

        const bookingsRes = await page.request.get('/api/bookings');
        expect(bookingsRes.status()).toBe(401);

        // Close modal and confirm auth gate is still blocking access
        await page.locator('.auth-modal .auth-close').click();
        await expect(page.locator('.auth-gate-card')).toBeVisible();
        await expect(page.locator('.bookings-page')).toHaveCount(0);
      });
    }
  });

  test('Unverified email, cancelled consent, and forged CSRF state stop login', async ({ page }) => {
    // 1. Unverified email via Mock Google OAuth HTML preset
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');

    await page.locator('button.preset', { hasText: 'Unverified Email Test' }).click();
    await expect(page.locator('#f-verified')).not.toBeChecked();
    await page.locator('button.btn-approve').click();

    await page.waitForURL('**/bookings**');
    await expect(page.locator('.auth-modal .auth-error[role="alert"]')).toContainText(
      'email is not verified'
    );
    expect((await (await page.request.get('/api/auth/me')).json()).authenticated).toBe(false);

    // 2. User cancels consent on Mock GitHub OAuth HTML page
    await page.locator('.oauth-btn.oauth-github').click();
    await page.waitForURL('**/api/auth/mock/github/authorize**');
    await page.locator('a.btn-cancel').click();

    await page.waitForURL('**/bookings**');
    await expect(page.locator('.auth-modal .auth-error[role="alert"]')).toContainText(
      'Sign-in was cancelled'
    );
    expect((await (await page.request.get('/api/auth/me')).json()).authenticated).toBe(false);

    // 3. Forged state on OAuth callback rejected
    await page.goto('/api/auth/google/callback?code=fake-code&state=forged-csrf-state');
    await page.waitForURL('**/bookings**');
    await expect(page.locator('.auth-modal .auth-error[role="alert"]')).toContainText(
      'could not be verified'
    );
    expect((await (await page.request.get('/api/auth/me')).json()).authenticated).toBe(false);
  });

  test('Public Flight Search and Route Finder work without login, and booking prompts auth modal', async ({
    page,
  }) => {
    // Flight search loads results without auth once user triggers a search
    await page.goto('/');
    await page.locator('.deal-card').first().click();
    await expect(page.locator('.flight-card').first()).toBeVisible();

    // Clicking Save to trips while logged out opens the OAuth Sign In modal
    await page.locator('.flight-card .view-deal-btn').first().click();
    await expect(page.locator('.auth-modal')).toBeVisible();
    await expect(page.locator('.auth-modal .auth-subtitle')).toContainText(
      'Sign in with Google or GitHub'
    );
    await page.locator('.auth-modal .auth-close').click();

    // Route Finder responds to user questions without auth
    await page.goto('/route-finder');
    await expect(page.locator('.chat-card')).toBeVisible();
    await page.locator('.chat-input').fill('Best way from NYC to Boston without flying?');
    await page.locator('.send-btn').click();
    await expect(page.locator('.message-row.user')).toContainText(
      'Best way from NYC to Boston without flying?'
    );
    await expect(page.locator('.option-card', { hasText: 'Amtrak' }).first()).toBeVisible();
  });

  test('Flight autofill infers route/times from airline code and booking cards expand on click', async ({
    page,
    request,
  }) => {
    // 1. Verify OpenTravelData city -> airports endpoint replaces planned NoSQL City Map
    const chiRes = await request.get('/api/airports/city/CHI');
    expect(chiRes.ok()).toBeTruthy();
    const chiData = await chiRes.json();
    expect(chiData.airports.map((a: { code: string }) => a.code)).toEqual(['ORD', 'MDW']);

    const nycRes = await request.get('/api/airports/city/NYC');
    expect(nycRes.ok()).toBeTruthy();
    const nycData = await nycRes.json();
    expect(nycData.airports.map((a: { code: string }) => a.code)).toEqual(['JFK', 'LGA', 'EWR']);

    // 2. Sign in as seeded user and open /bookings
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    await page.locator('button.preset', { hasText: 'Alex Rivers (Seeded)' }).click();
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');
    await expect(page.locator('.booking-card').first()).toBeVisible();

    // 3. Verify progressive disclosure: details hidden initially, revealed on click
    const firstCard = page.locator('.booking-card').first();
    await expect(firstCard.locator('.card-details')).toHaveCount(0);
    await firstCard.locator('.card-summary').click();
    await expect(firstCard.locator('.card-details')).toBeVisible();
    await expect(firstCard.locator('.card-details .btn-subtle')).toHaveText('Edit');

    // 4. Open "+ Add Reservation" modal and test Flight Autofill with "DL 112"
    await page.locator('header.bookings-header .action-btn-primary', { hasText: '+ Add Reservation' }).click();
    await expect(page.locator('.modal-card')).toBeVisible();

    await page.locator('.flight-lookup-row input[type="text"]').first().fill('DL 112');
    await page.locator('.flight-lookup-row .lookup-btn').click();

    await expect(page.locator('.lookup-status')).toContainText('→');
    await expect(page.locator('.modal-form input[placeholder*="Delta"]')).toHaveValue('Delta Air Lines');
    await expect(page.locator('.modal-form input[placeholder*="JFK, NYP"]')).toHaveValue(/^[A-Z]{3}$/);
    await expect(page.locator('.modal-form input[placeholder*="LHR, WAS"]')).toHaveValue(/^[A-Z]{3}$/);
    await expect(page.locator('.modal-form input[type="datetime-local"]').first()).not.toHaveValue('');
    await expect(page.locator('.modal-form input[type="datetime-local"]').nth(1)).not.toHaveValue('');
  });

  test('profile airline status (BA Bronze) auto-matches AA flight benefits via oneworld Ruby', async ({ page }) => {
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    await page.locator('button.preset', { hasText: 'Alex Rivers (Seeded)' }).click();
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');
    await expect(page.locator('header.bookings-header')).toBeVisible();

    // Navigate to /profile to save British Airways Bronze + Chase Sapphire Reserve
    await page.locator('header.bookings-header a', { hasText: 'Profile & Cards' }).click();
    await page.waitForURL('**/profile');
    await expect(page.locator('h1', { hasText: 'Travel Profile & Rewards' })).toBeVisible();

    await page.locator('.loyalty-add-form select').first().selectOption('BA');
    await page.locator('.loyalty-add-form select').nth(1).selectOption('Bronze');
    await page.locator('.loyalty-add-form button[type="submit"]').click();
    await expect(page.locator('.profile-grid')).toContainText('British Airways · Bronze');
    await expect(page.locator('.profile-grid')).toContainText('oneworld Ruby');

    await page.locator('.card-add-form select').selectOption('chase_sapphire_reserve');
    await page.locator('.card-add-form button[type="submit"]').click();
    await expect(page.locator('.profile-grid')).toContainText('Chase Sapphire Reserve');

    await page.locator('.profile-header a', { hasText: 'Back to Bookings' }).click();
    await page.waitForURL('**/bookings');

    // Open Add Reservation, enter AA 2388 + booking class O, verify live oneworld Ruby benefits
    await page.locator('header.bookings-header .action-btn-primary', { hasText: '+ Add Reservation' }).click();
    await page.locator('.flight-lookup-row input[type="text"]').first().fill('AA 2388');
    await page.locator('.flight-lookup-row input[type="date"]').first().fill('2026-12-14');
    await page.locator('.flight-lookup-row .lookup-btn').first().click();
    await expect(page.locator('.lookup-status')).toBeVisible();
    await page.locator('.modal-form input[placeholder*="Delta"]').fill('American Airlines');
    await page.locator('.modal-form input[placeholder*="Main Cabin"]').fill('O');

    await expect(page.locator('.modal-form .benefits-box')).toBeVisible();
    await expect(page.locator('.modal-form .benefits-badge')).toContainText('BA Bronze · oneworld Ruby');
    await expect(page.locator('.modal-form .benefits-pills')).toContainText('1 free checked bag');
    await expect(page.locator('.modal-form .benefits-pills')).toContainText('24h before departure');

    // Switch to Round-trip, fill Leg 1 & Leg 2, and create a single multi-leg booking
    await page.locator('.trip-type-btn', { hasText: 'Round-trip' }).click();
    await expect(page.locator('.extra-leg-card')).toBeVisible();
    await page.locator('.modal-form input[placeholder*="JFK, NYP"]').fill('LGA');
    await page.locator('.modal-form input[placeholder*="LHR, WAS"]').fill('ORD');
    await page.locator('.extra-leg-card input[placeholder*="AA 2389"]').fill('AA 2389');
    await page.locator('.extra-leg-card input[placeholder*="ORD"]').fill('ORD');
    await page.locator('.extra-leg-card input[placeholder*="LGA"]').fill('LGA');
    await page.locator('.modal-form button[type="submit"]').click();

    const rtCard = page.locator('.booking-card', { hasText: 'Round-trip' }).first();
    await expect(rtCard).toBeVisible();
    await expect(rtCard).toContainText('ET');
    await expect(rtCard).toContainText('CT');
    await expect(rtCard.locator('img.carrier-logo')).toHaveAttribute('src', /\/AA\.png$/);
    await rtCard.locator('.card-summary').click();
    await expect(rtCard.locator('.itinerary-legs')).toContainText('Itinerary Legs (2)');
    await expect(rtCard.locator('.itinerary-legs')).toContainText('AA 2389');
    await expect(rtCard.locator('.btn-manage')).toHaveAttribute('href', 'https://www.aa.com/reservation/view/find-your-reservation');
    await expect(rtCard.locator('.card-details')).toContainText('Estimated Rewards');
    await expect(rtCard.locator('.card-details')).toContainText('Chase UR pts');
    await expect(rtCard.locator('.card-details')).toContainText('Avios');
  });
});
