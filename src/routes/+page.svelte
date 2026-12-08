<script lang="ts">
  import { onMount } from 'svelte';
  import { authState, openAuthModal } from '$lib/auth.svelte';

  // Types
  interface FlightResult {
    id: string;
    airline: string;
    airlineCode: string;
    flightNumber: string;
    origin: string;
    originCity: string;
    destination: string;
    destinationCity: string;
    departureTime: string;
    arrivalTime: string;
    duration: string;
    stops: number;
    stopAirports?: string[];
    price: number;
    currency: string;
    cabinClass: string;
    bookingLink: string;
    partnerUrl: string;
    llmRecommendationReason: string;
    tags: string[];
  }

  interface FlightSearchIntent {
    origin: string;
    destination: string;
    departureDate: string;
    returnDate?: string;
    cabinClass: string;
    tripType: string;
    directOnly: boolean;
    rawPrompt?: string;
  }

  interface LLMSearchResponse {
    queryIntent: FlightSearchIntent;
    results: FlightResult[];
    summary: string;
    reasoning: string;
    suggestedFollowUps: string[];
  }

  // Search form state
  let origin = $state('JFK');
  let destination = $state('LHR');
  let departureDate = $state('2026-12-18');
  let returnDate = $state('2026-12-25');
  let cabinClass = $state('Economy');
  let tripType = $state('roundtrip');
  let naturalLanguagePrompt = $state('');

  // UI state
  let loading = $state(false);
  let error = $state<string | null>(null);
  let searchResponse = $state<LLMSearchResponse | null>(null);
  let activeSort = $state<'best' | 'price' | 'duration'>('best');
  let bookingSuccessMessage = $state<string | null>(null);

  // Sample prompt chips
  const samplePrompts = [
    'Cheapest nonstop flight from JFK to London next month',
    'Morning flight SFO to Tokyo in Business class under $1800',
    'Weekend getaway NYC to Miami with carry-on included',
    'Chicago to Paris with shortest layover'
  ];

  // ----------------------------------------------------------------------
  // FUNCTION STUBS & TODOs
  // ----------------------------------------------------------------------

  /**
   * FUNCTION STUB: Execute LLM flight search.
   *
   * TODO(llm-flight-search):
   *  1. Validate airport code formats (IATA 3-letter codes).
   *  2. Connect to POST /api/llm/flights/search with streaming response support.
   *  3. Handle offline / network fallback with graceful error toasts.
   *  4. Save search query into browser history / recent searches cache.
   */
  async function handleLLMFlightSearch(promptOverride?: string) {
    loading = true;
    error = null;
    bookingSuccessMessage = null;

    const queryPrompt = promptOverride !== undefined ? promptOverride : naturalLanguagePrompt;
    if (promptOverride) {
      naturalLanguagePrompt = promptOverride;
    }

    try {
      const res = await fetch('/api/llm/flights/search', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          prompt: queryPrompt,
          origin,
          destination,
          departureDate,
          returnDate: tripType === 'roundtrip' ? returnDate : undefined,
          cabinClass
        })
      });

      if (!res.ok) {
        const errData = await res.json().catch(() => ({}));
        throw new Error(errData.error || `HTTP error ${res.status}`);
      }

      searchResponse = await res.json();
    } catch (err) {
      console.error('[STUB] LLM flight search failed:', err);
      error = err instanceof Error ? err.message : 'Flight search failed';
    } finally {
      loading = false;
    }
  }

  /**
   * FUNCTION STUB: Swap Origin and Destination airports.
   *
   * TODO(flight-swap):
   *  1. Animate rotation of swap icon.
   *  2. Automatically re-trigger search if auto-refresh is enabled in user settings.
   */
  function handleSwapAirports() {
    const temp = origin;
    origin = destination;
    destination = temp;
    console.log(`[STUB] Swapped airports: ${origin} ⇄ ${destination}`);
  }

  /**
   * FUNCTION STUB: Sort candidate flights.
   *
   * TODO(flight-sorting):
   *  1. Implement multi-tier comparator (price, duration, stop penalties, departure hours).
   *  2. Update URL query parameters so sort state is shareable.
   */
  function handleSortFlights(sortBy: 'best' | 'price' | 'duration') {
    activeSort = sortBy;
    if (!searchResponse || !searchResponse.results) return;

    if (sortBy === 'price') {
      searchResponse.results.sort((a, b) => a.price - b.price);
    } else if (sortBy === 'duration') {
      searchResponse.results.sort((a, b) => a.duration.localeCompare(b.duration));
    } else {
      searchResponse.results.sort((a, b) => (b.tags.includes('Best') ? 1 : 0) - (a.tags.includes('Best') ? 1 : 0));
    }
    console.log(`[STUB] Sorted flights by ${sortBy}`);
  }

  /**
   * FUNCTION STUB: Quick-book flight and save directly into Reservations manager.
   *
   * TODO(quick-book):
   *  1. Open passenger details confirmation modal (seat preference, passport details).
   *  2. Call POST /api/bookings with flight metadata.
   *  3. Trigger browser toast notification with link to /bookings page.
   *  4. Integrate payment gateway (Stripe Elements / Apple Pay).
   */
  async function handleBookFlight(flight: FlightResult) {
    try {
      const res = await fetch('/api/bookings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({
          type: 'flight',
          confirmationCode: `${flight.airlineCode}-${Math.floor(10000 + Math.random() * 90000)}`,
          carrier: flight.airline,
          vehicleNumber: flight.flightNumber,
          origin: flight.origin,
          originName: flight.originCity,
          destination: flight.destination,
          destinationName: flight.destinationCity,
          departureTime: `${departureDate} ${flight.departureTime}`,
          arrivalTime: `${departureDate} ${flight.arrivalTime}`,
          seat: '14B',
          cabinClass: flight.cabinClass,
          passengerName: authState.user?.name || 'Traveler',
          price: flight.price,
          status: 'confirmed',
          notes: `Booked via Travel App: ${flight.llmRecommendationReason}`
        })
      });

      if (res.status === 401) {
        openAuthModal('Sign in with Google or GitHub to save this flight to your Manage Bookings page.');
        return;
      }

      if (!res.ok) {
        throw new Error('Failed to create reservation');
      }

      const created = await res.json();
      bookingSuccessMessage = `Flight ${flight.flightNumber} booked! Confirmation code: ${created.confirmationCode}. Saved to your Reservations page.`;
    } catch (err) {
      console.error('[STUB] Booking failed:', err);
      alert('TODO: Implement reservation checkout dialog');
    }
  }

  /**
   * FUNCTION STUB: Set price drop alert.
   *
   * TODO(price-alert):
   *  1. Subscribe user email to fare tracker cron worker.
   *  2. Display historical price trend chart (Fare price predictor: "Buy now or wait?").
   */
  function handleSetPriceAlert() {
    alert(`[STUB] TODO: Created price alert for ${origin} → ${destination}. You will be notified if fares drop!`);
  }

  onMount(() => {
    handleLLMFlightSearch();
  });
</script>

<div class="search-page">
  <!-- Flight Search Banner -->
  <section class="hero-section">
    <div class="hero-container">
      <h1 class="hero-title">Plan your next flight.</h1>
      <p class="hero-subtitle">Search flight schedules, compare fares, and ask AI for route recommendations.</p>

      <!-- Search Controls Bar -->
      <div class="search-box">
        <!-- Trip Type & Cabin Toolbar -->
        <div class="search-toolbar">
          <div class="toolbar-group">
            <select bind:value={tripType} class="select-pill" aria-label="Trip type">
              <option value="roundtrip">Round-trip</option>
              <option value="oneway">One-way</option>
            </select>

            <select bind:value={cabinClass} class="select-pill" aria-label="Cabin class">
              <option value="Economy">Economy</option>
              <option value="Premium Economy">Premium Economy</option>
              <option value="Business">Business</option>
              <option value="First">First Class</option>
            </select>
          </div>

          <button
            class="price-alert-pill future-feature-btn"
            disabled
            title="Future feature"
          >
            🔔 Track Prices · Future feature
          </button>
        </div>

        <!-- Inputs Row -->
        <div class="inputs-row">
          <div class="input-card origin-card">
            <span class="card-label">FROM</span>
            <input
              type="text"
              bind:value={origin}
              placeholder="JFK, NYC"
              maxlength="10"
              class="airport-input"
            />
          </div>

          <button class="swap-btn" onclick={handleSwapAirports} title="Swap origin and destination">
            ⇄
          </button>

          <div class="input-card dest-card">
            <span class="card-label">TO</span>
            <input
              type="text"
              bind:value={destination}
              placeholder="LHR, London"
              maxlength="10"
              class="airport-input"
            />
          </div>

          <div class="input-card date-card">
            <span class="card-label">DEPART</span>
            <input type="date" bind:value={departureDate} class="date-input" />
          </div>

          {#if tripType === 'roundtrip'}
            <div class="input-card date-card">
              <span class="card-label">RETURN</span>
              <input type="date" bind:value={returnDate} class="date-input" />
            </div>
          {/if}

          <button
            class="search-submit-btn"
            disabled={loading}
            onclick={() => handleLLMFlightSearch()}
          >
            {loading ? 'Searching…' : 'Search Flights'}
          </button>
        </div>

        <!-- Natural Language AI Search Box -->
        <div class="ai-prompt-box">
          <div class="ai-prompt-header">
            <span class="sparkle-icon">✨</span>
            <span class="ai-prompt-title">AI Natural Language Flight Search</span>
          </div>
          <div class="ai-prompt-input-row">
            <input
              type="text"
              bind:value={naturalLanguagePrompt}
              placeholder="e.g. Find nonstop flights from JFK to London next month under $700..."
              class="ai-input"
              onkeydown={(e) => { if (e.key === 'Enter') handleLLMFlightSearch(); }}
            />
            <button
              class="ai-search-btn"
              disabled={loading}
              onclick={() => handleLLMFlightSearch()}
            >
              Ask AI
            </button>
          </div>

          <!-- Suggested prompt chips -->
          <div class="chip-container">
            <span class="chip-label">Try asking:</span>
            {#each samplePrompts as chip}
              <button
                class="prompt-chip"
                onclick={() => handleLLMFlightSearch(chip)}
              >
                {chip}
              </button>
            {/each}
          </div>
        </div>
      </div>
    </div>
  </section>

  <!-- Search Results Area -->
  <section class="results-section">
    <div class="results-container">
      {#if bookingSuccessMessage}
        <div class="toast-success">
          <span>✓ {bookingSuccessMessage}</span>
          <a href="/bookings" class="view-bookings-link">View in Bookings →</a>
        </div>
      {/if}

      {#if error}
        <div class="error-banner">
          <span>⚠️ {error}</span>
        </div>
      {/if}

      {#if searchResponse}
        <!-- AI Synthesis & Reasoning Banner -->
        <div class="ai-summary-card">
          <div class="summary-header">
            <span class="badge-ai">AI Flight Analysis</span>
            <span class="route-badge">{searchResponse.queryIntent.origin} ➔ {searchResponse.queryIntent.destination} ({searchResponse.queryIntent.cabinClass})</span>
          </div>
          <p class="summary-text">{searchResponse.summary}</p>
          <p class="reasoning-text">💡 <strong>Why this recommendation:</strong> {searchResponse.reasoning}</p>

          {#if searchResponse.suggestedFollowUps && searchResponse.suggestedFollowUps.length > 0}
            <div class="follow-ups">
              <span class="follow-up-title">Suggested refinements (TODO):</span>
              <div class="follow-up-chips">
                {#each searchResponse.suggestedFollowUps as followUp}
                  <button class="follow-up-chip" onclick={() => handleLLMFlightSearch(followUp)}>
                    {followUp}
                  </button>
                {/each}
              </div>
            </div>
          {/if}
        </div>

        <!-- Sorting & Filter Controls -->
        <div class="sort-bar">
          <div class="sort-tabs">
            <button
              class="sort-tab"
              class:active={activeSort === 'best'}
              onclick={() => handleSortFlights('best')}
            >
              <span class="sort-label">Best</span>
              <span class="sort-sub">AI Recommended</span>
            </button>
            <button
              class="sort-tab"
              class:active={activeSort === 'price'}
              onclick={() => handleSortFlights('price')}
            >
              <span class="sort-label">Cheapest</span>
              <span class="sort-sub">Lowest fares</span>
            </button>
            <button
              class="sort-tab"
              class:active={activeSort === 'duration'}
              onclick={() => handleSortFlights('duration')}
            >
              <span class="sort-label">Quickest</span>
              <span class="sort-sub">Shortest travel time</span>
            </button>
          </div>

          <div class="results-count">
            Found {searchResponse.results.length} flight itineraries
          </div>
        </div>

        <!-- Flight Cards List -->
        <div class="flights-list">
          {#each searchResponse.results as flight (flight.id)}
            <div class="flight-card">
              <!-- Header Badges -->
              <div class="card-top">
                <div class="tags-row">
                  {#each flight.tags as tag}
                    <span class="tag-pill" class:ai-tag={tag === 'AI Pick'}>{tag}</span>
                  {/each}
                </div>
                <div class="airline-brand">
                  <span class="carrier-badge">{flight.airlineCode}</span>
                  <span class="carrier-name">{flight.airline} · {flight.flightNumber}</span>
                </div>
              </div>

              <!-- Flight Schedule Details Row -->
              <div class="flight-main-row">
                <!-- Departure -->
                <div class="schedule-block">
                  <span class="flight-time">{flight.departureTime}</span>
                  <span class="airport-code">{flight.origin}</span>
                  <span class="city-name">{flight.originCity}</span>
                </div>

                <!-- Flight Route Line & Duration -->
                <div class="route-line-block">
                  <span class="duration-text">{flight.duration}</span>
                  <div class="route-visual">
                    <span class="dot"></span>
                    <span class="line"></span>
                    {#if flight.stops > 0}
                      <span class="layover-dot" title="{flight.stops} stop: {flight.stopAirports?.join(', ')}"></span>
                    {/if}
                    <span class="dot"></span>
                  </div>
                  <span class="stops-text" class:nonstop={flight.stops === 0}>
                    {flight.stops === 0 ? 'Nonstop' : `${flight.stops} stop (${flight.stopAirports?.join(', ') || 'layover'})`}
                  </span>
                </div>

                <!-- Arrival -->
                <div class="schedule-block">
                  <span class="flight-time">{flight.arrivalTime}</span>
                  <span class="airport-code">{flight.destination}</span>
                  <span class="city-name">{flight.destinationCity}</span>
                </div>

                <!-- Price & Booking Actions -->
                <div class="price-action-block">
                  <div class="price-display">
                    <span class="currency-symbol">$</span>
                    <span class="price-amount">{flight.price.toFixed(0)}</span>
                  </div>
                  <span class="cabin-label">{flight.cabinClass}</span>

                  <div class="actions-group">
                    <button
                      class="book-btn"
                      onclick={() => handleBookFlight(flight)}
                      title="Save to reservations"
                    >
                      Book &amp; Reserve
                    </button>
                    {#if flight.partnerUrl || flight.bookingLink}
                      <a
                        href={flight.partnerUrl || flight.bookingLink}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="partner-ext-link"
                      >
                        View Deal ↗
                      </a>
                    {/if}
                  </div>
                </div>
              </div>

              <!-- LLM Commentary Snippet -->
              {#if flight.llmRecommendationReason}
                <div class="card-footer-ai">
                  <span class="sparkle-tiny">✨</span>
                  <span class="ai-commentary">{flight.llmRecommendationReason}</span>
                </div>
              {/if}
            </div>
          {/each}
        </div>
      {:else if loading}
        <div class="loading-state">
          <div class="spinner"></div>
          <p>Consulting flight aggregators & generating AI reasoning…</p>
        </div>
      {/if}
    </div>
  </section>
</div>

<style>
  .search-page {
    display: flex;
    flex-direction: column;
    gap: 2rem;
  }

  .hero-section {
    background: linear-gradient(180deg, var(--surface) 0%, var(--bg) 100%);
    padding: 2.5rem 1.5rem 2rem;
    border-bottom: 1px solid var(--border);
  }

  .hero-container {
    max-width: 1100px;
    margin: 0 auto;
  }

  .hero-title {
    font-size: 2.2rem;
    font-weight: 800;
    margin-bottom: 0.5rem;
    letter-spacing: -0.5px;
  }

  .hero-subtitle {
    color: var(--text-muted);
    font-size: 1.05rem;
    margin-bottom: 2rem;
  }

  .search-box {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: 1.5rem;
    box-shadow: var(--shadow-md);
  }

  .search-toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 1rem;
    flex-wrap: wrap;
    gap: 0.75rem;
  }

  .toolbar-group {
    display: flex;
    gap: 0.5rem;
  }

  .select-pill {
    background-color: var(--surface-alt);
    color: var(--text);
    border: 1px solid var(--border);
    padding: 0.35rem 0.75rem;
    border-radius: 20px;
    font-size: 0.85rem;
    cursor: pointer;
  }

  .price-alert-pill {
    background: transparent;
    color: var(--brand-primary);
    border: 1px solid var(--brand-primary);
    padding: 0.35rem 0.85rem;
    border-radius: 20px;
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .price-alert-pill:hover:not(:disabled) {
    background-color: var(--brand-primary-soft);
  }

  .price-alert-pill.future-feature-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
    color: var(--text-muted);
    border-color: var(--border);
    background-color: var(--surface-alt);
  }

  .inputs-row {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .input-card {
    flex: 1;
    min-width: 140px;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 0.6rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
  }

  .card-label {
    font-size: 0.7rem;
    font-weight: 700;
    color: var(--text-muted);
    letter-spacing: 0.5px;
  }

  .airport-input, .date-input {
    background: transparent;
    border: none;
    color: var(--text);
    font-size: 1.05rem;
    font-weight: 600;
    outline: none;
    width: 100%;
  }

  .swap-btn {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    width: 38px;
    height: 38px;
    border-radius: 50%;
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    font-size: 1.1rem;
    transition: all 0.15s ease;
    flex-shrink: 0;
  }

  .swap-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
    transform: rotate(180deg);
  }

  .search-submit-btn {
    background-color: var(--brand-primary);
    color: #ffffff;
    border: none;
    padding: 0.95rem 1.75rem;
    border-radius: var(--radius-md);
    font-size: 1.05rem;
    font-weight: 700;
    cursor: pointer;
    transition: background-color 0.15s ease;
    flex-shrink: 0;
  }

  .search-submit-btn:hover:not(:disabled) {
    background-color: var(--brand-primary-hover);
  }

  .search-submit-btn:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }

  /* AI Prompt Section */
  .ai-prompt-box {
    margin-top: 1.25rem;
    padding-top: 1.25rem;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }

  .ai-prompt-header {
    display: flex;
    align-items: center;
    gap: 0.4rem;
  }

  .sparkle-icon {
    font-size: 1.1rem;
  }

  .ai-prompt-title {
    font-size: 0.85rem;
    font-weight: 700;
    color: var(--brand-primary);
    text-transform: uppercase;
    letter-spacing: 0.5px;
  }

  .ai-prompt-input-row {
    display: flex;
    gap: 0.5rem;
  }

  .ai-input {
    flex: 1;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.75rem 1rem;
    border-radius: var(--radius-md);
    font-size: 0.95rem;
    outline: none;
  }

  .ai-input:focus {
    border-color: var(--brand-primary);
  }

  .ai-search-btn {
    background-color: var(--surface-alt);
    border: 1px solid var(--brand-primary);
    color: var(--brand-primary);
    font-weight: 700;
    padding: 0.75rem 1.5rem;
    border-radius: var(--radius-md);
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .ai-search-btn:hover:not(:disabled) {
    background-color: var(--brand-primary);
    color: #ffffff;
  }

  .chip-container {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex-wrap: wrap;
    font-size: 0.8rem;
  }

  .chip-label {
    color: var(--text-muted);
  }

  .prompt-chip {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text-muted);
    padding: 0.25rem 0.65rem;
    border-radius: 14px;
    font-size: 0.75rem;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .prompt-chip:hover {
    color: var(--text);
    border-color: var(--brand-primary);
  }

  /* Results section */
  .results-section {
    padding: 0 1.5rem 3rem;
  }

  .results-container {
    max-width: 1100px;
    margin: 0 auto;
    display: flex;
    flex-direction: column;
    gap: 1.5rem;
  }

  .toast-success {
    background-color: var(--success-soft);
    border: 1px solid var(--success);
    color: #6ee7b7;
    padding: 0.85rem 1.25rem;
    border-radius: var(--radius-md);
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .view-bookings-link {
    font-weight: 700;
    text-decoration: underline;
    color: #ffffff;
  }

  .error-banner {
    background-color: var(--danger-soft);
    border: 1px solid var(--danger);
    color: #fca5a5;
    padding: 0.85rem 1.25rem;
    border-radius: var(--radius-md);
  }

  /* AI Summary Card */
  .ai-summary-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-left: 4px solid var(--brand-primary);
    border-radius: var(--radius-md);
    padding: 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }

  .summary-header {
    display: flex;
    align-items: center;
    gap: 0.75rem;
  }

  .badge-ai {
    background-color: var(--brand-primary);
    color: #ffffff;
    font-size: 0.75rem;
    font-weight: 800;
    padding: 2px 8px;
    border-radius: 4px;
    letter-spacing: 0.5px;
  }

  .route-badge {
    color: var(--text-muted);
    font-size: 0.85rem;
    font-weight: 600;
  }

  .summary-text {
    font-size: 0.95rem;
    font-weight: 600;
  }

  .reasoning-text {
    font-size: 0.9rem;
    color: var(--text-muted);
    line-height: 1.45;
  }

  .follow-ups {
    margin-top: 0.5rem;
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
  }

  .follow-up-title {
    font-size: 0.75rem;
    color: var(--text-muted);
    text-transform: uppercase;
    font-weight: 700;
  }

  .follow-up-chips {
    display: flex;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .follow-up-chip {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.25rem 0.65rem;
    border-radius: 12px;
    font-size: 0.75rem;
    cursor: pointer;
  }

  .follow-up-chip:hover {
    border-color: var(--brand-primary);
  }

  /* Sort bar */
  .sort-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 1rem;
  }

  .sort-tabs {
    display: flex;
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    overflow: hidden;
  }

  .sort-tab {
    background: transparent;
    border: none;
    padding: 0.65rem 1.25rem;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.1rem;
    cursor: pointer;
    border-right: 1px solid var(--border);
    transition: background-color 0.15s ease;
  }

  .sort-tab:last-child {
    border-right: none;
  }

  .sort-tab:hover {
    background-color: var(--surface-alt);
  }

  .sort-tab.active {
    background-color: var(--surface-alt);
    border-bottom: 3px solid var(--brand-primary);
  }

  .sort-label {
    font-size: 0.9rem;
    font-weight: 700;
    color: var(--text);
  }

  .sort-sub {
    font-size: 0.7rem;
    color: var(--text-muted);
  }

  .results-count {
    font-size: 0.85rem;
    color: var(--text-muted);
  }

  /* Flight Cards List */
  .flights-list {
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }

  .flight-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2);
    transition: border-color 0.15s ease;
  }

  .flight-card:hover {
    border-color: var(--border-focus);
  }

  .card-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .tags-row {
    display: flex;
    gap: 0.4rem;
  }

  .tag-pill {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text-muted);
    font-size: 0.75rem;
    font-weight: 700;
    padding: 2px 8px;
    border-radius: 4px;
  }

  .tag-pill.ai-tag {
    background-color: var(--brand-primary-soft);
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .airline-brand {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  .carrier-badge {
    background-color: var(--surface-alt);
    color: var(--brand-primary);
    font-weight: 800;
    font-size: 0.75rem;
    padding: 2px 6px;
    border-radius: 4px;
    border: 1px solid var(--border);
  }

  .carrier-name {
    font-size: 0.85rem;
    color: var(--text-muted);
  }

  .flight-main-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1.5rem;
    flex-wrap: wrap;
  }

  .schedule-block {
    display: flex;
    flex-direction: column;
    min-width: 100px;
  }

  .flight-time {
    font-size: 1.4rem;
    font-weight: 800;
  }

  .airport-code {
    font-size: 0.95rem;
    font-weight: 700;
    color: var(--brand-primary);
  }

  .city-name {
    font-size: 0.8rem;
    color: var(--text-muted);
  }

  .route-line-block {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.3rem;
    flex: 1;
    max-width: 200px;
  }

  .duration-text {
    font-size: 0.85rem;
    color: var(--text-muted);
  }

  .route-visual {
    width: 100%;
    display: flex;
    align-items: center;
    position: relative;
  }

  .dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background-color: var(--brand-primary);
  }

  .line {
    flex: 1;
    height: 2px;
    background-color: var(--border);
  }

  .layover-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background-color: var(--warning);
    position: absolute;
    left: 50%;
    transform: translateX(-50%);
  }

  .stops-text {
    font-size: 0.75rem;
    color: var(--warning);
    font-weight: 600;
  }

  .stops-text.nonstop {
    color: var(--success);
  }

  .price-action-block {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 0.35rem;
    min-width: 170px;
  }

  .price-display {
    display: flex;
    align-items: baseline;
    color: var(--brand-primary);
  }

  .currency-symbol {
    font-size: 1.1rem;
    font-weight: 700;
  }

  .price-amount {
    font-size: 1.85rem;
    font-weight: 900;
    letter-spacing: -0.5px;
  }

  .cabin-label {
    font-size: 0.75rem;
    color: var(--text-muted);
  }

  .actions-group {
    display: flex;
    gap: 0.5rem;
    margin-top: 0.25rem;
  }

  .book-btn {
    background-color: var(--brand-primary);
    color: #ffffff;
    border: none;
    padding: 0.5rem 0.9rem;
    border-radius: var(--radius-sm);
    font-weight: 700;
    font-size: 0.85rem;
    cursor: pointer;
    transition: background-color 0.15s ease;
  }

  .book-btn:hover {
    background-color: var(--brand-primary-hover);
  }

  .partner-ext-link {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text-muted);
    padding: 0.5rem 0.75rem;
    border-radius: var(--radius-sm);
    font-size: 0.8rem;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
  }

  .partner-ext-link:hover {
    color: var(--text);
    border-color: var(--text-muted);
  }

  .card-footer-ai {
    background-color: var(--surface-alt);
    border-radius: var(--radius-sm);
    padding: 0.5rem 0.85rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.85rem;
    color: #d1d5db;
  }

  .sparkle-tiny {
    color: var(--brand-primary);
  }

  .loading-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 1rem;
    padding: 4rem 1rem;
    color: var(--text-muted);
  }

  .spinner {
    width: 36px;
    height: 36px;
    border: 3px solid var(--border);
    border-top-color: var(--brand-primary);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }

  @keyframes spin {
    to { transform: rotate(360deg); }
  }

  @media (max-width: 768px) {
    .flight-main-row {
      flex-direction: column;
      align-items: flex-start;
      gap: 1rem;
    }
    .route-line-block {
      max-width: 100%;
      width: 100%;
    }
    .price-action-block {
      align-items: flex-start;
      width: 100%;
    }
  }
</style>
