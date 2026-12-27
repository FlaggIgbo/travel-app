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
      {#if toastMessage}
        <div class="toast-bar">
          <span>✓ {toastMessage}</span>
          <button class="toast-close" onclick={() => (toastMessage = null)}>✕</button>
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

            {#if userLoyalty.length > 0}
              <div class="item-list">
                {#each userLoyalty as st (st.id)}
                  <div class="saved-item">
                    <div class="item-info">
                      <strong>{st.airlineName || st.airlineCode} · {st.tier}</strong>
                      <span class="item-meta">
                        {st.programName}
                        {#if st.allianceTier} · {formatAllianceTier(st.allianceTier)}{/if}
                        {#if st.memberNumber} · #{st.memberNumber}{/if}
                      </span>
                    </div>
                    <button type="button" class="btn-remove" onclick={() => deleteLoyaltyStatus(st.id)}>Remove</button>
                  </div>
                {/each}
              </div>
            {:else}
              <div class="empty-box">No airline statuses saved yet (e.g. British Airways · Bronze).</div>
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
            <h2>💳 Travel Credit Cards</h2>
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
                          {spec.flightMultiplier}x flights · {spec.travelMultiplier}x travel ({spec.pointsCurrency})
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
    font-size: 0.82rem;
    font-weight: 600;
    color: var(--text-muted);
  }

  .form-group input,
  .form-group select {
    padding: 0.55rem 0.7rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background-color: var(--surface);
    color: var(--text);
    font-size: 0.88rem;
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

  .toast-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0.75rem 1rem;
    border-radius: var(--radius-sm);
    background-color: var(--success-soft);
    color: var(--success);
    font-weight: 600;
    margin-bottom: 1rem;
  }

  .toast-close {
    background: none;
    border: none;
    color: inherit;
    cursor: pointer;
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
