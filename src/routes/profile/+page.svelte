<script lang="ts">
  import { onMount } from 'svelte';
  import type { CreditCardSpec, LoyaltyProgram, LoyaltyStatus, PaymentCard } from '$lib/types';
  import { authState, initAuth, startOAuthLogin, demoLogin } from '$lib/auth.svelte';

  let loyaltyPrograms = $state<LoyaltyProgram[]>([]);
  let userLoyalty = $state<LoyaltyStatus[]>([]);
  let cardCatalog = $state<CreditCardSpec[]>([]);
  let userCards = $state<PaymentCard[]>([]);

  let loading = $state(true);
  let toastMessage = $state<string | null>(null);

  // Loyalty form
  let loyaltyAirline = $state('BA');
  let loyaltyTier = $state('Bronze');
  let loyaltyMemberNum = $state('');
  let loyaltySaving = $state(false);

  // Card form
  let selectedCardSlug = $state('chase_sapphire_reserve');
  let cardIsDefault = $state(true);
  let cardSaving = $state(false);

  let lastUserId = $state<string | null>(null);

  const selectedProgramTiers = $derived(
    loyaltyPrograms.find((p) => p.airlineCode === loyaltyAirline)?.tiers || []
  );

  function showToast(msg: string) {
    toastMessage = msg;
    setTimeout(() => {
      if (toastMessage === msg) toastMessage = null;
    }, 3500);
  }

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

  async function loadProfileData() {
    loading = true;
    try {
      const [progRes, loyRes, catRes, cardRes] = await Promise.all([
        fetch('/api/loyalty/programs'),
        fetch('/api/profile/loyalty', { credentials: 'same-origin' }),
        fetch('/api/cards/catalog'),
        fetch('/api/profile/cards', { credentials: 'same-origin' }),
      ]);
      if (progRes.ok) loyaltyPrograms = (await progRes.json()).programs || [];
      if (loyRes.ok) userLoyalty = (await loyRes.json()).statuses || [];
      if (catRes.ok) cardCatalog = (await catRes.json()).cards || [];
      if (cardRes.ok) userCards = (await cardRes.json()).cards || [];
    } finally {
      loading = false;
    }
  }

  async function saveLoyaltyStatus(e: Event) {
    e.preventDefault();
    if (!loyaltyAirline || !loyaltyTier) return;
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
      await loadProfileData();
      loyaltyMemberNum = '';
      showToast(`Saved ${loyaltyAirline} ${loyaltyTier} to your profile.`);
    } catch {
      showToast('Could not save loyalty status.');
    } finally {
      loyaltySaving = false;
    }
  }

  async function deleteLoyaltyStatus(id: string) {
    const res = await fetch(`/api/profile/loyalty/${id}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    });
    if (res.ok) {
      userLoyalty = userLoyalty.filter((s) => s.id !== id);
      showToast('Removed airline loyalty status.');
    }
  }

  async function savePaymentCard(e: Event) {
    e.preventDefault();
    if (!selectedCardSlug) return;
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
      await loadProfileData();
      showToast('Saved travel credit card to your profile.');
    } catch {
      showToast('Could not save credit card.');
    } finally {
      cardSaving = false;
    }
  }

  async function deletePaymentCard(id: string) {
    const res = await fetch(`/api/profile/cards/${id}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    });
    if (res.ok) {
      userCards = userCards.filter((c) => c.id !== id);
      showToast('Removed credit card.');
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
        loadProfileData();
      }
    } else {
      lastUserId = null;
      userLoyalty = [];
      userCards = [];
      loading = false;
    }
  });
</script>

<svelte:head>
  <title>Profile | Travel App</title>
</svelte:head>

{#if !authState.initialized || authState.loading}
  <div class="auth-gate-wrapper">
    <div class="auth-gate-card">
      <div class="spinner" aria-hidden="true"></div>
      <p>Checking your session…</p>
    </div>
  </div>
{:else if !authState.user}
  <div class="auth-gate-wrapper">
    <div class="auth-gate-card">
      <div class="auth-gate-icon" aria-hidden="true">
        <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="square">
          <rect x="3" y="5" width="18" height="14"/>
          <circle cx="9" cy="12" r="2"/>
          <path d="M14 10h4M14 14h4"/>
        </svg>
      </div>
      <h1>Sign in to Manage Your Travel Profile</h1>
      <p class="auth-gate-desc">
        Save your airline frequent-flyer statuses and travel credit cards so bookings automatically calculate baggage perks, seat access, and rewards.
      </p>
      <div class="auth-gate-actions">
        <button type="button" class="btn-primary" onclick={() => startOAuthLogin('google', '/profile')}>Continue with Google</button>
        <button type="button" class="btn-secondary" onclick={() => startOAuthLogin('github', '/profile')}>Continue with GitHub</button>
      </div>
      {#if authState.demoLoginEnabled}
        <button type="button" class="demo-btn" onclick={() => demoLogin()}>Dev Bypass: Continue as Demo User</button>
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
        <a href="/bookings" class="btn-secondary">Back to Bookings</a>
      </div>
    </header>

    <div class="profile-container">
      {#if toastMessage}
        <div class="toast-bar" role="status">
          <span>{toastMessage}</span>
          <button type="button" class="toast-close" onclick={() => (toastMessage = null)} aria-label="Dismiss notification">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="square" aria-hidden="true">
              <path d="M18 6 6 18M6 6l12 12"/>
            </svg>
          </button>
        </div>
      {/if}

      {#if loading}
        <p class="muted-note">Loading profile settings…</p>
      {:else}
        <div class="profile-grid">
          <!-- Airline Loyalty Programs -->
          <section class="panel">
            <h2>Airline Loyalty Programs</h2>
            <p class="panel-desc">
              Partner airlines in the same alliance (oneworld, Star Alliance, SkyTeam) automatically inherit reciprocal baggage, seat selection, and Avios/miles estimates.
            </p>

            {#if userLoyalty.length > 0}
              <div class="item-list">
                {#each userLoyalty as st (st.id)}
                  <div class="saved-item">
                    <div class="item-info">
                      <strong>{st.airlineName || st.airlineCode} · {st.tier}</strong>
                      <span class="item-meta">
                        {st.programName}
                        {#if st.allianceTier}, {formatAllianceTier(st.allianceTier)}{/if}
                        {#if st.memberNumber}, #{st.memberNumber}{/if}
                      </span>
                    </div>
                    <button type="button" class="btn-remove" onclick={() => deleteLoyaltyStatus(st.id)}>Remove</button>
                  </div>
                {/each}
              </div>
            {:else}
              <div class="empty-box">No airline statuses saved yet (e.g. British Airways, Bronze).</div>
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
                        {t.tier}{t.allianceTier ? ` (${formatAllianceTier(t.allianceTier)})` : ''}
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
          </section>

          <!-- Travel Credit Cards -->
          <section class="panel">
            <h2>Travel Credit Cards</h2>
            <p class="panel-desc">
              Save the cards you book travel with to estimate points, cash value, and built-in trip/baggage protections on every reservation.
            </p>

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
                          {spec.flightMultiplier}x flights, {spec.travelMultiplier}x travel ({spec.pointsCurrency})
                        </span>
                      {/if}
                    </div>
                    <button type="button" class="btn-remove" onclick={() => deletePaymentCard(card.id)}>Remove</button>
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
                      {card.name} ({card.flightMultiplier}x flights, {card.pointsCurrency})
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
    gap: var(--space-lg);
    padding-bottom: var(--space-2xl);
  }

  .profile-header {
    background-color: var(--color-paper-3);
    border-bottom: var(--rule-bar) solid var(--color-ink);
    padding: var(--space-xl) var(--gutter);
  }

  .header-container,
  .profile-container {
    max-width: var(--container);
    margin: 0 auto;
    width: 100%;
    padding: 0 var(--gutter);
  }

  .header-container {
    padding: 0;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-md);
    flex-wrap: wrap;
  }

  h1 {
    margin: 0 0 var(--space-xs);
    font-size: var(--text-2xl);
    font-family: var(--font-display);
  }

  .subtitle {
    margin: 0;
    color: var(--color-ink-2);
    font-size: var(--text-sm);
  }

  .profile-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(340px, 1fr));
    gap: var(--gap-columns);
  }

  .panel {
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-lg);
    display: flex;
    flex-direction: column;
    gap: var(--space-md);
  }

  .panel h2 {
    margin: 0;
    font-size: var(--text-lg);
  }

  .panel-desc {
    margin: 0;
    font-size: var(--text-sm);
    color: var(--color-ink-2);
    line-height: 1.5;
  }

  .item-list {
    display: flex;
    flex-direction: column;
    border-top: var(--rule-bar) solid var(--color-ink);
  }

  .saved-item {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-sm);
    padding: var(--space-sm) 0;
    border-bottom: var(--rule-hair) solid var(--color-rule);
  }

  .item-info {
    display: flex;
    flex-direction: column;
    gap: var(--space-3xs);
    font-size: var(--text-sm);
  }

  .card-title-row {
    display: flex;
    align-items: center;
    gap: var(--space-xs);
  }

  .default-pill {
    font-size: var(--text-xs);
    font-weight: 800;
    padding: var(--space-3xs) var(--space-xs);
    border-radius: var(--radius-card);
    border: var(--rule-hair) solid var(--color-accent);
    background-color: var(--color-accent-soft);
    color: var(--color-accent);
  }

  .item-meta {
    font-size: var(--text-xs);
    color: var(--color-muted);
  }

  .empty-box {
    font-size: var(--text-sm);
    color: var(--color-muted);
    padding: var(--space-sm);
    border: var(--rule-hair) dashed var(--color-ink-rule);
    border-radius: var(--radius-card);
  }

  .add-form {
    display: flex;
    flex-direction: column;
    gap: var(--space-md);
    padding-top: var(--space-md);
    border-top: var(--rule-bar) solid var(--color-ink);
  }

  .form-row {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--space-sm);
  }

  .form-group {
    display: flex;
    flex-direction: column;
    gap: var(--space-2xs);
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-ink-2);
  }

  .form-group input,
  .form-group select {
    min-height: 40px;
    padding: var(--space-xs) var(--space-sm);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    background-color: var(--color-paper-3);
    color: var(--color-ink);
    font-size: var(--text-sm);
    outline: 2px solid transparent;
    outline-offset: -3px;
  }

  .form-group input:focus-visible,
  .form-group select:focus-visible {
    outline-color: var(--color-focus);
  }

  .checkbox-row {
    display: flex;
    align-items: center;
    gap: var(--space-xs);
    font-size: var(--text-sm);
    color: var(--color-ink);
    cursor: pointer;
  }

  .btn-primary {
    min-height: 40px;
    padding: var(--space-xs) var(--space-md);
    border-radius: var(--radius-card);
    border: var(--rule-bar) solid var(--color-accent);
    background-color: var(--color-accent);
    color: var(--color-accent-ink);
    font-weight: 800;
    font-size: var(--text-sm);
    white-space: nowrap;
    cursor: pointer;
    align-self: flex-start;
    transition: background-color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .btn-primary:hover:not(:disabled) {
      background-color: var(--color-accent-hover);
      border-color: var(--color-accent-hover);
    }
  }

  .btn-primary:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .btn-secondary {
    display: inline-flex;
    align-items: center;
    min-height: 40px;
    padding: var(--space-xs) var(--space-md);
    border-radius: var(--radius-card);
    border: var(--rule-bar) solid var(--color-ink);
    background-color: transparent;
    color: var(--color-ink);
    font-weight: 800;
    font-size: var(--text-sm);
    text-decoration: none;
    white-space: nowrap;
    cursor: pointer;
    transition: background-color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .btn-secondary:hover {
      background-color: var(--color-paper-2);
    }
  }

  .btn-remove {
    min-height: 36px;
    padding: var(--space-2xs) var(--space-sm);
    border-radius: var(--radius-card);
    border: var(--rule-bar) solid var(--color-error);
    background-color: transparent;
    color: var(--color-error);
    font-size: var(--text-xs);
    font-weight: 800;
    cursor: pointer;
    transition: background-color var(--dur-micro) steps(1), color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .btn-remove:hover {
      background-color: var(--color-error-soft);
    }
  }

  .toast-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: var(--space-sm) var(--space-md);
    border: var(--rule-bar) solid var(--color-success);
    border-radius: var(--radius-card);
    background-color: var(--color-success-soft);
    color: var(--color-success);
    font-weight: 800;
    font-size: var(--text-sm);
    margin-bottom: var(--space-md);
  }

  .toast-close {
    background: none;
    border: none;
    color: inherit;
    cursor: pointer;
    min-width: 32px;
    min-height: 32px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .auth-gate-wrapper {
    display: flex;
    justify-content: center;
    padding: var(--space-2xl) var(--space-md);
  }

  .auth-gate-card {
    max-width: 480px;
    width: 100%;
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-xl);
    text-align: center;
    display: flex;
    flex-direction: column;
    gap: var(--space-md);
    align-items: center;
  }

  .auth-gate-icon {
    width: 48px;
    height: 48px;
    border: var(--rule-bar) solid var(--color-ink);
    background: var(--color-paper-2);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--color-ink);
  }

  .auth-gate-desc {
    margin: 0;
    color: var(--color-ink-2);
    font-size: var(--text-sm);
  }

  .auth-gate-actions {
    display: flex;
    gap: var(--space-sm);
    flex-wrap: wrap;
    justify-content: center;
  }

  .demo-btn {
    background: var(--color-paper-2);
    border: var(--rule-bar) dashed var(--color-ink-rule);
    min-height: 40px;
    padding: var(--space-xs) var(--space-md);
    border-radius: var(--radius-card);
    color: var(--color-ink);
    font-size: var(--text-sm);
    font-weight: 500;
    cursor: pointer;
  }
</style>
