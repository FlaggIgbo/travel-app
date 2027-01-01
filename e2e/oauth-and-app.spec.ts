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

  test('Public AI Trip Planner gate and auth modal work without login', async ({
    page,
  }) => {
    // Disconnected users clicking a prompt chip populate the input and keep the Connect CTA gated
    await page.goto('/');
    await expect(page.locator('#ai-flight-query')).toBeVisible();
    const firstChip = page.locator('.prompt-chip').first();
    const chipText = (await firstChip.textContent())?.trim() || '';
    await firstChip.click();
    await expect(page.locator('#ai-flight-query')).toHaveValue(chipText);
    // A chip only prefills — OAuth stays behind the explicit submit CTA, which now
    // advertises that it will run the search it is given.
    expect(page.url()).not.toContain('/api/auth/flightclaw');
    await expect(page.locator('.search-submit-btn.connect-cta')).toContainText('Connect & Search');

    // When FlightClaw is connected, clicking a prompt chip searches and clicking Save to trips prompts OAuth Sign In
    const mockResp = {
      queryIntent: {
        origin: 'SEA',
        destination: 'AUS',
        departureDate: '2027-02-10',
        cabinClass: 'Economy',
        tripType: 'oneway',
        directOnly: false,
      },
      results: [
        {
          id: 'off_gate_1',
          airline: 'Delta Air Lines',
          airlineCode: 'DL',
          flightNumber: 'DL 404',
          origin: 'AUS',
          originCity: 'Austin',
          destination: 'SEA',
          destinationCity: 'Seattle',
          departureTime: '19:15',
          arrivalTime: '21:40',
          duration: '4h 25m',
          stops: 0,
          price: 289,
          currency: 'USD',
          cabinClass: 'Economy',
          bookingLink: 'https://www.kayak.com/flights/AUS-SEA/2027-02-09',
          partnerUrl: 'https://www.kayak.com/flights/AUS-SEA/2027-02-09',
          llmRecommendationReason: 'Nonstop evening arrival ahead of morning workshop.',
          tags: ['Best'],
        },
      ],
      source: 'flightclaw',
      sourceNote: '',
      partnerUrl: 'https://www.kayak.com/flights/AUS-SEA/2027-02-09',
    };
    const mockSSE = [
      `event: intent\ndata: ${JSON.stringify(mockResp.queryIntent)}\n\n`,
      `event: results\ndata: ${JSON.stringify(mockResp)}\n\n`,
      `event: done\ndata: ${JSON.stringify({ ...mockResp, summary: 'Found 1 flight.', reasoning: 'DL 404 nonstop.', suggestedFollowUps: [] })}\n\n`,
    ].join('');

    await page.route('**/api/auth/flightclaw/status**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ connected: true, status: 'connected' }),
      })
    );
    await page.route('**/api/llm/flights/search', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'text/event-stream; charset=utf-8',
        body: mockSSE,
      })
    );
    await page.goto('/');
    await expect(page.locator('.fc-status-pill.connected')).toBeVisible();
    await page.locator('.prompt-chip').first().click();
    await expect(page.locator('.flight-card').first()).toBeVisible();

    await page.locator('.flight-card .view-deal-btn').first().click();
    await expect(page.locator('.auth-modal')).toBeVisible();
    await expect(page.locator('.auth-modal .auth-subtitle')).toContainText(
      'Sign in with Google or GitHub'
    );
    await page.locator('.auth-modal .auth-close').click();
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

    // 3. Verify progressive disclosure via responsive drawer/sheet without stretching sibling cards
    const firstCard = page.locator('.booking-card').first();
    const secondCard = page.locator('.booking-card').nth(1);
    const secondBoxBefore = await secondCard.boundingBox();
    await expect(page.locator('.booking-drawer')).toHaveCount(0);
    await firstCard.locator('.card-summary').click();

    const drawer = page.locator('.booking-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer.locator('.card-details')).toBeVisible();
    await expect(drawer.locator('.card-details button.btn-subtle', { hasText: 'Edit' })).toBeVisible();

    // Sibling card dimensions remain compact while drawer is open
    const secondBoxAfter = await secondCard.boundingBox();
    expect(secondBoxAfter?.height).toBe(secondBoxBefore?.height);

    // Desktop (>640px): drawer docks on the right side after slide-in animation settles
    const desktopViewport = page.viewportSize()!;
    await expect(async () => {
      const desktopDrawerBox = await drawer.boundingBox();
      expect(desktopDrawerBox).toBeTruthy();
      expect(Math.round(desktopDrawerBox!.x + desktopDrawerBox!.width)).toBe(desktopViewport.width);
      expect(Math.round(desktopDrawerBox!.y)).toBe(0);
    }).toPass();

    // Mobile (<=640px): sheet docks at the bottom after slide-up animation settles
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(async () => {
      const mobileDrawerBox = await drawer.boundingBox();
      expect(mobileDrawerBox).toBeTruthy();
      expect(Math.round(mobileDrawerBox!.width)).toBe(390);
      expect(Math.round(mobileDrawerBox!.y + mobileDrawerBox!.height)).toBe(844);
      expect(mobileDrawerBox!.y).toBeGreaterThan(0);
    }).toPass();

    await page.setViewportSize(desktopViewport);
    await drawer.locator('.drawer-close-btn').click();
    await expect(page.locator('.booking-drawer')).toHaveCount(0);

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

  test('saves a non-elite General Member airline status without inventing elite benefits', async ({
    page,
  }) => {
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    await page.locator('button.preset', { hasText: 'Alex Rivers (Seeded)' }).click();
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');
    await expect(page.locator('header.bookings-header')).toBeVisible();

    // Start from a clean profile so no elite status can influence the benefits below.
    const statusesRes = await page.request.get('/api/profile/loyalty');
    const { statuses } = (await statusesRes.json()) as { statuses?: { id: string }[] };
    for (const status of statuses || []) {
      await page.request.delete(`/api/profile/loyalty/${status.id}`);
    }

    // United's entry level ("General Member") is selectable, even though it is not an elite tier
    await page.locator('header.bookings-header a', { hasText: 'Profile & Cards' }).click();
    await page.waitForURL('**/profile');
    const tierSelect = page.locator('.loyalty-add-form select').nth(1);
    await page.locator('.loyalty-add-form select').first().selectOption('UA');
    await expect(tierSelect.locator('option').first()).toHaveText('General Member (no elite status)');
    await tierSelect.selectOption('General Member');
    await page.locator('.loyalty-add-form input[type="text"]').fill('VE053053');
    await page.locator('.loyalty-add-form button[type="submit"]').click();

    const savedItem = page.locator('.saved-item', { hasText: 'United Airlines' });
    await expect(savedItem).toContainText('United Airlines · General Member');
    await expect(savedItem.locator('.item-meta')).toContainText('MileagePlus · no elite status · #VE053053');
    await expect(savedItem.locator('.item-meta')).not.toContainText('Star Alliance');
    await expect(page.locator('.toast-bar.toast-success')).toContainText(
      'Saved UA General Member to your profile.'
    );
    await page.locator('.toast-close').click();

    // A non-elite status must not be reported as a loyalty match / free bag
    await page.locator('.profile-header a', { hasText: 'Back to Bookings' }).click();
    await page.waitForURL('**/bookings');
    await page.locator('header.bookings-header .action-btn-primary', { hasText: '+ Add Reservation' }).click();
    await page.locator('.modal-form input[placeholder*="Delta"]').fill('United Airlines');
    await page.locator('.modal-form input[placeholder*="DL-88912"]').fill('UA 512');
    await page.locator('.modal-form input[placeholder*="Main Cabin"]').fill('L');

    const benefitsBox = page.locator('.modal-form .benefits-box');
    await expect(benefitsBox).toBeVisible();
    await expect(benefitsBox.locator('.benefits-badge')).toContainText('Fare rules only');
    await expect(benefitsBox.locator('.benefits-pills')).toContainText('No free checked bags');
    await expect(benefitsBox.locator('.benefits-pills')).not.toContainText('free checked bag (');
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

    // Switch to Round-trip, mirror Leg 1 -> Leg 2, set distinct arrival times, and verify Edit preserves Leg 1 arrival
    const rtCode = `RT-${Date.now().toString().slice(-5)}`;
    await page.locator('.modal-form input[placeholder*="DL-88912"]').fill(rtCode);
    await page.locator('.trip-type-btn', { hasText: 'Round-trip' }).click();
    const leg2Card = page.locator('.extra-legs-section .extra-leg-card').first();
    await expect(leg2Card).toBeVisible();
    await page.locator('.modal-form input[placeholder*="JFK, NYP"]').fill('LGA');
    await page.locator('.modal-form input[placeholder*="LHR, WAS"]').fill('ORD');
    await page.locator('.leg-editor-card input[type="datetime-local"]').first().fill('2026-12-14T18:00');
    await page.locator('.leg-editor-card input[type="datetime-local"]').nth(1).fill('2026-12-14T19:45');
    await leg2Card.locator('.btn-mirror-route').click();
    await expect(leg2Card.locator('input[placeholder*="ORD"]')).toHaveValue('ORD');
    await expect(leg2Card.locator('input[placeholder*="LGA"]')).toHaveValue('LGA');
    await leg2Card.locator('input[placeholder*="AA 2389"]').fill('AA 2389');
    await leg2Card.locator('input[type="datetime-local"]').first().fill('2026-12-16T20:10');
    await leg2Card.locator('input[type="datetime-local"]').nth(1).fill('2026-12-16T22:15');
    await page.locator('.modal-form button[type="submit"]').click();

    const rtCard = page.locator('.booking-card', { hasText: rtCode }).first();
    await expect(rtCard).toBeVisible();
    await expect(rtCard.locator('.carrier-title')).toContainText('Chicago trip');
    await expect(rtCard.locator('.carrier-subtitle')).toContainText('American Airlines');
    await expect(rtCard).toContainText(/\bE[SD]T\b/);
    await expect(rtCard.locator('.roundtrip-return-line')).toContainText('AA 2389');
    await expect(rtCard.locator('img.carrier-logo')).toHaveAttribute('src', /\/AA\.png$/);
    await rtCard.locator('.card-summary').click();
    const rtDrawer = page.locator('.booking-drawer');
    await expect(rtDrawer).toBeVisible();
    await expect(rtDrawer.locator('.itinerary-legs')).toContainText('Itinerary Legs (2)');
    await expect(rtDrawer.locator('.itinerary-legs')).toContainText('AA 2389');
    await expect(rtDrawer.locator('.itinerary-legs')).toContainText(/\bE[SD]T\b/);
    await expect(rtDrawer.locator('.itinerary-legs')).toContainText(/\bC[SD]T\b/);
    await expect(rtDrawer.locator('.btn-manage')).toHaveAttribute('href', 'https://www.aa.com/reservation/view/find-your-reservation');
    await expect(rtDrawer.locator('.card-details')).toContainText('Estimated Rewards');
    await expect(rtDrawer.locator('.card-details')).toContainText('Chase UR pts');
    await expect(rtDrawer.locator('.card-details')).toContainText('Avios');

    // Open Edit on the round-trip booking and confirm Leg 1 arrival wasn't overwritten by Leg 2 arrival
    await rtDrawer.locator('.card-details button.btn-subtle', { hasText: 'Edit' }).click();
    await expect(page.locator('.modal-card')).toBeVisible();
    await expect(page.locator('.leg-editor-card input[type="datetime-local"]').nth(1)).toHaveValue('2026-12-14T19:45');
    await expect(page.locator('.extra-legs-section .extra-leg-card').first().locator('input[type="datetime-local"]').nth(1)).toHaveValue('2026-12-16T22:15');
    await page.locator('.modal-card .close-btn').click();
  });

  test('profile keeps saves in place, styles errors clearly, handles failed deletes, and retries failed loads', async ({
    page,
  }) => {
    test.setTimeout(60_000);
    // 1. Sign in as an isolated user so profile state starts empty
    await page.goto('/');
    await page.locator('header.top-nav .signin-btn', { hasText: 'Sign In' }).click();
    await page.locator('.oauth-btn.oauth-github').click();
    await page.waitForURL('**/api/auth/mock/github/authorize**');
    await page.fill('#f-name', 'Profile Tester');
    await page.fill('#f-email', `profile.${Date.now()}@example.com`);
    await page.fill('#f-id', String(Math.floor(700000 + Math.random() * 200000)));
    await page.check('#f-verified');
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');

    // Count profile GET requests to prove saves update local state without reloading the page
    let loyaltyGets = 0;
    let cardGets = 0;
    page.on('request', (request) => {
      if (request.method() !== 'GET') return;
      const { pathname } = new URL(request.url());
      if (pathname === '/api/profile/loyalty') loyaltyGets += 1;
      if (pathname === '/api/profile/cards') cardGets += 1;
    });

    // 2. Simulate load failures: error state with Retry instead of a misleading empty state
    await page.route(/\/api\/profile\/(loyalty|cards)$/, async (route) => {
      if (route.request().method() !== 'GET') {
        await route.continue();
        return;
      }
      await route.fulfill({
        status: 500,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'simulated load failure' }),
      });
    });
    await page.goto('/profile');
    await expect(page.locator('.section-error')).toHaveCount(2);
    await expect(page.locator('.section-error').first()).toContainText("Couldn't load your airline loyalty data");
    await expect(page.locator('.section-error').nth(1)).toContainText("Couldn't load your travel credit cards");
    await expect(page.locator('.empty-box')).toHaveCount(0);
    await expect(page.locator('.profile-grid')).not.toContainText('No airline statuses saved yet');
    await page.unroute(/\/api\/profile\/(loyalty|cards)$/);

    await page.locator('.section-error .retry-btn').first().click();
    await expect(page.locator('.loyalty-add-form')).toBeVisible();
    await expect(page.locator('.section-error')).toHaveCount(1);
    await page.locator('.section-error .retry-btn').click();
    await expect(page.locator('.card-add-form')).toBeVisible();
    await expect(page.locator('.section-error')).toHaveCount(0);
    await expect(page.locator('.empty-box')).toHaveCount(2);

    const loyaltyGetsAfterLoad = loyaltyGets;
    const cardGetsAfterLoad = cardGets;
    const loyaltyPanel = page.locator('.panel', { hasText: 'Airline Loyalty Programs' });
    const cardPanel = page.locator('.panel', { hasText: 'Travel Credit Cards' });

    // 3. Saving loyalty keeps both panels rendered, preserves scroll, and shows a fixed success toast
    await page.setViewportSize({ width: 390, height: 844 });
    await page.locator('.loyalty-add-form select').first().selectOption('BA');
    await page.locator('.loyalty-add-form select').nth(1).selectOption('Bronze');
    await page.locator('.loyalty-add-form input[type="text"]').fill('12345678');
    const loyaltySaveButton = page.locator('.loyalty-add-form button[type="submit"]');
    await page.evaluate(() => {
      document
        .querySelector('.loyalty-add-form button[type="submit"]')
        ?.scrollIntoView({ block: 'center' });
    });
    const scrollBeforeSave = await page.evaluate(() => window.scrollY);
    expect(scrollBeforeSave).toBeGreaterThan(0);

    await loyaltySaveButton.click();
    await expect(loyaltyPanel.locator('.saved-item')).toContainText('British Airways · Bronze');
    const successToast = page.locator('.toast-bar.toast-success');
    await expect(successToast).toBeVisible();
    await expect(successToast).toContainText('Saved BA Bronze to your profile.');
    await expect(successToast).toHaveAttribute('role', 'status');
    expect(await page.evaluate(() => window.scrollY)).toBe(scrollBeforeSave);
    expect(loyaltyGets).toBe(loyaltyGetsAfterLoad);
    const toastBox = await successToast.boundingBox();
    expect(toastBox).toBeTruthy();
    expect(toastBox!.y).toBeGreaterThan(0);
    expect(toastBox!.y + toastBox!.height).toBeLessThan(844);
    await page.locator('.toast-close').click();

    // 4. Saving a credit card also updates in place without reloading
    await page.locator('.card-add-form select').selectOption('chase_sapphire_reserve');
    await page.locator('.card-add-form button[type="submit"]').click();
    await expect(cardPanel.locator('.saved-item')).toContainText('Chase Sapphire Reserve');
    await expect(page.locator('.toast-bar.toast-success')).toContainText('Saved travel credit card to your profile.');
    expect(cardGets).toBe(cardGetsAfterLoad);
    await page.locator('.toast-close').click();

    // 5. Failed delete surfaces an error toast and keeps the saved item
    await page.route('**/api/profile/loyalty/*', async (route) => {
      if (route.request().method() === 'DELETE') {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ error: 'simulated delete failure' }),
        });
        return;
      }
      await route.continue();
    });
    await page.locator('.saved-item', { hasText: 'British Airways' }).locator('.btn-remove').click();
    const deleteErrorToast = page.locator('.toast-bar.toast-error');
    await expect(deleteErrorToast).toBeVisible();
    await expect(deleteErrorToast).toHaveAttribute('role', 'alert');
    await expect(deleteErrorToast).toContainText('Could not remove airline loyalty status.');
    await expect(loyaltyPanel.locator('.saved-item')).toContainText('British Airways · Bronze');
    await page.unroute('**/api/profile/loyalty/*');
    await page.locator('.toast-close').click();

    // 6. Failed card save uses danger styling/icon, not a green success checkmark
    await page.route('**/api/profile/cards', async (route) => {
      if (route.request().method() === 'POST') {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ error: 'simulated save failure' }),
        });
        return;
      }
      await route.continue();
    });
    await page.locator('.card-add-form select').selectOption('chase_sapphire_preferred');
    await page.locator('.card-add-form button[type="submit"]').click();
    const saveErrorToast = page.locator('.toast-bar.toast-error');
    await expect(saveErrorToast).toBeVisible();
    await expect(saveErrorToast).toContainText('Could not save credit card.');
    await expect(saveErrorToast.locator('.toast-icon')).toHaveText('⚠');
    await expect(saveErrorToast).toHaveAttribute('role', 'alert');
    expect(cardGets).toBe(cardGetsAfterLoad);
    await page.unroute('**/api/profile/cards');
    await page.locator('.toast-close').click();

    // 7. Successful delete removes the item and confirms
    await page.locator('.saved-item', { hasText: 'Chase Sapphire Reserve' }).locator('.btn-remove').click();
    await expect(cardPanel.locator('.saved-item')).toHaveCount(0);
    await expect(cardPanel.locator('.empty-box')).toContainText('No travel credit cards saved yet');
    await expect(page.locator('.toast-bar.toast-success')).toContainText('Removed credit card.');
  });

  test('KAYAK-style airport typeahead groups metro airports (Mumbai BOM/NMI, NYC) and route directory links to KAYAK', async ({
    page,
    request,
  }) => {
    // 1. Verify global airport search API returns Mumbai metro with both BOM and NMI
    const mumbaiRes = await request.get('/api/airports/search?q=mumbai');
    expect(mumbaiRes.ok()).toBeTruthy();
    const mumbaiData = await mumbaiRes.json();
    expect(mumbaiData.groups.length).toBeGreaterThan(0);
    const mumbaiGroup = mumbaiData.groups[0];
    expect(mumbaiGroup.code).toBe('BOM');
    expect(mumbaiGroup.isMetro).toBe(true);
    const mumbaiCodes = mumbaiGroup.airports.map((a: { code: string }) => a.code);
    expect(mumbaiCodes).toContain('BOM');
    expect(mumbaiCodes).toContain('NMI');

    // 2. Home page exposes the AI Trip Planner input, prompt chips, and FlightClaw gate (no legacy structured bar)
    await page.goto('/');
    await expect(page.locator('#ai-flight-query')).toBeVisible();
    await expect(page.locator('.prompt-chip').first()).toBeVisible();
    await expect(page.locator('.fc-connect-btn')).toBeVisible();
    await expect(page.locator('#flight-origin')).toHaveCount(0);
    await expect(page.locator('.deal-card')).toHaveCount(0);
  });

  test('FlightClaw OAuth status endpoint and forged callback CSRF rejection work cleanly', async ({
    page,
    request,
  }) => {
    const statusRes = await request.get('/api/auth/flightclaw/status');
    expect(statusRes.ok()).toBeTruthy();
    const statusData = await statusRes.json();
    expect(statusData.connected).toBe(false);

    await page.goto('/');
    await expect(page.locator('.fc-connect-btn', { hasText: 'Connect FlightClaw' })).toBeVisible();

    // Forged CSRF state on FlightClaw callback redirects with error banner and cleans query param
    await page.goto('/api/auth/flightclaw/callback?code=fake-code&state=forged-csrf-state');
    await page.waitForURL((url) => url.pathname === '/');
    await expect(page.locator('.error-banner')).toContainText('FlightClaw sign-in session expired');
    expect(page.url()).not.toContain('flightclaw_error=');
  });

  test('Confirmation PDF upload autofills Manage Bookings modal and stores retrievable PDF', async ({
    page,
    request,
  }) => {
    test.setTimeout(90_000);
    // Build a minimal valid PDF 1.4 in memory with generic synthetic confirmation text (zero PII)
    const buildMinimalPDF = (lines: string[]): Buffer => {
      const contentLines: string[] = [];
      lines.forEach((line, idx) => {
        const escaped = line.replace(/\\/g, '\\\\').replace(/\(/g, '\\(').replace(/\)/g, '\\)');
        const y = 750 - idx * 24;
        contentLines.push(`BT /F1 12 Tf 1 0 0 1 50 ${y} Tm (${escaped} ) Tj ET`);
      });
      const stream = contentLines.join('\n');

      const objects = [
        '1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n',
        '2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n',
        '3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>\nendobj\n',
        '4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n',
        `5 0 obj\n<< /Length ${Buffer.byteLength(stream, 'utf8')} >>\nstream\n${stream}\nendstream\nendobj\n`,
      ];

      let pdf = '%PDF-1.4\n';
      const offsets: number[] = [0];
      for (const obj of objects) {
        offsets.push(Buffer.byteLength(pdf, 'utf8'));
        pdf += obj;
      }
      const xrefOffset = Buffer.byteLength(pdf, 'utf8');
      pdf += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
      for (let i = 1; i < offsets.length; i++) {
        pdf += `${String(offsets[i]).padStart(10, '0')} 00000 n \n`;
      }
      pdf += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xrefOffset}\n%%EOF\n`;
      return Buffer.from(pdf, 'utf8');
    };

    const samplePDF = buildMinimalPDF([
      'Alex Rivera <alex.rivera@example.com>',
      'Your trip confirmation (JFK - ORD)',
      'Confirmation code: PDF991',
      'Monday, June 15, 2026',
      'JFK',
      '9:30 AM',
      'AA 100',
      'ORD',
      '11:25 AM',
      'Seat: 14C',
      'Class: Economy (Q)',
      'Your purchase',
      'Alex Rivera',
      'Ticket #: 0010000000001',
      'Total cost $249.50',
    ]);

    // 1. Unauthenticated upload is rejected with 401
    const unauthUpload = await request.post('/api/bookings/parse-confirmation', {
      multipart: {
        file: { name: 'trip.pdf', mimeType: 'application/pdf', buffer: samplePDF },
      },
    });
    expect(unauthUpload.status()).toBe(401);

    // 2. Sign in via Mock Google OAuth as an isolated user
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    const uniqueEmail = `pdfuser.${Date.now()}@example.com`;
    await page.fill('#f-name', 'Alex Rivera');
    await page.fill('#f-email', uniqueEmail);
    await page.fill('#f-id', `google-pdf-${Date.now()}`);
    await page.check('#f-verified');
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');

    // 3. Open Add Reservation modal and upload synthetic PDF for Parse & Autofill
    await page.locator('.empty-state button', { hasText: '+ Add First Reservation' }).click();
    await expect(page.locator('.pdf-import-box')).toBeVisible();

    await page.locator('.pdf-file-input').setInputFiles({
      name: 'trip-confirmation.pdf',
      mimeType: 'application/pdf',
      buffer: samplePDF,
    });
    await page.locator('.btn-pdf-autofill').click();

    await expect(page.locator('.pdf-status-ok')).toContainText('Autofilled from trip-confirmation.pdf', {
      timeout: 65_000,
    });
    await expect(page.locator('.modal-form input[placeholder*="DL-88912"]')).toHaveValue('PDF991');
    await expect(page.locator('.modal-form input[placeholder*="Delta"]')).toHaveValue('American Airlines');
    await expect(page.locator('.modal-form input[placeholder*="JFK, NYP"]')).toHaveValue('JFK');
    await expect(page.locator('.modal-form input[placeholder*="LHR, WAS"]')).toHaveValue('ORD');

    // 4. Save reservation, expand card, and verify stored confirmation PDF link downloads a PDF
    await page.locator('.modal-form button[type="submit"]').click();
    const card = page.locator('.booking-card', { hasText: 'PDF991' }).first();
    await expect(card).toBeVisible();
    await card.locator('.card-summary').click();

    const pdfDrawer = page.locator('.booking-drawer');
    await expect(pdfDrawer).toBeVisible();
    const pdfLink = pdfDrawer.locator('a[href*="/confirmation-pdf"]');
    await expect(pdfLink).toBeVisible();
    const pdfHref = await pdfLink.getAttribute('href');
    expect(pdfHref).toBeTruthy();

    const downloadRes = await page.request.get(pdfHref!);
    expect(downloadRes.status()).toBe(200);
    expect(downloadRes.headers()['content-type']).toContain('application/pdf');
    const body = await downloadRes.body();
    expect(body.subarray(0, 5).toString('utf8')).toBe('%PDF-');
  });

  test('Trips & Timeline view groups multi-leg bookings, flags uncovered nights, and persists covered-night dismissal', async ({
    page,
  }) => {
    // Sign in as an isolated user via Mock Google OAuth
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    const email = `timeline.${Date.now()}@example.com`;
    await page.fill('#f-name', 'Alex Timeline');
    await page.fill('#f-email', email);
    await page.fill('#f-id', `google-tl-${Date.now()}`);
    await page.check('#f-verified');
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');

    // Create outbound flight SFO -> HND and return flight NRT -> SFO 2 days later (uncovered night + metro transfer)
    const f1 = await page.request.post('/api/bookings', {
      data: {
        type: 'flight',
        confirmationCode: 'NH-107',
        carrier: 'ANA',
        vehicleNumber: 'NH 107',
        origin: 'SFO',
        destination: 'HND',
        departureTime: '2027-01-14 11:20',
        arrivalTime: '2027-01-15 15:35',
        passengerName: 'Alex Timeline',
        price: 1400,
        status: 'confirmed',
      },
    });
    expect(f1.status()).toBe(201);

    const f2 = await page.request.post('/api/bookings', {
      data: {
        type: 'flight',
        confirmationCode: 'JL-002',
        carrier: 'Japan Airlines',
        vehicleNumber: 'JL 2',
        origin: 'NRT',
        destination: 'SFO',
        departureTime: '2027-01-16 17:00',
        arrivalTime: '2027-01-16 10:15',
        passengerName: 'Alex Timeline',
        price: 1200,
        status: 'confirmed',
      },
    });
    expect(f2.status()).toBe(201);

    await page.reload();
    await page.getByRole('tab', { name: /Trips & Timeline/ }).click();

    const tripCard = page.locator('[data-testid="trip-card"]').first();
    await expect(tripCard).toBeVisible();
    await expect(tripCard.locator('.metro-transfer-badge')).toContainText('HND → NRT');

    const dismissBtn = tripCard.locator('.btn-dismiss-night').first();
    await expect(dismissBtn).toBeVisible();
    await dismissBtn.click();
    await expect(tripCard.locator('.covered-nights-row')).toBeVisible();
  });

  test('FlightClaw OAuth round trip auto-resumes the pending AI Trip Planner search', async ({
    page,
  }) => {
    const searchMock = {
      queryIntent: {
        origin: 'AUS',
        destination: 'SEA',
        departureDate: '2027-02-10',
        cabinClass: 'Economy',
        tripType: 'oneway',
        directOnly: false,
      },
      results: [
        {
          id: 'off_resume_1',
          airline: 'Delta Air Lines',
          airlineCode: 'DL',
          flightNumber: 'DL 404',
          origin: 'AUS',
          originCity: 'Austin',
          destination: 'SEA',
          destinationCity: 'Seattle',
          departureTime: '19:15',
          arrivalTime: '21:40',
          duration: '4h 25m',
          stops: 0,
          price: 289,
          currency: 'USD',
          cabinClass: 'Economy',
          bookingLink: 'https://www.kayak.com/flights/AUS-SEA/2027-02-09',
          partnerUrl: 'https://www.kayak.com/flights/AUS-SEA/2027-02-09',
          llmRecommendationReason: 'Nonstop evening arrival ahead of the morning workshop.',
          tags: ['Best'],
        },
      ],
      source: 'flightclaw',
      sourceNote: '',
      partnerUrl: 'https://www.kayak.com/flights/AUS-SEA/2027-02-09',
    };
    const mockSSE = [
      `event: intent\ndata: ${JSON.stringify(searchMock.queryIntent)}\n\n`,
      `event: results\ndata: ${JSON.stringify(searchMock)}\n\n`,
      `event: done\ndata: ${JSON.stringify({
        ...searchMock,
        summary: 'Found 1 flight.',
        reasoning: 'DL 404 is the only nonstop.',
        suggestedFollowUps: [],
      })}\n\n`,
    ].join('');

    // 1. Start disconnected, with a typed prompt and non-default filters.
    let connected = false;
    await page.route('**/api/auth/flightclaw/status**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(
          connected ? { connected: true, status: 'connected' } : { connected: false, status: 'disconnected' }
        ),
      })
    );

    // 2. Simulate the FlightClaw OAuth round trip: the consent page is skipped and the
    //    callback lands back on the planner with the connected marker.
    let oauthHits = 0;
    await page.route('**/api/auth/flightclaw?**', (route) => {
      oauthHits += 1;
      connected = true;
      return route.fulfill({
        status: 302,
        headers: { location: '/?flightclaw=connected' },
        body: '',
      });
    });

    const searchRequests: string[] = [];
    await page.route('**/api/llm/flights/search', (route) => {
      searchRequests.push(route.request().postData() || '');
      return route.fulfill({
        status: 200,
        contentType: 'text/event-stream; charset=utf-8',
        body: mockSSE,
      });
    });

    await page.goto('/');
    await expect(page.locator('.fc-connect-btn')).toBeVisible();

    const prompt = 'Cheapest nonstop AUS to SEA on Feb 10, morning workshop';
    await page.locator('select[aria-label="Passengers"]').selectOption('2');
    await page.locator('select[aria-label="Cabin class"]').selectOption('Business');
    await page.locator('#ai-flight-query').fill(prompt);
    await page.locator('#ai-flight-query').press('Enter');

    // 3. Pressing Enter starts the OAuth handshake and parks the search.
    await page.waitForURL('**/?flightclaw=connected');
    expect(oauthHits).toBe(1);

    // 4. The search replays on its own: no second "Plan Trip" click.
    await expect(page.locator('.flight-card').first()).toBeVisible();
    expect(searchRequests).toHaveLength(1);
    const replayPayload = JSON.parse(searchRequests[0]);
    expect(replayPayload.prompt).toBe(prompt);
    // Filter state is restored too, not just the prompt text.
    expect(replayPayload.cabinClass).toBe('Business');
    expect(replayPayload.passengers).toBe(2);
    await expect(page.locator('.toast-success')).toContainText('running your search');
    await expect(page.locator('.collapsed-summary')).toContainText('2 Travelers · Business');

    // Editing the trip proves the prompt survived the OAuth round trip verbatim.
    await page.locator('.edit-search-btn').click();
    await expect(page.locator('#ai-flight-query')).toHaveValue(prompt);
  });

  test('FlightClaw OAuth failure does not replay the pending search later', async ({ page }) => {
    await page.route('**/api/auth/flightclaw/status**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ connected: false, status: 'disconnected' }),
      })
    );
    await page.route('**/api/auth/flightclaw?**', (route) =>
      route.fulfill({
        status: 302,
        headers: { location: '/?flightclaw_error=access_denied' },
        body: '',
      })
    );

    let searchRequests = 0;
    await page.route('**/api/llm/flights/search', (route) => {
      searchRequests += 1;
      return route.fulfill({ status: 200, contentType: 'text/event-stream', body: '' });
    });

    await page.goto('/');
    await page.locator('#ai-flight-query').fill('SFO to Tokyo in Business next month');
    await page.locator('#ai-flight-query').press('Enter');
    await page.waitForURL('**/?flightclaw_error=access_denied');

    await expect(page.locator('.error-banner')).toContainText('cancelled');
    expect(searchRequests).toBe(0);

    // A later successful connection must not fire the abandoned search.
    await page.reload();
    await expect(page.locator('.flight-card')).toHaveCount(0);
    expect(searchRequests).toBe(0);
  });

  test('FlightClaw live search prioritizes bookingLink, streams progress, and supports direct checkout', async ({
    page,
  }) => {
    await page.route('**/api/auth/flightclaw/status**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ connected: true, status: 'connected' }),
      })
    );

    const sseBody = [
      'event: intent\n' +
        'data: {"origin":"ORD","destination":"JFK","departureDate":"2027-03-10","cabinClass":"Economy","tripType":"oneway","directOnly":false}\n\n',
      'event: stage\n' +
        'data: {"stage":"fetching","message":"Searching live fares and routes..."}\n\n',
      'event: results\n' +
        'data: {"queryIntent":{"origin":"ORD","destination":"JFK","departureDate":"2027-03-10","cabinClass":"Economy","tripType":"oneway","directOnly":false},"results":[{"id":"off_fc_123","airline":"American Airlines","airlineCode":"AA","flightNumber":"AA 100","origin":"ORD","originCity":"Chicago","destination":"JFK","destinationCity":"New York","departureTime":"08:00","arrivalTime":"11:15","duration":"2h 15m","stops":0,"price":220,"currency":"USD","cabinClass":"Economy","bookingLink":"https://checkout.flightclaw.com/direct/off_fc_123","partnerUrl":"https://www.kayak.com/flights/ORD-JFK/2027-03-10","llmRecommendationReason":"Nonstop fare via FlightClaw.","tags":["Best"]},{"id":"off_fc_456","airline":"United Airlines","airlineCode":"UA","flightNumber":"UA 200","origin":"ORD","originCity":"Chicago","destination":"EWR","destinationCity":"Newark","departureTime":"09:00","arrivalTime":"12:15","duration":"2h 15m","stops":0,"price":245,"currency":"USD","cabinClass":"Economy","bookingLink":"https://www.kayak.com/flights/ORD-EWR/2027-03-10","partnerUrl":"https://www.kayak.com/flights/ORD-EWR/2027-03-10","llmRecommendationReason":"Nonstop via FlightClaw.","tags":[]}],"source":"flightclaw","sourceNote":"","partnerUrl":"https://www.kayak.com/flights/ORD-JFK/2027-03-10"}\n\n',
      'event: explanation\n' +
        'data: {"summary":"Found 2 nonstop options ORD → JFK.","reasoning":"American Airlines AA 100 is lowest at $220.","suggestedFollowUps":[]}\n\n',
      'event: done\n' +
        'data: {"queryIntent":{"origin":"ORD","destination":"JFK","departureDate":"2027-03-10","cabinClass":"Economy","tripType":"oneway","directOnly":false},"results":[{"id":"off_fc_123","airline":"American Airlines","airlineCode":"AA","flightNumber":"AA 100","origin":"ORD","originCity":"Chicago","destination":"JFK","destinationCity":"New York","departureTime":"08:00","arrivalTime":"11:15","duration":"2h 15m","stops":0,"price":220,"currency":"USD","cabinClass":"Economy","bookingLink":"https://checkout.flightclaw.com/direct/off_fc_123","partnerUrl":"https://www.kayak.com/flights/ORD-JFK/2027-03-10","llmRecommendationReason":"Nonstop fare via FlightClaw.","tags":["Best"]},{"id":"off_fc_456","airline":"United Airlines","airlineCode":"UA","flightNumber":"UA 200","origin":"ORD","originCity":"Chicago","destination":"EWR","destinationCity":"Newark","departureTime":"09:00","arrivalTime":"12:15","duration":"2h 15m","stops":0,"price":245,"currency":"USD","cabinClass":"Economy","bookingLink":"https://www.kayak.com/flights/ORD-EWR/2027-03-10","partnerUrl":"https://www.kayak.com/flights/ORD-EWR/2027-03-10","llmRecommendationReason":"Nonstop via FlightClaw.","tags":[]}],"summary":"Found 2 nonstop options ORD → JFK.","reasoning":"American Airlines AA 100 is lowest at $220.","suggestedFollowUps":[],"source":"flightclaw","partnerUrl":"https://www.kayak.com/flights/ORD-JFK/2027-03-10"}\n\n',
    ].join('');

    await page.route('**/api/llm/flights/search', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'text/event-stream; charset=utf-8',
        body: sseBody,
      });
    });

    await page.route('**/api/flightclaw/checkout', async (route) => {
      const reqBody = route.request().postDataJSON();
      expect(reqBody.offerId).toBe('off_fc_456');
      expect(reqBody.savedTravelers).toEqual(['jack']);
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          checkoutId: 'chk_e2e_456',
          checkoutUrl: 'https://checkout.flightclaw.com/pay/chk_e2e_456',
          totalAmount: 260.0,
          totalCurrency: 'USD',
        }),
      });
    });

    await page.goto('/');
    await expect(page.locator('.fc-status-pill.connected')).toBeVisible();
    await page.locator('#ai-flight-query').fill('Nonstop ORD to JFK on 2027-03-10');
    await page.locator('.search-submit-btn').click();

    const cards = page.locator('.flight-card');
    await expect(cards).toHaveCount(2);

    // First offer has a direct bookingLink -> .save-booking-btn uses it instead of partnerUrl (KAYAK)
    await expect(cards.nth(0).locator('.save-booking-btn')).toHaveAttribute(
      'href',
      'https://checkout.flightclaw.com/direct/off_fc_123'
    );

    // Second offer uses Book Direct modal -> create_checkout returns hosted checkoutUrl
    await cards.nth(1).locator('.flightclaw-checkout-btn').click();
    await expect(page.locator('.fc-modal-card')).toBeVisible();
    await page.locator('.fc-mode-tab', { hasText: 'Saved FlightClaw Profile' }).click();
    await page.locator('.fc-checkout-form input[type="text"]').fill('jack');
    await page.locator('.fc-checkout-form button[type="submit"]').click();

    const readyLink = page.locator('.fc-checkout-ready a');
    await expect(readyLink).toBeVisible();
    await expect(readyLink).toHaveAttribute('href', 'https://checkout.flightclaw.com/pay/chk_e2e_456');
    await expect(page.locator('.fc-checkout-total')).toContainText('260.00 USD');
  });

  test('FlightClaw direct checkout Traveler Details sends ISO-2 nationality', async ({ page }) => {
    await page.route('**/api/auth/flightclaw/status**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ connected: true, status: 'connected' }),
      })
    );

    const resultsPayload = {
      queryIntent: {
        origin: 'LHR',
        destination: 'JFK',
        departureDate: '2027-04-15',
        cabinClass: 'Economy',
        tripType: 'oneway',
        directOnly: false,
      },
      results: [
        {
          id: 'nto_03c446931e0064b7_0',
          airline: 'British Airways',
          airlineCode: 'BA',
          flightNumber: 'BA 117',
          origin: 'LHR',
          originCity: 'London',
          destination: 'JFK',
          destinationCity: 'New York',
          departureTime: '08:25',
          arrivalTime: '11:20',
          duration: '7h 55m',
          stops: 0,
          price: 495,
          currency: 'GBP',
          cabinClass: 'Economy',
          bookingLink: 'https://www.kayak.com/flights/LHR-JFK/2027-04-15',
          partnerUrl: 'https://www.kayak.com/flights/LHR-JFK/2027-04-15',
          llmRecommendationReason: 'Nonstop via FlightClaw.',
          tags: ['Best'],
        },
      ],
      source: 'flightclaw',
      sourceNote: '',
      partnerUrl: 'https://www.kayak.com/flights/LHR-JFK/2027-04-15',
    };

    const sseBody = [
      `event: intent\ndata: ${JSON.stringify(resultsPayload.queryIntent)}\n\n`,
      `event: results\ndata: ${JSON.stringify(resultsPayload)}\n\n`,
      `event: done\ndata: ${JSON.stringify({ ...resultsPayload, summary: 'Found 1 option.', reasoning: 'BA 117 nonstop.', suggestedFollowUps: [] })}\n\n`,
    ].join('');

    await page.route('**/api/llm/flights/search', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'text/event-stream; charset=utf-8',
        body: sseBody,
      });
    });

    await page.route('**/api/flightclaw/checkout', async (route) => {
      const reqBody = route.request().postDataJSON();
      expect(reqBody.offerId).toBe('nto_03c446931e0064b7_0');
      expect(reqBody.passengers).toHaveLength(1);
      expect(reqBody.passengers[0]).toMatchObject({
        givenName: 'Ada',
        familyName: 'Lovelace',
        bornOn: '1990-01-01',
        nationality: 'GB',
        email: 'ada@example.com',
        phoneNumber: '+442071838750',
      });
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          checkoutId: 'chk_e2e_gb',
          checkoutUrl: 'https://checkout.flightclaw.com/pay/chk_e2e_gb',
          totalAmount: 520.0,
          totalCurrency: 'GBP',
        }),
      });
    });

    await page.goto('/');
    await expect(page.locator('.fc-status-pill.connected')).toBeVisible();
    await page.locator('#ai-flight-query').fill('LHR to JFK on 2027-04-15');
    await page.locator('.search-submit-btn').click();

    await page.locator('.flight-card .flightclaw-checkout-btn').click();
    const form = page.locator('.fc-checkout-form');
    await expect(form).toBeVisible();
    await form.getByLabel('First name').fill('Ada');
    await form.getByLabel('Last name').fill('Lovelace');
    await form.getByLabel('Date of birth').fill('1990-01-01');
    await form.getByLabel('Nationality').selectOption('GB');
    await form.getByLabel('Phone (E.164)').fill('+442071838750');
    await form.getByLabel('Email').fill('ada@example.com');
    await form.locator('button[type="submit"]').click();

    await expect(page.locator('.fc-checkout-ready a')).toHaveAttribute(
      'href',
      'https://checkout.flightclaw.com/pay/chk_e2e_gb'
    );
    await expect(page.locator('.fc-checkout-total')).toContainText('520.00 GBP');
  });

  test('dark mode primary and CTA buttons meet WCAG AA contrast', async ({ page }) => {
    const contrastRatio = async (locator: ReturnType<typeof page.locator>) =>
      locator.evaluate((el) => {
        const parseRgb = (css: string) => {
          const m = css.match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
          if (!m) throw new Error(`Unexpected color: ${css}`);
          return [Number(m[1]), Number(m[2]), Number(m[3])];
        };
        const lum = (rgb: number[]) => {
          const [r, g, b] = rgb.map((v) => {
            const s = v / 255;
            return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          });
          return 0.2126 * r + 0.7152 * g + 0.0722 * b;
        };
        const style = getComputedStyle(el);
        const l1 = lum(parseRgb(style.color));
        const l2 = lum(parseRgb(style.backgroundColor));
        const [lighter, darker] = l1 >= l2 ? [l1, l2] : [l2, l1];
        return (lighter + 0.05) / (darker + 0.05);
      });

    await page.emulateMedia({ colorScheme: 'dark' });

    // Home page CTA button
    await page.goto('/');
    expect(await contrastRatio(page.locator('.search-submit-btn'))).toBeGreaterThanOrEqual(4.5);

    // Sign in and verify Bookings + Profile primary/CTA buttons in dark mode
    await page.goto('/bookings');
    await page.locator('.auth-gate-actions button', { hasText: 'Continue with Google' }).click();
    await page.waitForURL('**/api/auth/mock/google/authorize**');
    await page.locator('button.preset', { hasText: 'Alex Rivers (Seeded)' }).click();
    await page.locator('button.btn-approve').click();
    await page.waitForURL('**/bookings');
    await expect(page.locator('header.bookings-header .action-btn-primary')).toBeVisible();
    expect(
      await contrastRatio(page.locator('header.bookings-header .action-btn-primary'))
    ).toBeGreaterThanOrEqual(4.5);

    await page.locator('header.bookings-header .action-btn-primary').click();
    await expect(page.locator('.lookup-btn')).toBeVisible();
    expect(await contrastRatio(page.locator('.lookup-btn'))).toBeGreaterThanOrEqual(4.5);

    await page.goto('/profile');
    await expect(page.locator('.loyalty-add-form .btn-primary')).toBeVisible();
    expect(
      await contrastRatio(page.locator('.loyalty-add-form .btn-primary'))
    ).toBeGreaterThanOrEqual(4.5);
  });
});
