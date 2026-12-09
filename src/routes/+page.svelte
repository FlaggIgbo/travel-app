<script lang="ts">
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
  type SearchVertical = 'flights' | 'stays' | 'cars' | 'planner';
  let activeVertical = $state<SearchVertical>('flights');
  let origin = $state('');
  let destination = $state('');
  let departureDate = $state('');
  let returnDate = $state('');
  let cabinClass = $state('Economy');
  let tripType = $state<'roundtrip' | 'oneway' | 'multicity'>('roundtrip');
  let passengers = $state(1);
  let bags = $state<'carryon' | '1checked' | '2checked'>('carryon');
  let naturalLanguagePrompt = $state('');

  // UI state
  let loading = $state(false);
  let error = $state<string | null>(null);
  let searchResponse = $state<LLMSearchResponse | null>(null);
  let activeSort = $state<'best' | 'price' | 'duration'>('best');
  let bookingSuccessMessage = $state<string | null>(null);
  let searchMode = $state<'structured' | 'ai'>('structured');
  let searchCollapsed = $state(false);

  const AIRPORTS = [
    { code: 'JFK', label: 'New York John F. Kennedy, US' },
    { code: 'LGA', label: 'New York LaGuardia, US' },
    { code: 'EWR', label: 'Newark Liberty, US' },
    { code: 'LHR', label: 'London Heathrow, UK' },
    { code: 'LGW', label: 'London Gatwick, UK' },
    { code: 'STN', label: 'London Stansted, UK' },
    { code: 'LAX', label: 'Los Angeles, US' },
    { code: 'SFO', label: 'San Francisco, US' },
    { code: 'ORD', label: 'Chicago O\'Hare, US' },
    { code: 'BOS', label: 'Boston Logan, US' },
    { code: 'MIA', label: 'Miami, US' },
    { code: 'ATL', label: 'Atlanta, US' },
    { code: 'SEA', label: 'Seattle-Tacoma, US' },
    { code: 'HND', label: 'Tokyo Haneda, JP' },
    { code: 'NRT', label: 'Tokyo Narita, JP' },
    { code: 'CDG', label: 'Paris Charles de Gaulle, FR' },
    { code: 'FCO', label: 'Rome Fiumicino, IT' },
    { code: 'AMS', label: 'Amsterdam Schiphol, NL' },
    { code: 'FRA', label: 'Frankfurt, DE' },
    { code: 'MAD', label: 'Madrid Barajas, ES' },
    { code: 'DXB', label: 'Dubai, AE' },
    { code: 'SIN', label: 'Singapore Changi, SG' },
    { code: 'YYZ', label: 'Toronto Pearson, CA' },
    { code: 'YVR', label: 'Vancouver, CA' },
    { code: 'SYD', label: 'Sydney, AU' }
  ];

  function offsetDateISO(daysFromToday: number): string {
    const d = new Date();
    d.setDate(d.getDate() + daysFromToday);
    return d.toISOString().slice(0, 10);
  }

  const todayISO = offsetDateISO(0);

  function normalizeIATA(value: string): string {
    const trimmed = value.trim();
    const match = trimmed.match(/^([A-Za-z]{3})\b/);
    return match ? match[1].toUpperCase() : trimmed.toUpperCase();
  }

  function parseDurationMinutes(duration: string): number {
    const h = duration.match(/(\d+)\s*h/i);
    const m = duration.match(/(\d+)\s*m/i);
    return (h ? Number(h[1]) * 60 : 0) + (m ? Number(m[1]) : 0);
  }

  function isOvernightFlight(depTime: string, arrTime: string): boolean {
    const depH = parseHour(depTime);
    const arrH = parseHour(arrTime);
    if (depH === null || arrH === null) return false;
    return arrH < depH;
  }

  // Sidebar filter & price-tracking state
  let stopsFilter = $state<'any' | 'nonstop' | '1stop'>('any');
  let maxPriceFilter = $state<number>(2500);
  let selectedAirlines = $state<string[]>([]);
  let departureWindow = $state<'any' | 'morning' | 'afternoon' | 'evening'>('any');
  let selectedAmenities = $state<string[]>([]);
  let trackPricesEnabled = $state(false);

  const amenityOptions = ['Free Wi-Fi', 'Carry-on included', 'Free Cancellation'];

  function parseHour(timeStr: string): number | null {
    const match = timeStr.match(/(\d{1,2}):(\d{2})\s*(AM|PM)?/i);
    if (!match) return null;
    let hour = Number(match[1]);
    const meridiem = match[3]?.toUpperCase();
    if (meridiem === 'PM' && hour < 12) hour += 12;
    if (meridiem === 'AM' && hour === 12) hour = 0;
    return hour;
  }

  let availableAirlines = $derived.by(() => {
    const list = searchResponse?.results ?? [];
    return Array.from(new Set(list.map((f) => f.airline))).sort();
  });

  let priceBounds = $derived.by(() => {
    const list = searchResponse?.results ?? [];
    if (list.length === 0) return { min: 100, max: 2500 };
    const prices = list.map((f) => f.price);
    const min = Math.floor(Math.min(...prices) / 25) * 25;
    const max = Math.ceil(Math.max(...prices) / 25) * 25;
    return { min, max: Math.max(max, min + 50) };
  });

  let lowestPrice = $derived.by(() => {
    const list = searchResponse?.results ?? [];
    if (list.length === 0) return null;
    return Math.min(...list.map((f) => f.price));
  });

  let filteredResults = $derived.by(() => {
    const list = searchResponse?.results ?? [];
    return list.filter((flight) => {
      if (stopsFilter === 'nonstop' && flight.stops !== 0) return false;
      if (stopsFilter === '1stop' && flight.stops > 1) return false;
      if (flight.price > maxPriceFilter) return false;
      if (selectedAirlines.length > 0 && !selectedAirlines.includes(flight.airline)) return false;

      if (departureWindow !== 'any') {
        const hour = parseHour(flight.departureTime);
        if (hour !== null) {
          if (departureWindow === 'morning' && (hour < 5 || hour >= 12)) return false;
          if (departureWindow === 'afternoon' && (hour < 12 || hour >= 18)) return false;
          if (departureWindow === 'evening' && hour >= 5 && hour < 18) return false;
        }
      }

      if (selectedAmenities.length > 0) {
        const haystack = `${flight.tags.join(' ')} ${flight.llmRecommendationReason}`.toLowerCase();
        const matchesAll = selectedAmenities.every((amenity) => {
          if (amenity === 'Free Wi-Fi') return haystack.includes('wi-fi') || haystack.includes('wifi');
          if (amenity === 'Carry-on included') return haystack.includes('carry-on') || haystack.includes('bag');
          if (amenity === 'Free Cancellation') return haystack.includes('cancel') || haystack.includes('flex');
          return true;
        });
        if (!matchesAll) return false;
      }

      return true;
    });
  });

  let activeFilterCount = $derived(
    (stopsFilter !== 'any' ? 1 : 0) +
      (maxPriceFilter < priceBounds.max ? 1 : 0) +
      selectedAirlines.length +
      (departureWindow !== 'any' ? 1 : 0) +
      selectedAmenities.length
  );

  function toggleAirline(airline: string) {
    selectedAirlines = selectedAirlines.includes(airline)
      ? selectedAirlines.filter((a) => a !== airline)
      : [...selectedAirlines, airline];
  }

  function toggleAmenity(amenity: string) {
    selectedAmenities = selectedAmenities.includes(amenity)
      ? selectedAmenities.filter((a) => a !== amenity)
      : [...selectedAmenities, amenity];
  }

  function resetFilters() {
    stopsFilter = 'any';
    maxPriceFilter = priceBounds.max;
    selectedAirlines = [];
    departureWindow = 'any';
    selectedAmenities = [];
  }

  function getDealBadges(flight: FlightResult, index: number): { label: string; kind: 'best' | 'cheapest' | 'free-cancel' }[] {
    const badges: { label: string; kind: 'best' | 'cheapest' | 'free-cancel' }[] = [];
    const tagText = flight.tags.join(' ').toLowerCase();
    if (index === 0 || tagText.includes('best') || tagText.includes('ai pick')) {
      badges.push({ label: 'Best', kind: 'best' });
    }
    if ((lowestPrice !== null && flight.price === lowestPrice) || tagText.includes('cheap')) {
      badges.push({ label: 'Cheapest', kind: 'cheapest' });
    }
    if (tagText.includes('cancel') || flight.llmRecommendationReason.toLowerCase().includes('free cancel')) {
      badges.push({ label: 'Free Cancellation', kind: 'free-cancel' });
    }
    return badges.slice(0, 3);
  }

  // Sample prompt chips
  const samplePrompts = [
    'Weekend flights under $300',
    'Cheapest nonstop flight from JFK to London next month',
    'Morning flight SFO to Tokyo in Business class under $1800',
    'Chicago to Paris with shortest layover'
  ];

  // Popular Destination Deals (16:9 cards)
  interface DestinationDeal {
    originCode: string;
    destCode: string;
    routeTitle: string;
    meta: string;
    startingPrice: number;
    gradient: string;
    badge: string;
  }

  const popularDestinations: DestinationDeal[] = [
    {
      originCode: 'JFK',
      destCode: 'LHR',
      routeTitle: 'NYC → London',
      meta: 'Nonstop · 7h 05m · Multiple carriers',
      startingPrice: 429,
      gradient: 'linear-gradient(135deg, #1E3A8A 0%, #2563EB 55%, #0F172A 100%)',
      badge: 'Trending'
    },
    {
      originCode: 'LAX',
      destCode: 'HND',
      routeTitle: 'LAX → Tokyo',
      meta: 'Nonstop · 11h 40m · Morning & Eve',
      startingPrice: 685,
      gradient: 'linear-gradient(135deg, #312E81 0%, #0F766E 60%, #0F172A 100%)',
      badge: 'Best Value'
    },
    {
      originCode: 'SFO',
      destCode: 'CDG',
      routeTitle: 'SFO → Paris',
      meta: 'Nonstop · 10h 50m · Carry-on included',
      startingPrice: 549,
      gradient: 'linear-gradient(135deg, #7C2D12 0%, #EA580C 55%, #1E293B 100%)',
      badge: 'Price Drop'
    },
    {
      originCode: 'ORD',
      destCode: 'FCO',
      routeTitle: 'Chicago → Rome',
      meta: '1 stop · 9h 30m · Flexible dates',
      startingPrice: 512,
      gradient: 'linear-gradient(135deg, #115E59 0%, #0284C7 55%, #0F172A 100%)',
      badge: 'Weekend Deal'
    }
  ];

  function handleSelectDestinationDeal(deal: DestinationDeal) {
    activeVertical = 'flights';
    searchMode = 'structured';
    origin = deal.originCode;
    destination = deal.destCode;
    if (!departureDate) departureDate = offsetDateISO(14);
    if (!returnDate) returnDate = offsetDateISO(21);
    naturalLanguagePrompt = '';
    handleLLMFlightSearch();
  }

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

    const queryPrompt =
      promptOverride !== undefined
        ? promptOverride
        : searchMode === 'ai'
          ? naturalLanguagePrompt
          : '';
    if (promptOverride) {
      naturalLanguagePrompt = promptOverride;
      searchMode = 'ai';
    }

    const cleanOrigin = normalizeIATA(origin);
    const cleanDest = normalizeIATA(destination);
    origin = cleanOrigin;
    destination = cleanDest;

    try {
      const res = await fetch('/api/llm/flights/search', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          prompt: queryPrompt,
          origin: cleanOrigin,
          destination: cleanDest,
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
      if (searchResponse?.results?.length) {
        maxPriceFilter = Math.ceil(Math.max(...searchResponse.results.map((r) => r.price)) / 25) * 25;
      }
      selectedAirlines = [];
      searchCollapsed = true;
    } catch (err) {
      console.error('Flight search failed:', err);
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
      searchResponse.results.sort(
        (a, b) => parseDurationMinutes(a.duration) - parseDurationMinutes(b.duration)
      );
    } else {
      searchResponse.results.sort(
        (a, b) =>
          (b.tags.some((t) => /best|ai/i.test(t)) ? 1 : 0) -
          (a.tags.some((t) => /best|ai/i.test(t)) ? 1 : 0)
      );
    }
  }

  async function handleBookFlight(flight: FlightResult) {
    try {
      const flightDate = departureDate || searchResponse?.queryIntent?.departureDate || offsetDateISO(14);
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
          departureTime: `${flightDate} ${flight.departureTime}`,
          arrivalTime: `${flightDate} ${flight.arrivalTime}`,
          seat: '14B',
          cabinClass: flight.cabinClass,
          passengerName: authState.user?.name || 'Traveler',
          price: flight.price,
          status: 'confirmed',
          notes: `Saved via Travel App: ${flight.llmRecommendationReason}`
        })
      });

      if (res.status === 401) {
        openAuthModal('Sign in with Google or GitHub to save this flight to your Manage Bookings page.');
        return;
      }

      if (!res.ok) {
        throw new Error('Failed to save trip');
      }

      const created = await res.json();
      bookingSuccessMessage = `Flight ${flight.flightNumber} saved to your trips (${created.confirmationCode}).`;
    } catch (err) {
      console.error('Save trip failed:', err);
      error = err instanceof Error ? err.message : 'Could not save flight to your trips.';
    }
  }

  // Do not auto-populate or auto-run flight search on mount; wait for user input.
</script>

<svelte:head>
  <title>Flights | Travel App</title>
</svelte:head>

<div class="search-page">
  <!-- Flight Search Banner -->
  <section class="hero-section">
    <div class="hero-container">
      <h1 class="hero-title">Plan your next flight.</h1>
      <p class="hero-subtitle">Search flight schedules, compare fares, and ask AI for route recommendations.</p>

      <!-- Vertical Switcher -->
      <div class="vertical-tabs" role="tablist" aria-label="Travel categories">
        <button
          type="button"
          role="tab"
          aria-selected={activeVertical === 'flights'}
          class="vertical-tab"
          class:active={activeVertical === 'flights'}
          onclick={() => (activeVertical = 'flights')}
        >
          <svg class="vertical-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M17.8 19.2 16 11l3.5-3.5C21 6 21.5 4 21 3c-1-.5-3 0-4.5 1.5L13 8 4.8 6.2c-.5-.1-.9.1-1.1.5l-.3.5c-.2.5-.1 1 .3 1.3L9 12l-2 3H4l-1 1 3 2 2 3 1-1v-3l3-2 3.5 5.3c.3.4.8.5 1.3.3l.5-.2c.4-.3.6-.7.5-1.2z"/>
          </svg>
          <span>Flights</span>
        </button>

        <button
          type="button"
          role="tab"
          aria-selected={activeVertical === 'stays'}
          class="vertical-tab"
          class:active={activeVertical === 'stays'}
          onclick={() => (activeVertical = 'stays')}
        >
          <svg class="vertical-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M2 20v-8a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v8"/>
            <path d="M4 10V6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v4"/>
            <path d="M12 4v6"/>
            <path d="M2 18h20"/>
          </svg>
          <span>Stays</span>
        </button>

        <button
          type="button"
          role="tab"
          aria-selected={activeVertical === 'cars'}
          class="vertical-tab"
          class:active={activeVertical === 'cars'}
          onclick={() => (activeVertical = 'cars')}
        >
          <svg class="vertical-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M19 17h2c.6 0 1-.4 1-1v-3c0-.9-.7-1.7-1.5-1.9C18.7 10.6 16 10 16 10s-1.3-1.4-2.2-2.3c-.5-.4-1.1-.7-1.8-.7H5c-.6 0-1.1.4-1.4.9l-1.4 2.9A3.7 3.7 0 0 0 2 12v4c0 .6.4 1 1 1h2"/>
            <circle cx="7" cy="17" r="2"/>
            <path d="M9 17h6"/>
            <circle cx="17" cy="17" r="2"/>
          </svg>
          <span>Cars</span>
        </button>

        <button
          type="button"
          role="tab"
          aria-selected={activeVertical === 'planner'}
          class="vertical-tab"
          class:active={activeVertical === 'planner'}
          onclick={() => (activeVertical = 'planner')}
        >
          <svg class="vertical-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="m12 3-1.9 5.8a2 2 0 0 1-1.3 1.3L3 12l5.8 1.9a2 2 0 0 1 1.3 1.3L12 21l1.9-5.8a2 2 0 0 1 1.3-1.3L21 12l-5.8-1.9a2 2 0 0 1-1.3-1.3Z"/>
          </svg>
          <span>AI Trip Planner</span>
        </button>
      </div>

      {#if searchResponse && searchCollapsed}
        <div class="collapsed-search-bar">
          <div class="collapsed-summary tabular-nums">
            <strong>{searchResponse.queryIntent.origin} → {searchResponse.queryIntent.destination}</strong>
            <span>{departureDate || searchResponse.queryIntent.departureDate}{tripType !== 'oneway' && returnDate ? ` – ${returnDate}` : ''}</span>
            <span>{passengers} {passengers === 1 ? 'Traveler' : 'Travelers'} · {cabinClass}</span>
          </div>
          <button type="button" class="edit-search-btn" onclick={() => (searchCollapsed = false)}>
            Edit Search
          </button>
        </div>
      {:else}
      <!-- Search Controls Bar -->
      <div class="search-box">
        <!-- Compact Trip Controls Row -->
        <div class="search-toolbar">
          <div class="toolbar-group">
            <select bind:value={tripType} class="select-pill" aria-label="Trip type">
              <option value="roundtrip">Round-trip</option>
              <option value="oneway">One-way</option>
              <option value="multicity">Multi-city</option>
            </select>

            <select bind:value={passengers} class="select-pill tabular-nums" aria-label="Passengers">
              <option value={1}>1 Traveler</option>
              <option value={2}>2 Travelers</option>
              <option value={3}>3 Travelers</option>
              <option value={4}>4 Travelers</option>
              <option value={5}>5+ Travelers</option>
            </select>

            <select bind:value={cabinClass} class="select-pill" aria-label="Cabin class">
              <option value="Economy">Economy</option>
              <option value="Premium Economy">Premium Economy</option>
              <option value="Business">Business</option>
              <option value="First">First Class</option>
            </select>

            <select bind:value={bags} class="select-pill" aria-label="Baggage">
              <option value="carryon">Carry-on only</option>
              <option value="1checked">1 checked bag</option>
              <option value="2checked">2 checked bags</option>
            </select>
          </div>

          <div class="mode-toggle" role="group" aria-label="Search mode">
            <button
              type="button"
              class="mode-btn"
              class:active={searchMode === 'structured'}
              onclick={() => (searchMode = 'structured')}
            >
              Standard Search
            </button>
            <button
              type="button"
              class="mode-btn"
              class:active={searchMode === 'ai'}
              onclick={() => (searchMode = 'ai')}
            >
              AI Search
            </button>
          </div>
        </div>

        <datalist id="airport-options">
          {#each AIRPORTS as ap}
            <option value={ap.code}>{ap.code}: {ap.label}</option>
          {/each}
        </datalist>

        {#if searchMode === 'structured'}
          <!-- Unified Horizontal Search Bar -->
          <div class="unified-search-bar" class:oneway-bar={tripType === 'oneway'}>
            <div class="input-segment origin-segment">
              <label for="flight-origin" class="card-label">
                {activeVertical === 'stays' ? 'CITY OR HOTEL' : activeVertical === 'cars' ? 'PICK-UP' : 'FROM'}
              </label>
              <input
                id="flight-origin"
                type="text"
                list="airport-options"
                bind:value={origin}
                onblur={() => (origin = normalizeIATA(origin))}
                placeholder={activeVertical === 'stays' ? 'London, UK' : 'City or IATA (e.g. JFK)'}
                maxlength="24"
                class="airport-input"
              />
            </div>

            <div class="swap-cell">
              <button
                type="button"
                class="swap-btn"
                onclick={handleSwapAirports}
                title="Swap origin and destination"
                aria-label="Swap origin and destination"
              >
                ⇄
              </button>
            </div>

            <div class="input-segment dest-segment">
              <label for="flight-destination" class="card-label">
                {activeVertical === 'cars' ? 'DROP-OFF' : 'TO'}
              </label>
              <input
                id="flight-destination"
                type="text"
                list="airport-options"
                bind:value={destination}
                onblur={() => (destination = normalizeIATA(destination))}
                placeholder="City or IATA (e.g. LHR)"
                maxlength="24"
                class="airport-input"
              />
            </div>

            <div class="input-segment date-segment">
              <label for="flight-depart" class="card-label">
                {activeVertical === 'stays' ? 'CHECK-IN' : 'DEPART'}
              </label>
              <input
                id="flight-depart"
                type="date"
                min={todayISO}
                bind:value={departureDate}
                class="date-input"
              />
            </div>

            {#if tripType !== 'oneway'}
              <div class="input-segment date-segment">
                <label for="flight-return" class="card-label">
                  {activeVertical === 'stays' ? 'CHECK-OUT' : 'RETURN'}
                </label>
                <input
                  id="flight-return"
                  type="date"
                  min={departureDate || todayISO}
                  bind:value={returnDate}
                  class="date-input"
                />
              </div>
            {/if}

            <button
              type="button"
              class="search-submit-btn"
              disabled={loading}
              onclick={() => handleLLMFlightSearch()}
            >
              {loading
                ? 'Searching…'
                : activeVertical === 'stays'
                  ? 'Search Stays'
                  : activeVertical === 'cars'
                    ? 'Search Cars'
                    : activeVertical === 'planner'
                      ? 'Plan Trip'
                      : 'Search Flights'}
            </button>
          </div>
        {:else}
          <!-- Natural Language AI Search Mode -->
          <div class="ai-prompt-box ai-mode-active">
            <div class="ai-prompt-header">
              <label for="ai-flight-query" class="ai-prompt-title">
                AI Natural Language Flight Search
              </label>
            </div>
            <div class="ai-prompt-input-row">
              <input
                id="ai-flight-query"
                type="text"
                bind:value={naturalLanguagePrompt}
                placeholder="e.g. Find nonstop flights from JFK to London next month under $700..."
                class="ai-input"
                onkeydown={(e) => { if (e.key === 'Enter') handleLLMFlightSearch(); }}
              />
              <button
                type="button"
                class="search-submit-btn ai-mode-submit"
                disabled={loading}
                onclick={() => handleLLMFlightSearch()}
              >
                {loading ? 'Searching…' : 'Ask AI'}
              </button>
            </div>

            <!-- Suggested prompt chips -->
            <div class="chip-container">
              <span class="chip-label">Try asking:</span>
              {#each samplePrompts as chip}
                <button
                  type="button"
                  class="prompt-chip"
                  onclick={() => handleLLMFlightSearch(chip)}
                >
                  {chip}
                </button>
              {/each}
            </div>
          </div>
        {/if}

        {#if activeVertical === 'stays' || activeVertical === 'cars'}
          <div class="vertical-hint-banner">
            <span>
              {activeVertical === 'stays'
                ? 'Stays inventory is currently preview-only — running Search Stays will find matching flights to your destination, or visit Manage Bookings to log hotel & homestay reservations.'
                : 'Car rental search is currently preview-only — running Search Cars will find flights to your pick-up city.'}
            </span>
            <a href={activeVertical === 'stays' ? '/bookings' : '/route-finder'} class="vertical-hint-link">
              {activeVertical === 'stays' ? 'Go to Bookings Hub' : 'Open Route Finder'}
            </a>
          </div>
        {/if}
      </div>
      {/if}
    </div>
  </section>

  <!-- Search Results Area -->
  <section class="results-section" aria-live="polite">
    <div class="results-container">
      {#if bookingSuccessMessage}
        <div class="toast-success" role="status" aria-live="polite">
          <span>{bookingSuccessMessage}</span>
          <a href="/bookings" class="view-bookings-link">View in Bookings</a>
        </div>
      {/if}

      {#if error}
        <div class="error-banner" role="alert">
          <div class="error-banner-copy">
            <span>{error}</span>
          </div>
          <button type="button" class="retry-btn" onclick={() => handleLLMFlightSearch()}>
            Retry Search
          </button>
        </div>
      {/if}

      {#if loading}
        <!-- Skeleton Loading State -->
        <div class="results-layout" aria-busy="true" aria-label="Loading flight results">
          <aside class="filter-sidebar skeleton-card">
            <div class="skeleton-line w-40"></div>
            <div class="skeleton-line w-80"></div>
            <div class="skeleton-line w-60"></div>
            <div class="skeleton-divider"></div>
            <div class="skeleton-line w-50"></div>
            <div class="skeleton-line w-90"></div>
            <div class="skeleton-divider"></div>
            <div class="skeleton-line w-45"></div>
            <div class="skeleton-line w-75"></div>
          </aside>

          <div class="results-main">
            <div class="skeleton-bar"></div>
            <div class="flights-list">
              {#each [0, 1, 2, 3] as idx (idx)}
                <div class="flight-card skeleton-itinerary">
                  <div class="skeleton-zone-left">
                    <div class="skeleton-logo"></div>
                    <div class="skeleton-stack">
                      <div class="skeleton-line w-80"></div>
                      <div class="skeleton-line w-50"></div>
                    </div>
                  </div>
                  <div class="skeleton-zone-center">
                    <div class="skeleton-line w-90"></div>
                    <div class="skeleton-line w-60"></div>
                  </div>
                  <div class="skeleton-zone-right">
                    <div class="skeleton-line w-60"></div>
                    <div class="skeleton-btn"></div>
                  </div>
                </div>
              {/each}
            </div>
          </div>
        </div>
      {:else if searchResponse}
        <!-- AI Synthesis & Reasoning Banner -->
        <div class="ai-summary-card">
          <div class="summary-header">
            <span class="badge-ai">AI Flight Analysis</span>
            <span class="route-badge">{searchResponse.queryIntent.origin} ➔ {searchResponse.queryIntent.destination} ({searchResponse.queryIntent.cabinClass})</span>
          </div>
          <p class="summary-text">{searchResponse.summary}</p>
          <p class="reasoning-text"><strong>Why this recommendation:</strong> {searchResponse.reasoning}</p>

          {#if searchResponse.suggestedFollowUps && searchResponse.suggestedFollowUps.length > 0}
            <div class="follow-ups">
              <span class="follow-up-title">Suggested refinements:</span>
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

        <!-- Two-Column Results Layout -->
        <div class="results-layout">
          <!-- Sticky Left Filter Sidebar -->
          <aside class="filter-sidebar" aria-label="Search filters">
            <div class="filter-header">
              <h2>Filters</h2>
              {#if activeFilterCount > 0}
                <button type="button" class="reset-filters-btn" onclick={resetFilters}>
                  Reset ({activeFilterCount})
                </button>
              {/if}
            </div>

            <!-- Stops -->
            <div class="filter-group">
              <span class="filter-group-title">Stops</span>
              <div class="filter-options">
                <label class="filter-radio">
                  <input type="radio" name="stops" value="any" bind:group={stopsFilter} />
                  <span>Any stops</span>
                </label>
                <label class="filter-radio">
                  <input type="radio" name="stops" value="nonstop" bind:group={stopsFilter} />
                  <span>Nonstop only</span>
                </label>
                <label class="filter-radio">
                  <input type="radio" name="stops" value="1stop" bind:group={stopsFilter} />
                  <span>Up to 1 stop</span>
                </label>
              </div>
            </div>

            <!-- Price Slider -->
            <div class="filter-group">
              <div class="filter-label-row">
                <span class="filter-group-title">Max Price</span>
                <span class="filter-value tabular-nums">${maxPriceFilter}</span>
              </div>
              <input
                type="range"
                min={priceBounds.min}
                max={priceBounds.max}
                step="25"
                bind:value={maxPriceFilter}
                class="price-slider"
                aria-label="Maximum price"
              />
              <div class="slider-bounds tabular-nums">
                <span>${priceBounds.min}</span>
                <span>${priceBounds.max}</span>
              </div>
            </div>

            <!-- Airlines / Chains -->
            {#if availableAirlines.length > 0}
              <div class="filter-group">
                <span class="filter-group-title">Airlines &amp; Carriers</span>
                <div class="filter-options">
                  {#each availableAirlines as airline}
                    <label class="filter-checkbox">
                      <input
                        type="checkbox"
                        checked={selectedAirlines.includes(airline)}
                        onchange={() => toggleAirline(airline)}
                      />
                      <span>{airline}</span>
                    </label>
                  {/each}
                </div>
              </div>
            {/if}

            <!-- Departure Times -->
            <div class="filter-group">
              <span class="filter-group-title">Departure Times</span>
              <div class="time-chips">
                <button
                  type="button"
                  class="time-chip"
                  class:active={departureWindow === 'any'}
                  onclick={() => (departureWindow = 'any')}
                >
                  Anytime
                </button>
                <button
                  type="button"
                  class="time-chip tabular-nums"
                  class:active={departureWindow === 'morning'}
                  onclick={() => (departureWindow = 'morning')}
                >
                  Morning (05–12)
                </button>
                <button
                  type="button"
                  class="time-chip tabular-nums"
                  class:active={departureWindow === 'afternoon'}
                  onclick={() => (departureWindow = 'afternoon')}
                >
                  Afternoon (12–18)
                </button>
                <button
                  type="button"
                  class="time-chip tabular-nums"
                  class:active={departureWindow === 'evening'}
                  onclick={() => (departureWindow = 'evening')}
                >
                  Evening (18+)
                </button>
              </div>
            </div>

            <!-- Amenities -->
            <div class="filter-group">
              <span class="filter-group-title">Amenities</span>
              <div class="filter-options">
                {#each amenityOptions as amenity}
                  <label class="filter-checkbox">
                    <input
                      type="checkbox"
                      checked={selectedAmenities.includes(amenity)}
                      onchange={() => toggleAmenity(amenity)}
                    />
                    <span>{amenity}</span>
                  </label>
                {/each}
              </div>
            </div>
          </aside>

          <!-- Main Results Column -->
          <div class="results-main">
            <!-- Track Prices Toggle Banner -->
            <div class="track-prices-banner">
              <div class="track-prices-copy">
                <span class="track-icon" aria-hidden="true">
                  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="square">
                    <path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/>
                    <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>
                  </svg>
                </span>
                <div>
                  <strong>Track Prices for {origin || searchResponse.queryIntent.origin} to {destination || searchResponse.queryIntent.destination}</strong>
                  <p>
                    {trackPricesEnabled
                      ? 'Price alerts active: we will watch fare drops for your dates.'
                      : 'Get notified when fares drop or rise for this itinerary.'}
                  </p>
                </div>
              </div>
              <label class="toggle-switch">
                <input
                  type="checkbox"
                  bind:checked={trackPricesEnabled}
                  aria-label="Toggle price tracking"
                />
                <span class="toggle-track">
                  <span class="toggle-thumb"></span>
                </span>
                <span class="toggle-label">{trackPricesEnabled ? 'Tracking' : 'Track Prices'}</span>
              </label>
            </div>

            <!-- Top Sort Bar -->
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
                  <span class="sort-label">Fastest</span>
                  <span class="sort-sub">Shortest travel time</span>
                </button>
              </div>

              <div class="results-count tabular-nums">
                Showing {filteredResults.length} of {searchResponse.results.length} itineraries
              </div>
            </div>

            <!-- Horizontal Itinerary Cards List -->
            {#if filteredResults.length === 0}
              <div class="empty-filter-state">
                <div class="empty-icon" aria-hidden="true">
                  <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="square">
                    <circle cx="12" cy="12" r="10"/>
                    <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/>
                  </svg>
                </div>
                <h3>No itineraries match your active filters</h3>
                <p>Try widening your max price, allowing 1+ stops, or resetting all filters.</p>
                <button type="button" class="reset-cta-btn" onclick={resetFilters}>
                  Reset Filters
                </button>
              </div>
            {:else}
              <div class="flights-list">
                {#each filteredResults as flight, idx (flight.id)}
                  {@const dealBadges = getDealBadges(flight, idx)}
                  <article class="flight-card">
                    {#if dealBadges.length > 0}
                      <div class="deal-badges-row">
                        {#each dealBadges as badge}
                          <span
                            class="deal-pill"
                            class:deal-best={badge.kind === 'best'}
                            class:deal-cheapest={badge.kind === 'cheapest'}
                            class:deal-cancel={badge.kind === 'free-cancel'}
                          >
                            {badge.label}
                          </span>
                        {/each}
                      </div>
                    {/if}

                    <div class="itinerary-three-zone">
                      <!-- Left Zone: Airline/Carrier Logo & Name -->
                      <div class="zone-left">
                        <div class="carrier-logo-box" aria-hidden="true">
                          <span>{flight.airlineCode}</span>
                        </div>
                        <div class="carrier-meta">
                          <span class="carrier-title">{flight.airline}</span>
                          <span class="flight-num tabular-nums">{flight.flightNumber} · {flight.cabinClass}</span>
                        </div>
                      </div>

                      <!-- Center Zone: Visual Route Timeline -->
                      <div class="zone-center">
                        <div class="schedule-endpoint">
                          <span class="flight-time tabular-nums">{flight.departureTime}</span>
                          <span class="airport-code">{flight.origin}</span>
                          {#if departureDate || searchResponse?.queryIntent?.departureDate}
                            <span class="flight-date-sub tabular-nums">{departureDate || searchResponse?.queryIntent?.departureDate}</span>
                          {/if}
                        </div>

                        <div class="route-line-block">
                          <span class="duration-text tabular-nums">{flight.duration}</span>
                          <div class="route-visual">
                            <span class="dot"></span>
                            <span class="line"></span>
                            {#if flight.stops > 0}
                              <span class="layover-dot" title="{flight.stops} stop: {flight.stopAirports?.join(', ')}"></span>
                            {/if}
                            <span class="dot"></span>
                          </div>
                          <span class="stops-text tabular-nums" class:nonstop={flight.stops === 0}>
                            {flight.stops === 0 ? 'Nonstop' : `${flight.stops} stop · ${flight.stopAirports?.join(', ') || 'Layover'}`}
                          </span>
                        </div>

                        <div class="schedule-endpoint align-end">
                          <span class="flight-time tabular-nums">
                            {flight.arrivalTime}
                            {#if isOvernightFlight(flight.departureTime, flight.arrivalTime)}
                              <sup class="next-day-badge" title="Arrives next day">+1 day</sup>
                            {/if}
                          </span>
                          <span class="airport-code">{flight.destination}</span>
                        </div>
                      </div>

                      <!-- Right Zone: Provider Summary, Tabular Price & Save / View Deal CTAs -->
                      <div class="zone-right">
                        <span class="provider-summary">{flight.airline} · Direct fare</span>
                        <div class="price-display tabular-nums">
                          <span class="currency-symbol">$</span>
                          <span class="price-amount">{flight.price.toFixed(0)}</span>
                        </div>

                        <div class="actions-group">
                          <button
                            type="button"
                            class="view-deal-btn"
                            onclick={() => handleBookFlight(flight)}
                            title="Save flight to your trips"
                          >
                            Save to trips
                          </button>
                          {#if flight.partnerUrl || flight.bookingLink}
                            <a
                              href={flight.partnerUrl || flight.bookingLink}
                              target="_blank"
                              rel="noopener noreferrer"
                              class="save-booking-btn"
                            >
                              View Deal
                            </a>
                          {/if}
                        </div>
                      </div>
                    </div>

                    {#if flight.llmRecommendationReason}
                      <div class="card-footer-ai">
                        <span class="ai-commentary">{flight.llmRecommendationReason}</span>
                      </div>
                    {/if}
                  </article>
                {/each}
              </div>
            {/if}
          </div>
        </div>
      {/if}

      <!--
        TODO(home-travel-deals): Before the user has searched anything (!searchResponse && !loading),
        fetch and display live curated/personalized deals of where to travel from the user's nearest airport
        (e.g., seasonal fare drops, weekend getaways, and explore-map deals).
      -->
      <!-- Popular Route Deals (16:9 Destination Grid) -->
      <section class="deals-section" aria-labelledby="popular-deals-heading">
        <div class="deals-header">
          <div>
            <h2 id="popular-deals-heading">Popular Route Deals</h2>
            <p class="deals-subtitle">Explore trending city pairs with live starting fares.</p>
          </div>
          <a href="/route-finder" class="deals-explore-link">Ask AI Route Finder</a>
        </div>

        <div class="deals-grid">
          {#each popularDestinations as deal (deal.routeTitle)}
            <button
              type="button"
              class="deal-card"
              onclick={() => handleSelectDestinationDeal(deal)}
            >
              <div class="deal-plate wf-plate">
                <div class="deal-plate-top">
                  <span class="deal-overlay-badge">{deal.badge}</span>
                  <span class="deal-plate-fare wf-figure tabular-nums">${deal.startingPrice}</span>
                </div>
                <div class="deal-overlay-codes tabular-nums">{deal.originCode} → {deal.destCode}</div>
              </div>
              <div class="deal-body">
                <div class="deal-title-row">
                  <span class="deal-route-title">{deal.routeTitle}</span>
                </div>
                <p class="deal-meta tabular-nums">{deal.meta}</p>
              </div>
            </button>
          {/each}
        </div>
      </section>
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
    background: var(--color-paper-2);
    padding: var(--space-xl) var(--gutter) var(--space-lg);
    border-bottom: var(--rule-bar) solid var(--color-ink);
  }

  .hero-container {
    max-width: var(--container);
    margin: 0 auto;
  }

  .hero-title {
    font-size: var(--text-3xl);
    font-weight: 800;
    margin-bottom: var(--space-xs);
    letter-spacing: var(--tracking-display);
  }

  .hero-subtitle {
    color: var(--text-muted);
    font-size: 1.05rem;
    margin-bottom: 1.5rem;
  }

  /* Vertical Category Switcher */
  .vertical-tabs {
    display: inline-flex;
    align-items: center;
    gap: 0;
    margin-bottom: var(--space-md);
    padding: 0;
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    flex-wrap: wrap;
  }

  .vertical-tab {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: var(--space-xs);
    min-height: 40px;
    padding: var(--space-xs) var(--space-md);
    border: var(--rule-bar) solid transparent;
    border-radius: var(--radius-card);
    background: transparent;
    color: var(--color-ink-2);
    font-size: var(--text-sm);
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
    transition: color var(--dur-micro) steps(1), background-color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .vertical-tab:hover {
      color: var(--color-ink);
      background-color: var(--color-paper-3);
    }
  }

  .vertical-tab.active {
    background-color: var(--color-ink);
    border-color: var(--color-ink);
    color: var(--color-paper);
    font-weight: 800;
  }

  .vertical-tab.active::after {
    display: none;
  }

  .vertical-icon {
    width: 1rem;
    height: 1rem;
    flex-shrink: 0;
  }

  .search-box {
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-lg);
  }

  .search-toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 0.9rem;
    flex-wrap: wrap;
    gap: 0.75rem;
  }

  .toolbar-group {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
  }

  .select-pill {
    background-color: var(--color-paper-2);
    color: var(--color-ink);
    border: var(--rule-hair) solid var(--color-ink-rule);
    min-height: 36px;
    padding: var(--space-2xs) var(--space-sm);
    border-radius: var(--radius-pill);
    font-size: var(--text-xs);
    font-weight: 500;
    cursor: pointer;
    transition: border-color var(--dur-micro) steps(1), background-color var(--dur-micro) steps(1);
  }

  .select-pill:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }

  /* Unified Horizontal Search Bar */
  .unified-search-bar {
    display: grid;
    grid-template-columns: minmax(0, 1.15fr) 0px minmax(0, 1.15fr) minmax(0, 0.95fr) minmax(0, 0.95fr) auto;
    align-items: stretch;
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    overflow: visible;
  }

  .unified-search-bar.oneway-bar {
    grid-template-columns: minmax(0, 1.25fr) 0px minmax(0, 1.25fr) minmax(0, 1fr) auto;
  }

  .input-segment {
    padding: 0.65rem 1rem;
    display: flex;
    flex-direction: column;
    justify-content: center;
    gap: 0.18rem;
    border-right: 1px solid var(--border);
    transition: background-color 0.15s ease, box-shadow 0.15s ease;
    min-width: 0;
  }

  .input-segment:first-child {
    border-top-left-radius: var(--radius-md);
    border-bottom-left-radius: var(--radius-md);
    padding-right: 1.35rem;
  }

  .dest-segment {
    padding-left: 1.35rem;
  }

  .input-segment:focus-within {
    background-color: var(--brand-primary-soft);
    box-shadow: inset 0 0 0 2px var(--border-focus);
  }

  .swap-cell {
    position: relative;
    width: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 2;
  }

  .card-label {
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-muted);
  }

  .mode-toggle {
    display: inline-flex;
    padding: var(--space-3xs);
    background-color: var(--color-paper-2);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    gap: var(--space-3xs);
  }

  .mode-btn {
    border: none;
    background: transparent;
    color: var(--color-ink-2);
    font-size: var(--text-xs);
    font-weight: 500;
    white-space: nowrap;
    padding: var(--space-xs) var(--space-sm);
    border-radius: var(--radius-card);
    cursor: pointer;
    transition: background-color var(--dur-micro) steps(1), color var(--dur-micro) steps(1);
  }

  .mode-btn.active {
    background-color: var(--color-ink);
    color: var(--color-paper);
    font-weight: 800;
  }

  .collapsed-search-bar {
    position: sticky;
    top: 4.25rem;
    z-index: 40;
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 0.75rem 1.15rem;
    box-shadow: var(--shadow-md);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    flex-wrap: wrap;
  }

  .collapsed-summary {
    display: flex;
    align-items: center;
    gap: 0.9rem;
    flex-wrap: wrap;
    font-size: 0.9rem;
    color: var(--text-muted);
  }

  .collapsed-summary strong {
    color: var(--text);
    font-size: 0.98rem;
  }

  .edit-search-btn {
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
    border: 1px solid transparent;
    padding: 0.45rem 0.9rem;
    border-radius: var(--radius-sm);
    font-size: 0.85rem;
    font-weight: 700;
    cursor: pointer;
  }

  .edit-search-btn:hover {
    border-color: var(--brand-primary);
  }

  .ai-mode-active {
    margin-top: 0;
    padding-top: 0;
    border-top: none;
  }

  .ai-mode-submit {
    border-radius: var(--radius-md);
    padding: 0.75rem 1.5rem;
  }

  .flight-date-sub {
    font-size: 0.8rem;
    color: var(--text-muted);
  }

  .next-day-badge {
    font-size: 0.78rem;
    font-weight: 700;
    color: var(--warning);
    margin-left: 0.25rem;
  }

  .airport-input, .date-input {
    background: transparent;
    border: none;
    color: var(--text);
    font-size: 1rem;
    font-weight: 700;
    outline: none;
    width: 100%;
    min-width: 0;
  }

  .swap-btn {
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    color: var(--color-ink);
    width: 36px;
    height: 36px;
    border-radius: var(--radius-card);
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    font-size: var(--text-md);
    transition: background-color var(--dur-micro) steps(1), color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1);
    flex-shrink: 0;
  }

  @media (hover: hover) {
    .swap-btn:hover {
      border-color: var(--color-accent);
      background-color: var(--color-accent-soft);
      color: var(--color-accent);
    }
  }

  .search-submit-btn {
    background-color: var(--color-accent);
    color: var(--color-accent-ink);
    border: none;
    padding: 0 var(--space-lg);
    border-radius: var(--radius-card);
    font-size: var(--text-md);
    font-weight: 800;
    cursor: pointer;
    transition: background-color var(--dur-micro) steps(1);
    white-space: nowrap;
  }

  .search-submit-btn:hover:not(:disabled) {
    background-color: var(--brand-cta-hover);
  }

  .search-submit-btn:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }

  .vertical-hint-banner {
    margin-top: 0.85rem;
    padding: 0.65rem 0.9rem;
    border-radius: var(--radius-sm);
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    font-size: 0.82rem;
    color: var(--text-muted);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .vertical-hint-link {
    color: var(--brand-primary);
    font-weight: 700;
    white-space: nowrap;
  }

  .vertical-hint-link:hover {
    text-decoration: underline;
  }

  @media (max-width: 900px) {
    .unified-search-bar,
    .unified-search-bar.oneway-bar {
      grid-template-columns: 1fr;
    }

    .input-segment {
      border-right: none;
      border-bottom: 1px solid var(--border);
      padding: 0.7rem 0.95rem;
    }

    .input-segment:first-child {
      border-top-left-radius: var(--radius-md);
      border-top-right-radius: var(--radius-md);
      border-bottom-left-radius: 0;
      padding-right: 0.95rem;
    }

    .dest-segment {
      padding-left: 0.95rem;
    }

    .swap-cell {
      width: 100%;
      height: 0;
      justify-content: flex-end;
      padding-right: 1rem;
    }

    .search-submit-btn {
      padding: 0.95rem 1.25rem;
      border-radius: 0 0 calc(var(--radius-md) - 1px) calc(var(--radius-md) - 1px);
    }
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

  .ai-prompt-title {
    font-size: var(--text-sm);
    font-weight: 800;
    color: var(--color-accent);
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
    background-color: var(--color-paper-2);
    border: var(--rule-hair) solid var(--color-ink-rule);
    color: var(--color-ink-2);
    padding: var(--space-2xs) var(--space-sm);
    border-radius: var(--radius-pill);
    font-size: var(--text-xs);
    cursor: pointer;
    transition: color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1), background-color var(--dur-micro) steps(1);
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
    background-color: var(--color-price-drop-bg);
    border: 1px solid var(--color-price-drop);
    color: var(--color-price-drop);
    padding: 0.85rem 1.25rem;
    border-radius: var(--radius-md);
    font-weight: 600;
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .view-bookings-link {
    font-weight: 700;
    text-decoration: underline;
    color: var(--color-price-drop);
  }

  .error-banner {
    background-color: var(--color-price-rise-bg);
    border: 1px solid var(--color-price-rise);
    color: var(--color-price-rise);
    padding: 1rem 1.25rem;
    border-radius: var(--radius-md);
    font-weight: 500;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    flex-wrap: wrap;
  }

  .error-banner-copy {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  .retry-btn {
    background-color: var(--surface);
    border: 1px solid var(--color-price-rise);
    color: var(--color-price-rise);
    padding: 0.4rem 0.85rem;
    border-radius: var(--radius-sm);
    font-size: 0.82rem;
    font-weight: 700;
    cursor: pointer;
  }

  @media (hover: hover) {
    .retry-btn:hover {
      background-color: var(--color-error);
      color: var(--color-accent-ink);
    }
  }

  /* AI Summary Card */
  .ai-summary-card {
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-md);
    display: flex;
    flex-direction: column;
    gap: var(--space-xs);
  }

  .summary-header {
    display: flex;
    align-items: center;
    gap: var(--space-sm);
  }

  .badge-ai {
    background-color: var(--color-accent);
    color: var(--color-accent-ink);
    font-size: var(--text-xs);
    font-weight: 800;
    padding: var(--space-2xs) var(--space-xs);
    border-radius: var(--radius-card);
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
    font-size: var(--text-xs);
    color: var(--color-muted);
    font-weight: 800;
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

  /* Two-Column Results Layout */
  .results-layout {
    display: grid;
    grid-template-columns: 270px minmax(0, 1fr);
    gap: 1.5rem;
    align-items: start;
  }

  .filter-sidebar {
    position: sticky;
    top: 4.5rem;
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-md);
    display: flex;
    flex-direction: column;
    gap: var(--space-md);
  }

  .filter-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding-bottom: 0.65rem;
    border-bottom: 1px solid var(--border);
  }

  .filter-header h2 {
    font-size: var(--text-md);
    font-weight: 800;
    text-wrap: balance;
  }

  .reset-filters-btn {
    background: transparent;
    border: none;
    color: var(--color-accent);
    font-size: var(--text-xs);
    font-weight: 800;
    white-space: nowrap;
    cursor: pointer;
  }

  .reset-filters-btn:hover {
    text-decoration: underline;
  }

  .filter-group {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    padding-bottom: 1rem;
    border-bottom: 1px solid var(--border);
  }

  .filter-group:last-child {
    border-bottom: none;
    padding-bottom: 0;
  }

  .filter-group-title {
    font-size: var(--text-xs);
    font-weight: 800;
    color: var(--color-ink-2);
  }

  .filter-label-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .filter-value {
    font-size: 0.85rem;
    font-weight: 700;
    color: var(--brand-primary);
  }

  .filter-options {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .filter-radio,
  .filter-checkbox {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.85rem;
    color: var(--text);
    cursor: pointer;
  }

  .filter-radio input,
  .filter-checkbox input {
    accent-color: var(--brand-primary);
    cursor: pointer;
  }

  .price-slider {
    width: 100%;
    accent-color: var(--brand-primary);
    cursor: pointer;
  }

  .slider-bounds {
    display: flex;
    justify-content: space-between;
    font-size: 0.75rem;
    color: var(--text-muted);
  }

  .time-chips {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0.4rem;
  }

  .time-chip {
    background-color: var(--color-paper-2);
    border: var(--rule-hair) solid var(--color-ink-rule);
    color: var(--color-ink-2);
    padding: var(--space-xs) var(--space-xs);
    border-radius: var(--radius-card);
    font-size: var(--text-xs);
    font-weight: 500;
    cursor: pointer;
    text-align: center;
    transition: color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1), background-color var(--dur-micro) steps(1);
  }

  .time-chip:hover {
    color: var(--text);
    border-color: var(--border-strong);
  }

  .time-chip.active {
    background-color: var(--brand-primary-soft);
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .results-main {
    display: flex;
    flex-direction: column;
    gap: 1rem;
    min-width: 0;
  }

  /* Track Prices Toggle Banner */
  .track-prices-banner {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 0.85rem 1.15rem;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    flex-wrap: wrap;
    box-shadow: var(--shadow-sm);
  }

  .track-prices-copy {
    display: flex;
    align-items: center;
    gap: 0.75rem;
  }

  .track-icon {
    font-size: 1.25rem;
  }

  .track-prices-copy strong {
    font-size: 0.9rem;
    display: block;
  }

  .track-prices-copy p {
    font-size: 0.8rem;
    color: var(--text-muted);
    margin: 0;
  }

  .toggle-switch {
    display: inline-flex;
    align-items: center;
    gap: 0.55rem;
    cursor: pointer;
    user-select: none;
  }

  .toggle-switch input {
    position: absolute;
    opacity: 0;
    width: 0;
    height: 0;
  }

  .toggle-track {
    width: 44px;
    height: 24px;
    border-radius: var(--radius-pill);
    background-color: var(--color-ink-rule);
    padding: var(--space-2xs);
    display: inline-flex;
    align-items: center;
    transition: background-color var(--dur-micro) steps(1);
  }

  .toggle-thumb {
    width: 16px;
    height: 16px;
    border-radius: var(--radius-pill);
    background-color: var(--color-paper-3);
    transition: transform var(--dur-micro) var(--ease-out);
  }

  .toggle-switch input:checked + .toggle-track {
    background-color: var(--color-price-drop);
  }

  .toggle-switch input:checked + .toggle-track .toggle-thumb {
    transform: translateX(18px);
  }

  .toggle-label {
    font-size: 0.82rem;
    font-weight: 700;
    color: var(--text);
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
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    overflow: hidden;
  }

  .sort-tab {
    background: transparent;
    border: none;
    padding: var(--space-sm) var(--space-md);
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    justify-content: center;
    text-align: left;
    gap: var(--space-3xs);
    white-space: nowrap;
    cursor: pointer;
    border-right: var(--rule-hair) solid var(--color-rule);
    transition: background-color var(--dur-micro) steps(1);
    min-width: 0;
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
    line-height: 1.2;
  }

  .sort-sub {
    font-size: 0.72rem;
    color: var(--text-muted);
    line-height: 1.25;
  }

  @media (max-width: 640px) {
    .sort-tabs {
      width: 100%;
    }

    .sort-tab {
      padding: 0.55rem 0.65rem;
    }
  }

  .results-count {
    font-size: 0.85rem;
    color: var(--text-muted);
  }

  .empty-filter-state {
    background-color: var(--surface);
    border: 1px dashed var(--border-strong);
    border-radius: var(--radius-lg);
    padding: 2.5rem 1.5rem;
    text-align: center;
    color: var(--text-muted);
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.65rem;
  }

  .empty-icon {
    font-size: 2rem;
  }

  .empty-filter-state h3 {
    font-size: 1.05rem;
    color: var(--text);
  }

  .empty-filter-state p {
    font-size: 0.88rem;
    max-width: 380px;
  }

  .reset-cta-btn {
    margin-top: var(--space-xs);
    background-color: var(--color-accent);
    color: var(--color-accent-ink);
    border: var(--rule-bar) solid var(--color-accent);
    min-height: 40px;
    padding: var(--space-xs) var(--space-md);
    border-radius: var(--radius-card);
    font-size: var(--text-sm);
    font-weight: 800;
    cursor: pointer;
    transition: background-color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1);
  }

  .reset-cta-btn:hover {
    background-color: var(--brand-primary-hover);
  }

  /* Flight Cards List */
  .flights-list {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }

  .flight-card {
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-md) var(--space-lg);
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
    transition: border-color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .flight-card:hover {
      border-color: var(--color-accent);
    }
  }

  .deal-badges-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
  }

  .deal-pill {
    font-size: 0.72rem;
    font-weight: 700;
    padding: 0.18rem 0.6rem;
    border-radius: 999px;
    background-color: var(--surface-alt);
    color: var(--text-muted);
  }

  .deal-pill.deal-best {
    background-color: var(--color-deal-best-bg);
    color: var(--color-deal-best);
  }

  .deal-pill.deal-cheapest {
    background-color: var(--color-price-drop-bg);
    color: var(--color-price-drop);
  }

  .deal-pill.deal-cancel {
    background-color: var(--color-nonstop-bg);
    color: var(--color-nonstop);
  }

  /* Three-Zone Horizontal Itinerary Card */
  .itinerary-three-zone {
    display: grid;
    grid-template-columns: minmax(150px, 1.1fr) minmax(240px, 2fr) minmax(175px, 1fr);
    align-items: center;
    gap: 1.25rem;
  }

  .zone-left {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    min-width: 0;
  }

  .carrier-logo-box {
    width: 40px;
    height: 40px;
    border-radius: var(--radius-sm);
    background-color: var(--brand-primary-soft);
    border: 1px solid var(--border);
    color: var(--brand-primary);
    font-weight: 800;
    font-size: 0.82rem;
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .carrier-meta {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .carrier-title {
    font-size: 0.95rem;
    font-weight: 700;
    color: var(--text);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .flight-num {
    font-size: 0.78rem;
    color: var(--text-muted);
  }

  .zone-center {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.9rem;
  }

  .schedule-endpoint {
    display: flex;
    flex-direction: column;
    min-width: 64px;
  }

  .schedule-endpoint.align-end {
    align-items: flex-end;
    text-align: right;
  }

  .flight-time {
    font-size: 1.25rem;
    font-weight: 800;
    font-variant-numeric: tabular-nums;
    color: var(--text);
  }

  .airport-code {
    font-size: 0.82rem;
    font-weight: 700;
    color: var(--brand-primary);
  }

  .route-line-block {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.25rem;
    flex: 1;
    min-width: 100px;
  }

  .duration-text {
    font-size: 0.8rem;
    color: var(--text-muted);
    font-variant-numeric: tabular-nums;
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
    background-color: var(--border-strong);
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
    font-size: 0.72rem;
    color: var(--warning);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }

  .stops-text.nonstop {
    color: var(--color-nonstop);
    background-color: var(--color-nonstop-bg);
    padding: 0.1rem 0.5rem;
    border-radius: 999px;
  }

  .zone-right {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 0.3rem;
    padding-left: 1rem;
    border-left: 1px solid var(--border);
  }

  .provider-summary {
    font-size: 0.75rem;
    color: var(--text-muted);
    text-align: right;
  }

  .price-display {
    display: flex;
    align-items: baseline;
    color: var(--text);
    font-variant-numeric: tabular-nums;
  }

  .currency-symbol {
    font-size: 1.05rem;
    font-weight: 700;
  }

  .price-amount {
    font-size: 1.75rem;
    font-weight: 900;
    letter-spacing: -0.5px;
    font-variant-numeric: tabular-nums;
  }

  .actions-group {
    display: flex;
    gap: 0.45rem;
    margin-top: 0.2rem;
  }

  .view-deal-btn {
    background-color: var(--color-accent);
    color: var(--color-accent-ink);
    border: var(--rule-bar) solid var(--color-accent);
    min-height: 40px;
    padding: var(--space-xs) var(--space-md);
    border-radius: var(--radius-card);
    font-weight: 800;
    font-size: var(--text-sm);
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition: background-color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1);
    white-space: nowrap;
  }

  .view-deal-btn:hover {
    background-color: var(--brand-cta-hover);
  }

  .save-booking-btn {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.5rem 0.75rem;
    border-radius: var(--radius-sm);
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
    transition: border-color 0.15s ease, color 0.15s ease;
  }

  .save-booking-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .card-footer-ai {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.5rem 0.85rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.83rem;
    color: var(--text-muted);
  }

  /* Skeleton Loading State */
  @keyframes shimmer {
    0% { background-position: 200% 0; }
    100% { background-position: -200% 0; }
  }

  @media (prefers-reduced-motion: reduce) {
    .skeleton-line,
    .skeleton-logo,
    .skeleton-btn,
    .skeleton-bar {
      animation: none;
    }
  }

  .skeleton-line,
  .skeleton-logo,
  .skeleton-btn,
  .skeleton-bar {
    background: linear-gradient(90deg, var(--surface-alt) 25%, var(--border) 50%, var(--surface-alt) 75%);
    background-size: 200% 100%;
    animation: shimmer 1.4s infinite linear;
    border-radius: 6px;
  }

  .skeleton-line {
    height: 12px;
  }

  .skeleton-line.w-40 { width: 40%; }
  .skeleton-line.w-45 { width: 45%; }
  .skeleton-line.w-50 { width: 50%; }
  .skeleton-line.w-60 { width: 60%; }
  .skeleton-line.w-75 { width: 75%; }
  .skeleton-line.w-80 { width: 80%; }
  .skeleton-line.w-90 { width: 90%; }

  .skeleton-divider {
    height: 1px;
    background-color: var(--border);
  }

  .skeleton-bar {
    height: 54px;
    border-radius: var(--radius-md);
  }

  .skeleton-itinerary {
    display: grid;
    grid-template-columns: 1.1fr 2fr 1fr;
    align-items: center;
    gap: 1.25rem;
  }

  .skeleton-zone-left {
    display: flex;
    align-items: center;
    gap: 0.75rem;
  }

  .skeleton-logo {
    width: 40px;
    height: 40px;
    border-radius: var(--radius-sm);
    flex-shrink: 0;
  }

  .skeleton-stack {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .skeleton-zone-center,
  .skeleton-zone-right {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
  }

  .skeleton-zone-right {
    align-items: flex-end;
  }

  .skeleton-btn {
    width: 110px;
    height: 36px;
    border-radius: var(--radius-sm);
  }

  @media (max-width: 960px) {
    .results-layout {
      grid-template-columns: 1fr;
    }

    .filter-sidebar {
      position: static;
    }
  }

  @media (max-width: 768px) {
    .itinerary-three-zone,
    .skeleton-itinerary {
      grid-template-columns: 1fr;
      gap: 1rem;
    }

    .zone-right {
      align-items: flex-start;
      padding-left: 0;
      padding-top: 0.75rem;
      border-left: none;
      border-top: 1px solid var(--border);
    }

    .provider-summary {
      text-align: left;
    }
  }

  /* Popular Route Deals (Wayfind Departure Plates) */
  .deals-section {
    margin-top: var(--space-lg);
    display: flex;
    flex-direction: column;
    gap: var(--space-md);
  }

  .deals-header {
    display: flex;
    justify-content: space-between;
    align-items: flex-end;
    gap: var(--space-md);
    flex-wrap: wrap;
  }

  .deals-header h2 {
    font-size: var(--text-xl);
    font-weight: 800;
    letter-spacing: var(--tracking-display);
    text-wrap: balance;
  }

  .deals-subtitle {
    font-size: var(--text-sm);
    color: var(--color-ink-2);
    margin-top: var(--space-2xs);
  }

  .deals-explore-link {
    font-size: var(--text-sm);
    font-weight: 800;
    color: var(--color-ink);
    text-decoration: underline;
    text-underline-offset: 0.16em;
  }

  @media (hover: hover) {
    .deals-explore-link:hover {
      color: var(--color-accent);
    }
  }

  .deals-grid {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: var(--space-md);
  }

  .deal-card {
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    overflow: hidden;
    text-align: left;
    cursor: pointer;
    transition: border-color var(--dur-micro) steps(1), background-color var(--dur-micro) steps(1);
    display: flex;
    flex-direction: column;
    padding: 0;
  }

  @media (hover: hover) {
    .deal-card:hover {
      border-color: var(--color-accent);
    }
  }

  .deal-plate {
    width: 100%;
    padding: var(--space-md);
    border: none;
    border-bottom: var(--rule-bar) solid var(--color-ink);
    display: flex;
    flex-direction: column;
    gap: var(--space-md);
  }

  .deal-plate-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-xs);
  }

  .deal-overlay-badge {
    background-color: transparent;
    color: var(--color-paper);
    border: var(--rule-hair) solid var(--color-ink-rule);
    font-size: var(--text-xs);
    font-weight: 500;
    padding: var(--space-3xs) var(--space-xs);
    border-radius: var(--radius-card);
    white-space: nowrap;
  }

  .deal-plate-fare {
    font-size: var(--text-xl);
    font-weight: 800;
    line-height: 1;
  }

  .deal-overlay-codes {
    color: var(--color-paper);
    font-family: var(--font-display);
    font-size: var(--text-lg);
    font-weight: 800;
    letter-spacing: var(--tracking-display);
  }

  @media (prefers-color-scheme: dark) {
    .deal-overlay-badge {
      color: var(--color-ink);
    }
    .deal-overlay-codes {
      color: var(--color-ink);
    }
  }

  .deal-body {
    padding: var(--space-md);
    display: flex;
    flex-direction: column;
    gap: var(--space-2xs);
  }

  .deal-title-row {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 0.5rem;
  }

  .deal-route-title {
    font-size: 0.95rem;
    font-weight: 700;
    color: var(--text);
  }

  .deal-meta {
    font-size: 0.78rem;
    color: var(--text-muted);
  }

  @media (max-width: 1024px) {
    .deals-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }

  @media (max-width: 640px) {
    .hero-section {
      padding: 1.5rem 1rem;
    }

    .results-section {
      padding: 0 1rem 2.5rem;
    }

    .deals-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
