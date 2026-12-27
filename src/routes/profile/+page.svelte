<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import type { CreditCardSpec, LoyaltyProgram, LoyaltyStatus, PaymentCard } from '$lib/types';
  import { authState, initAuth, startOAuthLogin, demoLogin } from '$lib/auth.svelte';

  type ToastKind = 'success' | 'error';

  interface ToastState {
    id: number;
    kind: ToastKind;
    message: string;
  }

  let loyaltyPrograms = $state<LoyaltyProgram[]>([]);
  let userLoyalty = $state<LoyaltyStatus[]>([]);
  let cardCatalog = $state<CreditCardSpec[]>([]);
  let userCards = $state<PaymentCard[]>([]);

  let loading = $state(true);
  let toast = $state<ToastState | null>(null);
  let toastTimer: ReturnType<typeof setTimeout> | undefined;

  let loyaltyLoadFailed = $state(false);
  let cardsLoadFailed = $state(false);
  let loyaltyRetrying = $state(false);
  let cardsRetrying = $state(false);

  // Loyalty form
  let loyaltyAirline = $state('BA');
  let loyaltyTier = $state('General Member');
  let loyaltyMemberNum = $state('');
  let loyaltySaving = $state(false);
  let deletingLoyaltyId = $state<string | null>(null);

  // Card form
  let selectedCardSlug = $state('chase_sapphire_reserve');
  let cardIsDefault = $state(true);
  let cardSaving = $state(false);
  let deletingCardId = $state<string | null>(null);

  let lastUserId = $state<string | null>(null);

  const selectedProgramTiers = $derived(
    loyaltyPrograms.find((p) => p.airlineCode === loyaltyAirline)?.tiers || []
  );

  function showToast(kind: ToastKind, message: string) {
    if (toastTimer) clearTimeout(toastTimer);
    const id = Date.now() + Math.random();
    toast = { id, kind, message };
    toastTimer = setTimeout(() => {
      if (toast?.id === id) toast = null;
      toastTimer = undefined;
    }, 4000);
  }

  function dismissToast() {
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = undefined;
    toast = null;
  }

  onDestroy(() => {
    if (toastTimer) clearTimeout(toastTimer);
  });

  function formatAllianceTier(allianceTier?: string): string {
    switch (allianceTier) {
      case 'oneworld_ruby': return 'oneworld Ruby';
      case 'oneworld_sapphire': return 'oneworld Sapphire';
      case 'oneworld_emerald': return 'oneworld Emerald';
      case 'star_silver': return 'Star Alliance Silver';
      case 'star_gold': return 'Star Alliance Gold';
      case 'skyteam_elite': return 'SkyTeam Elite';
      case 'skyteam_elite_plus': return 'SkyTeam Elite Plus';
      default: return allianceTier || '';
    }
  }

  async function fetchJson<T>(url: string, authenticated = false): Promise<T> {
    const res = await fetch(url, authenticated ? { credentials: 'same-origin' } : undefined);
    if (!res.ok) throw new Error(`Request failed with status ${res.status}`);
    return (await res.json()) as T;
  }

  async function fetchLoyaltyData(): Promise<boolean> {
    const [programsRes, statusesRes] = await Promise.allSettled([
      fetchJson<{ programs?: LoyaltyProgram[] }>('/api/loyalty/programs'),
      fetchJson<{ statuses?: LoyaltyStatus[] }>('/api/profile/loyalty', true),
    ]);

    let failed = false;
    if (programsRes.status === 'fulfilled') {
      loyaltyPrograms = programsRes.value.programs || [];
      const selectedProgram = loyaltyPrograms.find((p) => p.airlineCode === loyaltyAirline);
      if (!selectedProgram && loyaltyPrograms.length > 0) {
        loyaltyAirline = loyaltyPrograms[0].airlineCode;
        loyaltyTier = loyaltyPrograms[0].tiers?.[0]?.tier || '';
      } else if (
        selectedProgram &&
        !selectedProgram.tiers.some((t) => t.tier === loyaltyTier)
      ) {
        loyaltyTier = selectedProgram.tiers[0]?.tier || '';
      }
    } else {
      failed = true;
    }

    if (statusesRes.status === 'fulfilled') {
      userLoyalty = statusesRes.value.statuses || [];
    } else {
      failed = true;
    }

    return !failed;
  }

  async function fetchCardsData(): Promise<boolean> {
    const [catalogRes, cardsRes] = await Promise.allSettled([
      fetchJson<{ cards?: CreditCardSpec[] }>('/api/cards/catalog'),
      fetchJson<{ cards?: PaymentCard[] }>('/api/profile/cards', true),
    ]);

    let failed = false;
    if (catalogRes.status === 'fulfilled') {
      cardCatalog = catalogRes.value.cards || [];
      if (
        cardCatalog.length > 0 &&
        !cardCatalog.some((card) => card.slug === selectedCardSlug)
      ) {
        selectedCardSlug = cardCatalog[0].slug;
      }
    } else {
      failed = true;
    }

    if (cardsRes.status === 'fulfilled') {
      userCards = cardsRes.value.cards || [];
    } else {
      failed = true;
    }

    return !failed;
  }

  async function loadProfileData() {
    loading = true;
    loyaltyLoadFailed = false;
    cardsLoadFailed = false;
    try {
      const [loyaltyOk, cardsOk] = await Promise.all([fetchLoyaltyData(), fetchCardsData()]);
      loyaltyLoadFailed = !loyaltyOk;
      cardsLoadFailed = !cardsOk;
    } finally {
      loading = false;
    }
  }

  async function retryLoyaltyLoad() {
    if (loyaltyRetrying) return;
    loyaltyRetrying = true;
    try {
      const ok = await fetchLoyaltyData();
      loyaltyLoadFailed = !ok;
    } finally {
      loyaltyRetrying = false;
    }
  }

  async function retryCardsLoad() {
    if (cardsRetrying) return;
    cardsRetrying = true;
    try {
      const ok = await fetchCardsData();
      cardsLoadFailed = !ok;
    } finally {
      cardsRetrying = false;
    }
  }

  async function saveLoyaltyStatus(e: Event) {
    e.preventDefault();
    if (!loyaltyAirline || !loyaltyTier || loyaltySaving) return;
    loyaltySaving = true;
    try {
      const res = await fetch('/api/profile/loyalty', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({
          airlineCode: loyaltyAirline,
          tier: loyaltyTier,
          memberNumber: loyaltyMemberNum.trim(),
        }),
      });
      if (!res.ok) throw new Error('Save failed');
      const payload = (await res.json()) as { status?: LoyaltyStatus };
      if (!payload.status) throw new Error('Save failed');

      const saved = payload.status;
      const existingIndex = userLoyalty.findIndex(
        (s) => s.id === saved.id || s.airlineCode === saved.airlineCode
      );
      if (existingIndex === -1) {
        userLoyalty = [...userLoyalty, saved];
      } else {
        userLoyalty = userLoyalty.map((s, i) => (i === existingIndex ? saved : s));
      }

      loyaltyMemberNum = '';
      showToast('success', `Saved ${saved.airlineCode} ${saved.tier} to your profile.`);
    } catch {
      showToast('error', 'Could not save loyalty status.');
    } finally {
      loyaltySaving = false;
    }
  }

  async function deleteLoyaltyStatus(id: string) {
    if (deletingLoyaltyId) return;
    deletingLoyaltyId = id;
    try {
      const res = await fetch(`/api/profile/loyalty/${id}`, {
        method: 'DELETE',
        credentials: 'same-origin',
      });
      if (!res.ok) throw new Error('Delete failed');
      userLoyalty = userLoyalty.filter((s) => s.id !== id);
      showToast('success', 'Removed airline loyalty status.');
    } catch {
      showToast('error', 'Could not remove airline loyalty status.');
    } finally {
      deletingLoyaltyId = null;
    }
  }

  async function savePaymentCard(e: Event) {
    e.preventDefault();
    if (!selectedCardSlug || cardSaving) return;
    cardSaving = true;
    try {
      const res = await fetch('/api/profile/cards', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({
          cardSlug: selectedCardSlug,
          isDefault: cardIsDefault,
        }),
      });
      if (!res.ok) throw new Error('Save failed');
      const payload = (await res.json()) as { card?: PaymentCard };
      if (!payload.card) throw new Error('Save failed');

      const saved = payload.card;
      const existingIndex = userCards.findIndex(
        (c) => c.id === saved.id || c.cardSlug === saved.cardSlug
      );
      let nextCards =
        existingIndex === -1
          ? [...userCards, saved]
          : userCards.map((c, i) => (i === existingIndex ? saved : c));
      if (saved.isDefault) {
        nextCards = nextCards.map((c) => (c.id === saved.id ? c : { ...c, isDefault: false }));
      }
      userCards = nextCards;

      showToast('success', 'Saved travel credit card to your profile.');
    } catch {
      showToast('error', 'Could not save credit card.');
    } finally {
      cardSaving = false;
    }
  }

  async function deletePaymentCard(id: string) {
    if (deletingCardId) return;
    deletingCardId = id;
    try {
      const res = await fetch(`/api/profile/cards/${id}`, {
        method: 'DELETE',
        credentials: 'same-origin',
      });
      if (!res.ok) throw new Error('Delete failed');
      userCards = userCards.filter((c) => c.id !== id);
      showToast('success', 'Removed credit card.');
    } catch {
      showToast('error', 'Could not remove credit card.');
    } finally {
      deletingCardId = null;
    }
  }

  onMount(() => {
    initAuth();
  });

  $effect(() => {
    if (!authState.initialized) return;
    if (authState.user) {
      if (lastUserId !== authState.user.id) {
        lastUserId = authState.user.id;
        dismissToast();
        void loadProfileData();
      }
    } else {
      lastUserId = null;
      userLoyalty = [];
      userCards = [];
      loading = false;
      loyaltyLoadFailed = false;
      cardsLoadFailed = false;
      dismissToast();
    }
  });
</script>

<svelte:head>
  <title>Profile — Travel App</title>
</svelte:head>

{#if !authState.initialized || authState.loading}
  <div class="auth-gate-wrapper">
    <div class="auth-gate-card">
      <div class="spinner"></div>
      <p>Checking your session...</p>
    </div>
  </div>
{:else if !authState.user}
  <div class="auth-gate-wrapper">
    <div class="auth-gate-card">
      <div class="auth-gate-icon">🪪</div>
      <h1>Sign in to Manage Your Travel Profile</h1>
      <p class="auth-gate-desc">
        Save your airline frequent-flyer statuses and travel credit cards so bookings automatically calculate baggage perks, seat access, and rewards.
      </p>
      <div class="auth-gate-actions">
        <button class="btn-primary" onclick={() => startOAuthLogin('google', '/profile')}>Continue with Google</button>
        <button class="btn-secondary" onclick={() => startOAuthLogin('github', '/profile')}>Continue with GitHub</button>
      </div>
      {#if authState.demoLoginEnabled}
        <button class="demo-btn" onclick={() => demoLogin()}>Dev Bypass: Continue as Demo User</button>
      {/if}
    </div>
  </div>
{:else}
  <div class="profile-page">
    <header class="profile-header">
      <div class="header-container">
        <div>
          <h1>Travel Profile &amp; Rewards</h1>
          <p class="subtitle">
            Manage your airline loyalty tiers and travel credit cards for <strong>{authState.user.name}</strong> ({authState.user.email}).
          </p>
        </div>
        <a href="/bookings" class="btn-secondary">← Back to Bookings</a>
      </div>
    </header>

    <div class="profile-container">
      {#if toast}
        <div
          class="toast-bar"
          class:toast-error={toast.kind === 'error'}
          class:toast-success={toast.kind === 'success'}
          role={toast.kind === 'error' ? 'alert' : 'status'}
          aria-live={toast.kind === 'error' ? 'assertive' : 'polite'}
        >
          <span class="toast-content">
            <span class="toast-icon" aria-hidden="true">{toast.kind === 'error' ? '⚠' : '✓'}</span>
            <span>{toast.message}</span>
          </span>
          <button
            type="button"
            class="toast-close"
            aria-label="Dismiss notification"
            onclick={dismissToast}
          >✕</button>
        </div>
      {/if}

      {#if loading}
        <p class="muted-note">Loading profile settings…</p>
      {:else}
        <div class="profile-grid">
          <!-- Airline Loyalty Programs -->
          <section class="panel">
            <h2>✈️ Airline Loyalty Programs</h2>
            <p class="panel-desc">
              Partner airlines in the same alliance (oneworld, Star Alliance, SkyTeam) automatically inherit reciprocal baggage, seat selection, and Avios/miles estimates.
            </p>

            {#if loyaltyLoadFailed}
              <div class="section-error" role="alert">
                <div>
                  <strong>Couldn't load your airline loyalty data.</strong>
                  <p>Check your connection and retry — saved statuses are still on your account.</p>
                </div>
                <button
                  type="button"
                  class="btn-secondary retry-btn"
                  disabled={loyaltyRetrying}
                  onclick={retryLoyaltyLoad}
                >
                  {loyaltyRetrying ? 'Retrying…' : 'Retry'}
                </button>
              </div>
            {:else}
              {#if userLoyalty.length > 0}
                <div class="item-list">
                  {#each userLoyalty as st (st.id)}
                    <div class="saved-item">
                      <div class="item-info">
                        <strong>{st.airlineName || st.airlineCode} · {st.tier}</strong>
                        <span class="item-meta">
                          {st.programName}
                          {#if st.allianceTier}
                            · {formatAllianceTier(st.allianceTier)}
                          {:else}
                            · no elite status
                          {/if}
                          {#if st.memberNumber} · #{st.memberNumber}{/if}
                        </span>                      </div>
                      <button
                        type="button"
                        class="btn-remove"
                        disabled={deletingLoyaltyId !== null}
                        onclick={() => deleteLoyaltyStatus(st.id)}
                      >
                        {deletingLoyaltyId === st.id ? 'Removing…' : 'Remove'}
                      </button>
                    </div>
                  {/each}
                </div>
              {:else}
                <div class="empty-box">No airline statuses saved yet (e.g. British Airways · Bronze, or United · General Member).</div>
              {/if}

              <form class="add-form loyalty-add-form" onsubmit={saveLoyaltyStatus}>
                <div class="form-row">
                  <label class="form-group">
                    <span>Airline</span>
                    <select
                      bind:value={loyaltyAirline}
                      onchange={() => {
                        const tiers = loyaltyPrograms.find((p) => p.airlineCode === loyaltyAirline)?.tiers || [];
                        loyaltyTier = tiers[0]?.tier || '';
                      }}
                    >
                      {#each loyaltyPrograms as prog}
                        <option value={prog.airlineCode}>{prog.airlineName} ({prog.airlineCode})</option>
                      {/each}
                    </select>
                  </label>

                  <label class="form-group">
                    <span>Status Tier</span>
                    <select bind:value={loyaltyTier}>
                      {#each selectedProgramTiers as t}
                        <option value={t.tier}>
                          {t.tier}{t.allianceTier
                            ? ` (${formatAllianceTier(t.allianceTier)})`
                            : ' (no elite status)'}
                        </option>
                      {/each}
                    </select>
                  </label>
                </div>

                <label class="form-group">
                  <span>Membership Number (Optional)</span>
                  <input type="text" bind:value={loyaltyMemberNum} placeholder="e.g. 12345678" />
                </label>

                <button type="submit" class="btn-primary" disabled={loyaltySaving || !loyaltyTier}>
                  {loyaltySaving ? 'Saving…' : 'Save Airline Status'}
                </button>
              </form>
            {/if}
          </section>

          <!-- Travel Credit Cards -->
          <section class="panel">
            <h2>💳 Travel Credit Cards</h2>
            <p class="panel-desc">
              Save the cards you book travel with to estimate points, cash value, and built-in trip/baggage protections on every reservation.
            </p>

            {#if cardsLoadFailed}
              <div class="section-error" role="alert">
                <div>
                  <strong>Couldn't load your travel credit cards.</strong>
                  <p>Check your connection and retry — saved cards are still on your account.</p>
                </div>
                <button
                  type="button"
                  class="btn-secondary retry-btn"
                  disabled={cardsRetrying}
                  onclick={retryCardsLoad}
                >
                  {cardsRetrying ? 'Retrying…' : 'Retry'}
                </button>
              </div>
            {:else}
              {#if userCards.length > 0}
                <div class="item-list">
                  {#each userCards as card (card.id)}
                    {@const spec = cardCatalog.find((c) => c.slug === card.cardSlug)}
                    <div class="saved-item">
                      <div class="item-info">
                        <div class="card-title-row">
                          <strong>{card.cardName}</strong>
                          {#if card.isDefault}
                            <span class="default-pill">Default</span>
                          {/if}
                        </div>
                        {#if spec}
                          <span class="item-meta">
                            {spec.flightMultiplier}x flights · {spec.travelMultiplier}x travel ({spec.pointsCurrency})
                          </span>
                        {/if}
                      </div>
                      <button
                        type="button"
                        class="btn-remove"
                        disabled={deletingCardId !== null}
                        onclick={() => deletePaymentCard(card.id)}
                      >
                        {deletingCardId === card.id ? 'Removing…' : 'Remove'}
                      </button>
                    </div>
                  {/each}
                </div>
              {:else}
                <div class="empty-box">No travel credit cards saved yet (e.g. Chase Sapphire Reserve).</div>
              {/if}

              <form class="add-form card-add-form" onsubmit={savePaymentCard}>
                <label class="form-group">
                  <span>Credit Card</span>
                  <select bind:value={selectedCardSlug}>
                    {#each cardCatalog as card}
                      <option value={card.slug}>
                        {card.name} ({card.flightMultiplier}x flights · {card.pointsCurrency})
                      </option>
                    {/each}
                  </select>
                </label>

                <label class="checkbox-row">
                  <input type="checkbox" bind:checked={cardIsDefault} />
                  <span>Use as default card for new bookings</span>
                </label>

                <button type="submit" class="btn-primary" disabled={cardSaving}>
                  {cardSaving ? 'Saving…' : 'Save Credit Card'}
                </button>
              </form>
            {/if}
          </section>
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  .profile-page {
    display: flex;
    flex-direction: column;
    gap: 1.5rem;
    padding-bottom: 3rem;
  }

  .profile-header {
    background-color: var(--surface);
    border-bottom: 1px solid var(--border);
    padding: 2rem 1.5rem;
  }

  .header-container,
  .profile-container {
    max-width: 1100px;
    margin: 0 auto;
    width: 100%;
    padding: 0 1.5rem;
  }

  .header-container {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    flex-wrap: wrap;
  }

  h1 {
    margin: 0 0 0.35rem;
    font-size: 1.65rem;
    font-family: var(--font-display);
  }

  .subtitle {
    margin: 0;
    color: var(--text-muted);
    font-size: 0.92rem;
  }

  .profile-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(340px, 1fr));
    gap: 1.25rem;
  }

  .panel {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 1.35rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    box-shadow: var(--shadow-sm);
  }

  .panel h2 {
    margin: 0;
    font-size: 1.15rem;
  }

  .panel-desc {
    margin: 0;
    font-size: 0.85rem;
    color: var(--text-muted);
    line-height: 1.45;
  }

  .item-list {
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
  }

  .saved-item {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.65rem 0.85rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background-color: var(--surface-alt);
  }

  .item-info {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    font-size: 0.88rem;
  }

  .card-title-row {
    display: flex;
    align-items: center;
    gap: 0.45rem;
  }

  .default-pill {
    font-size: 0.7rem;
    font-weight: 700;
    padding: 0.12rem 0.45rem;
    border-radius: 999px;
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
  }

  .item-meta {
    font-size: 0.78rem;
    color: var(--text-muted);
  }

  .empty-box {
    font-size: 0.84rem;
    color: var(--text-muted);
    padding: 0.75rem;
    border: 1px dashed var(--border);
    border-radius: var(--radius-sm);
  }

  .section-error {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.75rem;
    padding: 0.85rem 1rem;
    border: 1px solid var(--danger);
    border-radius: var(--radius-sm);
    background-color: var(--danger-soft);
  }

  .section-error strong {
    display: block;
    color: var(--danger);
    font-size: 0.9rem;
  }

  .section-error p {
    margin: 0.25rem 0 0;
    color: var(--text);
    font-size: 0.82rem;
    line-height: 1.45;
  }

  .section-error .retry-btn {
    padding: 0.4rem 0.8rem;
    font-size: 0.8rem;
  }

  .section-error .retry-btn:disabled {
    opacity: 0.65;
    cursor: progress;
  }

  .add-form {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    padding-top: 0.75rem;
    border-top: 1px solid var(--border);
  }

  .form-row {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0.75rem;
  }

  .form-group {
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
    min-width: 0;
    font-size: 0.82rem;
    font-weight: 600;
    color: var(--text-muted);
  }

  .form-group input,
  .form-group select {
    width: 100%;
    min-width: 0;
    padding: 0.55rem 0.7rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background-color: var(--surface);
    color: var(--text);
    font-size: 0.88rem;
  }

  @media (max-width: 640px) {
    .form-row {
      grid-template-columns: 1fr;
    }
  }

  .checkbox-row {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.85rem;
    color: var(--text);
    cursor: pointer;
  }

  .btn-primary {
    padding: 0.6rem 1rem;
    border-radius: var(--radius-sm);
    border: none;
    background-color: var(--brand-primary);
    color: var(--brand-primary-contrast);
    font-weight: 600;
    cursor: pointer;
    align-self: flex-start;
  }

  .btn-primary:hover:not(:disabled) {
    background-color: var(--brand-primary-hover);
  }

  .btn-secondary {
    padding: 0.55rem 0.9rem;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background-color: var(--surface);
    color: var(--text);
    font-weight: 600;
    font-size: 0.85rem;
    text-decoration: none;
    cursor: pointer;
  }

  .btn-remove {
    padding: 0.3rem 0.6rem;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background-color: var(--surface);
    color: var(--danger);
    font-size: 0.78rem;
    font-weight: 600;
    cursor: pointer;
  }

  .btn-remove:disabled {
    opacity: 0.65;
    cursor: not-allowed;
  }

  .toast-bar {
    position: fixed;
    left: 50%;
    bottom: 1.5rem;
    transform: translateX(-50%);
    z-index: 1200;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    width: max-content;
    max-width: min(460px, calc(100vw - 2rem));
    padding: 0.75rem 1rem;
    border: 1px solid transparent;
    border-radius: var(--radius-sm);
    box-shadow: var(--shadow-lg);
    font-weight: 600;
    font-size: 0.88rem;
    line-height: 1.35;
  }

  .toast-success {
    background-color: var(--success-soft);
    background-color: color-mix(in srgb, var(--success) 12%, var(--surface));
    border-color: var(--success);
    color: var(--success);
  }

  .toast-error {
    background-color: var(--danger-soft);
    background-color: color-mix(in srgb, var(--danger) 12%, var(--surface));
    border-color: var(--danger);
    color: var(--danger);
  }

  .toast-content {
    display: inline-flex;
    align-items: flex-start;
    gap: 0.45rem;
    min-width: 0;
  }

  .toast-icon {
    flex-shrink: 0;
  }

  .toast-close {
    flex-shrink: 0;
    background: none;
    border: none;
    color: inherit;
    cursor: pointer;
    font-size: 0.95rem;
    line-height: 1;
    padding: 0.15rem;
  }

  .toast-close:hover {
    opacity: 0.75;
  }

  @media (max-width: 960px) {
    .toast-bar {
      bottom: calc(5rem + env(safe-area-inset-bottom, 0px));
      max-width: calc(100vw - 2rem);
    }
  }

  .auth-gate-wrapper {
    display: flex;
    justify-content: center;
    padding: 4rem 1.5rem;
  }

  .auth-gate-card {
    max-width: 460px;
    width: 100%;
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 2rem;
    text-align: center;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    align-items: center;
  }

  .auth-gate-icon {
    font-size: 2.2rem;
  }

  .auth-gate-desc {
    margin: 0;
    color: var(--text-muted);
    font-size: 0.9rem;
  }

  .auth-gate-actions {
    display: flex;
    gap: 0.75rem;
    flex-wrap: wrap;
    justify-content: center;
  }

  .demo-btn {
    background: none;
    border: 1px dashed var(--border);
    padding: 0.45rem 0.8rem;
    border-radius: var(--radius-sm);
    color: var(--text-muted);
    cursor: pointer;
  }
</style>
