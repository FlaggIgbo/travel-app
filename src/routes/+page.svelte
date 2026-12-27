<script lang="ts">
  import { onMount } from 'svelte';
  import {
    authState,
    openAuthModal,
    connectFlightClaw,
    disconnectFlightClaw,
    checkFlightClawStatus,
    setFlightClawStatus
  } from '$lib/auth.svelte';
  import { reportClientError } from '$lib/telemetry';
  import {
    parseRetryAfterSeconds,
    tooManyRequestsMessage,
    temporarilyUnavailableMessage
  } from '$lib/rateLimit';
  import { streamFlightSearch } from '$lib/flightSearchStream';
  import { COMMON_COUNTRIES, OTHER_COUNTRIES } from '$lib/countries';

  // Types
  interface FlightLeg {
    airline?: string;
    airlineCode?: string;
    flightNumber?: string;
    origin: string;
    originCity?: string;
    destination: string;
    destinationCity?: string;
    departureDate?: string;
    departureTime: string;
    arrivalDate?: string;
    arrivalTime: string;
    duration: string;
    stops: number;
    stopAirports?: string[];
  }

  interface FlightResult {
    id: string;
    airline: string;
    airlineCode: string;
    flightNumber: string;
    origin: string;
    originCity: string;
    destination: string;
    destinationCity: string;
    departureDate?: string;
    departureTime: string;
    arrivalDate?: string;
    arrivalTime: string;
    duration: string;
    stops: number;
    stopAirports?: string[];
    legs?: FlightLeg[];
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
    originAirports?: string[];
    destination: string;
    destinationAirports?: string[];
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
    source?: string;
    sourceNote?: string;
    partnerUrl?: string;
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
  let flightclawNotice = $state<{ kind: 'success' | 'error'; text: string } | null>(null);
  let disconnectingFlightClaw = $state(false);
  let searchStage = $state<'parsing' | 'fetching' | 'explaining'>('parsing');
  let searchStageMessage = $state('Preparing live flight search...');
  let searchIntentPreview = $state<FlightSearchIntent | null>(null);
  let searchElapsedSecs = $state(0);
  let searchAbortController = $state<AbortController | null>(null);
  let explainPending = $state(false);

  // FlightClaw Direct Checkout modal state
  interface CheckoutPassengerForm {
    givenName: string;
    familyName: string;
    bornOn: string;
    gender: 'm' | 'f';
    title: 'mr' | 'ms' | 'mrs' | 'miss' | 'dr';
    nationality: string;
    email: string;
    phoneNumber: string;
  }

  let checkoutFlight = $state<FlightResult | null>(null);
  let checkoutMode = $state<'details' | 'saved'>('details');
  let checkoutSavedTravelers = $state('');
  let checkoutPassengers = $state<CheckoutPassengerForm[]>([]);
  let checkoutSubmitting = $state(false);
  let checkoutError = $state<string | null>(null);
  let checkoutExpired = $state(false);
  let checkoutResult = $state<{
    checkoutUrl: string;
    checkoutId?: string;
    totalAmount?: number;
    totalCurrency?: string;
  } | null>(null);

  const isFlightClawConnected = $derived(authState.flightclawStatus === 'connected');
  const flightClawCtaLabel = $derived(
    authState.flightclawStatus === 'expired' ? 'Reconnect FlightClaw' : 'Connect FlightClaw'
  );

  // Client-side KAYAK deep link matching BuildKayakSearchURLWithOptions on the backend.
  const kayakShortcutUrl = $derived.by(() => {
    const orig = normalizeIATA(origin);
    const dst = normalizeIATA(destination);
    if (!orig || !dst) return 'https://www.kayak.com/flights';
    let path = `https://www.kayak.com/flights/${encodeURIComponent(orig)}-${encodeURIComponent(dst)}`;
    if (departureDate) {
      path += `/${encodeURIComponent(departureDate)}`;
      if (tripType !== 'oneway' && returnDate) {
        path += `/${encodeURIComponent(returnDate)}`;
      }
    }
    const cabin = cabinClass.trim().toLowerCase();
    if (cabin === 'premium economy' || cabin === 'premium_economy' || cabin === 'premium') {
      path += '/premium';
    } else if (cabin === 'business') {
      path += '/business';
    } else if (cabin === 'first' || cabin === 'first class') {
      path += '/first';
    }
    if (passengers > 1) {
      path += `/${passengers}adults`;
    }
    const filters: string[] = [];
    if (bags === '1checked') filters.push('bfc=1');
    else if (bags === '2checked') filters.push('bfc=2');
    else filters.push('cfc=1');
    let query = 'sort=bestflight_a';
    if (filters.length > 0) {
      query += `&fs=${encodeURIComponent(filters.join(';'))}`;
    }
    return `${path}?${query}`;
  });

  const FLIGHTCLAW_ERROR_MESSAGES: Record<string, string> = {
    access_denied: 'FlightClaw connection was cancelled.',
    invalid_state: 'FlightClaw sign-in session expired. Please try connecting again.',
    discovery_failed: 'Could not reach FlightClaw OAuth discovery endpoint. Please try again.',
    token_exchange_failed: 'FlightClaw sign-in succeeded, but token exchange failed. Please retry.',
    not_configured: 'FlightClaw is not configured on this server.',
    oauth_failed: 'Could not connect FlightClaw. Please try again.'
  };

  onMount(() => {
    if (typeof window === 'undefined') return;
    const url = new URL(window.location.href);
    const fcStatus = url.searchParams.get('flightclaw');
    const fcErr = url.searchParams.get('flightclaw_error');
    if (fcStatus === 'connected') {
      url.searchParams.delete('flightclaw');
      window.history.replaceState({}, '', url.pathname + (url.searchParams.toString() ? `?${url.searchParams.toString()}` : '') + url.hash);
      void checkFlightClawStatus().then((status) => {
        if (status === 'connected') {
          flightclawNotice = {
            kind: 'success',
            text: 'FlightClaw connected — searches now query live fares across 300+ airlines.'
          };
        } else {
          flightclawNotice = {
            kind: 'error',
            text: authState.flightclawReason || 'FlightClaw session could not be loaded. Please reconnect.'
          };
        }
      });
    } else if (fcErr) {
      setFlightClawStatus('disconnected');
      flightclawNotice = {
        kind: 'error',
        text: FLIGHTCLAW_ERROR_MESSAGES[fcErr] || 'Could not connect FlightClaw. Please try again.'
      };
      url.searchParams.delete('flightclaw_error');
      window.history.replaceState({}, '', url.pathname + (url.searchParams.toString() ? `?${url.searchParams.toString()}` : '') + url.hash);
    } else {
      void checkFlightClawStatus();
    }

    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        void checkFlightClawStatus();
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => document.removeEventListener('visibilitychange', onVisibility);
  });

  async function handleDisconnectFlightClaw() {
    disconnectingFlightClaw = true;
    try {
      await disconnectFlightClaw();
      flightclawNotice = {
        kind: 'success',
        text: 'FlightClaw disconnected. Searches will use demo fares until reconnected.'
      };
    } finally {
      disconnectingFlightClaw = false;
    }
  }

  interface AirportEntry {
    code: string;
    name: string;
    city: string;
    cityCode: string;
    country: string;
  }

  interface AirportSearchGroup {
    code: string;
    city: string;
    country: string;
    isMetro: boolean;
    airports: AirportEntry[];
  }

  // Typeahead dropdown state for FROM and TO inputs (powered by GET /api/airports/search)
  let originGroups = $state<AirportSearchGroup[]>([]);
  let destGroups = $state<AirportSearchGroup[]>([]);
  let originDropdownOpen = $state(false);
  let destDropdownOpen = $state(false);
  let originDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  let destDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  let originAbort: AbortController | null = null;
  let destAbort: AbortController | null = null;

  async function fetchAirportSuggestions(field: 'origin' | 'destination', query: string) {
    const trimmed = query.trim();
    if (!trimmed) {
      if (field === 'origin') {
        originGroups = [];
        originDropdownOpen = false;
      } else {
        destGroups = [];
        destDropdownOpen = false;
      }
      return;
    }

    if (field === 'origin') {
      originAbort?.abort();
      originAbort = new AbortController();
    } else {
      destAbort?.abort();
      destAbort = new AbortController();
    }
    const signal = field === 'origin' ? originAbort!.signal : destAbort!.signal;

    try {
      const res = await fetch(`/api/airports/search?q=${encodeURIComponent(trimmed)}`, { signal });
      if (!res.ok) return;
      const data = await res.json();
      const groups: AirportSearchGroup[] = Array.isArray(data.groups) ? data.groups : [];
      if (field === 'origin') {
        originGroups = groups;
        originDropdownOpen = groups.length > 0;
      } else {
        destGroups = groups;
        destDropdownOpen = groups.length > 0;
      }
    } catch {
      // Ignore aborted or transient fetch errors during typing
    }
  }

  function handleAirportInput(field: 'origin' | 'destination', value: string) {
    if (field === 'origin') {
      if (originDebounceTimer) clearTimeout(originDebounceTimer);
      if (!value.trim()) {
        originGroups = [];
        originDropdownOpen = false;
        return;
      }
      originDebounceTimer = setTimeout(() => fetchAirportSuggestions('origin', value), 120);
    } else {
      if (destDebounceTimer) clearTimeout(destDebounceTimer);
      if (!value.trim()) {
        destGroups = [];
        destDropdownOpen = false;
        return;
      }
      destDebounceTimer = setTimeout(() => fetchAirportSuggestions('destination', value), 120);
    }
  }

  function selectAirportOption(field: 'origin' | 'destination', code: string) {
    if (field === 'origin') {
      origin = code.toUpperCase();
      originDropdownOpen = false;
      originGroups = [];
    } else {
      destination = code.toUpperCase();
      destDropdownOpen = false;
      destGroups = [];
    }
  }

  function offsetDateISO(daysFromToday: number): string {
    const d = new Date();
    d.setDate(d.getDate() + daysFromToday);
    return d.toISOString().slice(0, 10);
  }

  const todayISO = offsetDateISO(0);

  const CITY_TO_IATA: Record<string, string> = {
    'new york': 'NYC',
    'new york city': 'NYC',
    nyc: 'NYC',
    london: 'LON',
    lon: 'LON',
    'los angeles': 'LAX',
    'san francisco': 'SFO',
    chicago: 'CHI',
    chi: 'CHI',
    boston: 'BOS',
    miami: 'MIA',
    atlanta: 'ATL',
    seattle: 'SEA',
    tokyo: 'TYO',
    tyo: 'TYO',
    paris: 'PAR',
    par: 'PAR',
    rome: 'FCO',
    amsterdam: 'AMS',
    frankfurt: 'FRA',
    madrid: 'MAD',
    dubai: 'DXB',
    singapore: 'SIN',
    toronto: 'YYZ',
    vancouver: 'YVR',
    sydney: 'SYD',
    washington: 'WAS',
    'washington dc': 'WAS',
    was: 'WAS',
    dallas: 'DFW',
    houston: 'IAH',
    denver: 'DEN',
    'las vegas': 'LAS',
    phoenix: 'PHX'
  };

  function normalizeIATA(value: string): string {
    const trimmed = value.trim();
    if (!trimmed) return '';
    if (/^[A-Za-z]{3}$/.test(trimmed)) {
      return trimmed.toUpperCase();
    }
    const datalistMatch = trimmed.match(/^([A-Za-z]{3})\s*[—-]/);
    if (datalistMatch) {
      return datalistMatch[1].toUpperCase();
    }
    const lower = trimmed.toLowerCase();
    if (CITY_TO_IATA[lower]) {
      return CITY_TO_IATA[lower];
    }
    return trimmed;
  }

  function parseDurationMinutes(duration: string): number {
    const h = duration.match(/(\d+)\s*h/i);
    const m = duration.match(/(\d+)\s*m/i);
    return (h ? Number(h[1]) * 60 : 0) + (m ? Number(m[1]) : 0);
  }

  function getDisplayLegs(flight: FlightResult): FlightLeg[] {
    if (flight.legs && flight.legs.length > 0) {
      return flight.legs;
    }
    return [
      {
        airline: flight.airline,
        airlineCode: flight.airlineCode,
        flightNumber: flight.flightNumber,
        origin: flight.origin,
        originCity: flight.originCity,
        destination: flight.destination,
        destinationCity: flight.destinationCity,
        departureDate: flight.departureDate,
        departureTime: flight.departureTime,
        arrivalDate: flight.arrivalDate,
        arrivalTime: flight.arrivalTime,
        duration: flight.duration,
        stops: flight.stops,
        stopAirports: flight.stopAirports
      }
    ];
  }

  function totalDurationMinutes(flight: FlightResult): number {
    if (flight.legs && flight.legs.length > 0) {
      const total = flight.legs.reduce((sum, leg) => sum + parseDurationMinutes(leg.duration), 0);
      if (total > 0) return total;
    }
    return parseDurationMinutes(flight.duration);
  }

  function isOvernightFlight(depTime: string, arrTime: string): boolean {
    const depH = parseHour(depTime);
    const arrH = parseHour(arrTime);
    if (depH === null || arrH === null) return false;
    return arrH < depH;
  }

  function isOvernightLeg(leg: FlightLeg): boolean {
    if (leg.departureDate && leg.arrivalDate) {
      return leg.arrivalDate > leg.departureDate;
    }
    return isOvernightFlight(leg.departureTime, leg.arrivalTime);
  }

  function legDepartureDateLabel(flight: FlightResult, leg: FlightLeg, idx: number): string {
    if (leg.departureDate) return leg.departureDate;
    if (idx === 0) return flight.departureDate || departureDate || searchResponse?.queryIntent?.departureDate || '';
    if (idx === 1) return searchResponse?.queryIntent?.returnDate || returnDate || '';
    return '';
  }

  function legBadgeLabel(idx: number, totalLegs: number): string {
    if (totalLegs === 2) return idx === 0 ? 'Outbound' : 'Return';
    return `Leg ${idx + 1}`;
  }

  function addDaysISO(dateISO: string, days: number): string {
    const [y, m, d] = dateISO.split('-').map(Number);
    if (!y || !m || !d) return dateISO;
    const dt = new Date(Date.UTC(y, m - 1, d + days));
    return dt.toISOString().slice(0, 10);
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
    const names = new Set<string>();
    for (const f of list) {
      if (f.legs && f.legs.length > 0) {
        for (const leg of f.legs) {
          if (leg.airline) names.add(leg.airline);
        }
      } else if (f.airline) {
        names.add(f.airline);
      }
    }
    return Array.from(names).sort();
  });

  let priceBounds = $derived.by(() => {
    const list = (searchResponse?.results ?? []).filter((f) => f.price > 0);
    if (list.length === 0) return { min: 100, max: 2500 };
    const prices = list.map((f) => f.price);
    const min = Math.floor(Math.min(...prices) / 25) * 25;
    const max = Math.ceil(Math.max(...prices) / 25) * 25;
    return { min, max: Math.max(max, min + 50) };
  });

  let lowestPrice = $derived.by(() => {
    const list = (searchResponse?.results ?? []).filter((f) => f.price > 0);
    if (list.length === 0) return null;
    return Math.min(...list.map((f) => f.price));
  });

  function currencySymbol(code?: string): string {
    const c = (code || '').trim().toUpperCase();
    if (!c || c === 'USD') return '$';
    const symbols: Record<string, string> = {
      GBP: '£',
      EUR: '€',
      JPY: '¥',
      CAD: 'CA$',
      AUD: 'A$',
      NZD: 'NZ$',
      CHF: 'CHF ',
      SEK: 'kr ',
      NOK: 'kr ',
      DKK: 'kr ',
      INR: '₹',
      SGD: 'S$',
      HKD: 'HK$'
    };
    return symbols[c] || `${c} `;
  }

  let resultsCurrency = $derived.by(() => {
    const priced = (searchResponse?.results ?? []).find((f) => f.price > 0 && f.currency);
    return priced?.currency || 'USD';
  });

  let filteredResults = $derived.by(() => {
    const list = searchResponse?.results ?? [];
    return list.filter((flight) => {
      const legs = getDisplayLegs(flight);
      if (stopsFilter === 'nonstop' && !legs.every((leg) => leg.stops === 0)) return false;
      if (stopsFilter === '1stop' && !legs.every((leg) => leg.stops >= 0 && leg.stops <= 1)) return false;
      if (flight.price > 0 && flight.price > maxPriceFilter) return false;
      if (selectedAirlines.length > 0) {
        const legAirlines = legs.map((leg) => leg.airline || flight.airline);
        if (!legAirlines.some((a) => selectedAirlines.includes(a)) && !selectedAirlines.includes(flight.airline)) {
          return false;
        }
      }

      if (departureWindow !== 'any') {
        const hour = parseHour(legs[0]?.departureTime || flight.departureTime);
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
    if (flight.price <= 0) return [];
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
  function cancelFlightSearch() {
    if (originDebounceTimer) clearTimeout(originDebounceTimer);
    if (destDebounceTimer) clearTimeout(destDebounceTimer);
    originAbort?.abort();
    destAbort?.abort();
    originDropdownOpen = false;
    destDropdownOpen = false;

    searchAbortController?.abort();
  }

  async function handleLLMFlightSearch(promptOverride?: string) {
    if (!isFlightClawConnected) {
      if (promptOverride) {
        naturalLanguagePrompt = promptOverride;
        searchMode = 'ai';
      }
      return;
    }

    if (originDebounceTimer) clearTimeout(originDebounceTimer);
    if (destDebounceTimer) clearTimeout(destDebounceTimer);
    originAbort?.abort();
    destAbort?.abort();
    originDropdownOpen = false;
    destDropdownOpen = false;

    searchAbortController?.abort();
    const controller = new AbortController();
    searchAbortController = controller;

    loading = true;
    error = null;
    bookingSuccessMessage = null;
    searchResponse = null;
    searchStage = 'parsing';
    searchStageMessage =
      searchMode === 'ai' || promptOverride
        ? 'Understanding your trip request...'
        : 'Preparing live flight search...';
    searchIntentPreview = null;
    searchElapsedSecs = 0;
    explainPending = false;

    const elapsedTimer = setInterval(() => {
      searchElapsedSecs += 1;
    }, 1000);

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
      const userTz =
        typeof Intl !== 'undefined'
          ? Intl.DateTimeFormat().resolvedOptions().timeZone
          : undefined;

      const finalResp = await streamFlightSearch(
        {
          prompt: queryPrompt,
          timezone: userTz,
          origin: cleanOrigin,
          destination: cleanDest,
          departureDate,
          returnDate: tripType === 'roundtrip' ? returnDate : undefined,
          tripType,
          cabinClass,
          passengers,
          carryOnBags: 1,
          checkedBags: bags === '2checked' ? 2 : bags === '1checked' ? 1 : 0
        },
        {
          onIntent: (intent) => {
            searchIntentPreview = intent;
          },
          onStage: (st) => {
            if (st?.stage === 'fetching' || st?.stage === 'explaining') {
              searchStage = st.stage;
            }
            if (st?.message) {
              searchStageMessage = st.message;
            }
          },
          onResults: (partial) => {
            const resultsList: FlightResult[] = partial.results || [];
            const priced = resultsList.filter((r) => r.price > 0);
            if (priced.length > 0) {
              maxPriceFilter = Math.ceil(Math.max(...priced.map((r) => r.price)) / 25) * 25;
            }
            selectedAirlines = [];
            explainPending = true;
            searchResponse = {
              queryIntent: partial.queryIntent,
              results: resultsList,
              summary: 'Analyzing loyalty perks and fare trade-offs...',
              reasoning: '',
              suggestedFollowUps: [],
              source: partial.source,
              sourceNote: partial.sourceNote,
              partnerUrl: partial.partnerUrl
            };
            searchCollapsed = true;
          },
          onExplanation: (exp) => {
            explainPending = false;
            if (searchResponse) {
              searchResponse = {
                ...searchResponse,
                summary: exp.summary,
                reasoning: exp.reasoning,
                suggestedFollowUps: exp.suggestedFollowUps || []
              };
            }
          },
          onDone: () => {
            explainPending = false;
          }
        },
        controller.signal
      );

      if (finalResp) {
        searchResponse = finalResp;
      }
      if (searchResponse?.source === 'flightclaw') {
        setFlightClawStatus('connected');
      } else if (searchResponse?.source === 'flightclaw_auth_expired') {
        setFlightClawStatus('expired', searchResponse.sourceNote || 'FlightClaw session expired. Please reconnect.');
      } else if (searchResponse?.source === 'not_connected') {
        setFlightClawStatus('disconnected');
      }
      if (searchResponse?.queryIntent?.origin) {
        origin = searchResponse.queryIntent.origin;
      }
      if (searchResponse?.queryIntent?.destination) {
        destination = searchResponse.queryIntent.destination;
      }
      if (searchResponse?.results?.length) {
        const priced = searchResponse.results.filter((r) => r.price > 0);
        if (priced.length > 0) {
          maxPriceFilter = Math.ceil(Math.max(...priced.map((r) => r.price)) / 25) * 25;
        }
      }
      selectedAirlines = [];
      searchCollapsed = true;
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') {
        return;
      }
      console.error('Flight search failed:', err);
      reportClientError('client.flight_search_failed', err);
      error = err instanceof Error ? err.message : 'Flight search failed';
    } finally {
      clearInterval(elapsedTimer);
      if (searchAbortController === controller) {
        searchAbortController = null;
      }
      loading = false;
      explainPending = false;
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
        (a, b) => totalDurationMinutes(a) - totalDurationMinutes(b)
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
      const flightDate = flight.departureDate || departureDate || searchResponse?.queryIntent?.departureDate || offsetDateISO(14);
      const retDate = searchResponse?.queryIntent?.returnDate || returnDate || '';
      const displayLegs = getDisplayLegs(flight);
      const isMultiLeg = displayLegs.length > 1;
      const savedTripType = isMultiLeg ? (displayLegs.length === 2 ? 'roundtrip' : 'multicity') : 'oneway';

      const buildLegTimes = (leg: FlightLeg, idx: number) => {
        const depD = leg.departureDate || (idx === 0 ? flightDate : idx === 1 && retDate ? retDate : flightDate);
        const arrD = leg.arrivalDate || (isOvernightLeg(leg) ? addDaysISO(depD, 1) : depD);
        return {
          departureTime: leg.departureTime ? `${depD} ${leg.departureTime}` : depD,
          arrivalTime: leg.arrivalTime ? `${arrD} ${leg.arrivalTime}` : arrD
        };
      };

      const firstTimes = buildLegTimes(displayLegs[0], 0);
      const payload: Record<string, unknown> = {
        type: 'flight',
        tripType: savedTripType,
        confirmationCode: `${flight.airlineCode || 'FL'}-${Math.floor(10000 + Math.random() * 90000)}`,
        carrier: flight.airline,
        vehicleNumber: flight.flightNumber,
        origin: flight.origin,
        originName: flight.originCity,
        destination: flight.destination,
        destinationName: flight.destinationCity,
        departureTime: firstTimes.departureTime,
        arrivalTime: firstTimes.arrivalTime,
        seat: '14B',
        cabinClass: flight.cabinClass,
        passengerName: authState.user?.name || 'Traveler',
        price: flight.price,
        currency: flight.currency || 'USD',
        status: 'confirmed',
        notes: `Saved via Travel App: ${flight.llmRecommendationReason}`
      };

      if (isMultiLeg) {
        payload.segments = displayLegs.map((leg, idx) => {
          const times = buildLegTimes(leg, idx);
          return {
            segmentIndex: idx,
            carrier: leg.airline || flight.airline,
            vehicleNumber: leg.flightNumber || flight.flightNumber,
            origin: leg.origin,
            originName: leg.originCity || leg.origin,
            destination: leg.destination,
            destinationName: leg.destinationCity || leg.destination,
            departureTime: times.departureTime,
            arrivalTime: times.arrivalTime,
            seat: '14B',
            cabinClass: flight.cabinClass,
            bookingClass: ''
          };
        });
      }

      const res = await fetch('/api/bookings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify(payload)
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
      reportClientError('client.save_trip_failed', err);
      error = err instanceof Error ? err.message : 'Could not save flight to your trips.';
    }
  }

  function hasDirectBookingLink(flight: FlightResult): boolean {
    return Boolean(flight.bookingLink && flight.bookingLink !== flight.partnerUrl);
  }

  function openFlightClawCheckout(flight: FlightResult) {
    if (hasDirectBookingLink(flight)) {
      window.open(flight.bookingLink, '_blank', 'noopener,noreferrer');
      return;
    }

    const fullName = (authState.user?.name || '').trim();
    const nameParts = fullName ? fullName.split(/\s+/) : [];
    const defaultGiven = nameParts[0] || '';
    const defaultFamily = nameParts.length > 1 ? nameParts.slice(1).join(' ') : '';
    const defaultEmail = authState.user?.email || '';
    const count = Math.max(1, Number(passengers) || 1);

    checkoutPassengers = Array.from({ length: count }, (_, idx) => ({
      givenName: idx === 0 ? defaultGiven : '',
      familyName: idx === 0 ? defaultFamily : '',
      bornOn: '',
      gender: 'm',
      title: 'mr',
      nationality: '',
      email: idx === 0 ? defaultEmail : '',
      phoneNumber: ''
    }));
    checkoutSavedTravelers = '';
    checkoutMode = 'details';
    checkoutSubmitting = false;
    checkoutError = null;
    checkoutExpired = false;
    checkoutResult = null;
    checkoutFlight = flight;
  }

  function closeFlightClawCheckout() {
    checkoutFlight = null;
    checkoutError = null;
    checkoutResult = null;
    checkoutSubmitting = false;
  }

  async function submitFlightClawCheckout(e: Event) {
    e.preventDefault();
    if (!checkoutFlight || checkoutSubmitting) return;

    checkoutSubmitting = true;
    checkoutError = null;
    checkoutExpired = false;
    checkoutResult = null;

    try {
      const payload: Record<string, unknown> = {
        offerId: checkoutFlight.id
      };
      if (checkoutMode === 'saved') {
        const names = checkoutSavedTravelers
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean);
        if (names.length === 0) {
          checkoutError = 'Enter at least one saved FlightClaw traveler name.';
          return;
        }
        payload.savedTravelers = names;
      } else {
        payload.passengers = checkoutPassengers.map((p) => ({
          givenName: p.givenName.trim(),
          familyName: p.familyName.trim(),
          bornOn: p.bornOn.trim(),
          gender: p.gender,
          title: p.title,
          nationality: p.nationality.trim().toUpperCase(),
          email: p.email.trim(),
          phoneNumber: p.phoneNumber.trim()
        }));
      }

      const res = await fetch('/api/flightclaw/checkout', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify(payload)
      });
      const data = await res.json().catch(() => ({}));

      if (res.status === 401) {
        checkoutExpired = true;
        if (data.code === 'flightclaw_auth_expired') {
          setFlightClawStatus('expired', data.error || 'FlightClaw session expired.');
        } else {
          setFlightClawStatus('disconnected', null);
        }
        checkoutError = data.error || 'Reconnect FlightClaw to create a direct checkout.';
        return;
      }

      if (!res.ok || !data.checkoutUrl) {
        checkoutError = data.error || 'Could not create FlightClaw checkout link.';
        return;
      }

      checkoutResult = data;
      // Persist the direct checkout URL on the card so "View Deal" also points to it.
      if (searchResponse?.results) {
        const targetId = checkoutFlight.id;
        searchResponse = {
          ...searchResponse,
          results: searchResponse.results.map((r) =>
            r.id === targetId ? { ...r, bookingLink: data.checkoutUrl } : r
          )
        };
      }
      window.open(data.checkoutUrl, '_blank', 'noopener,noreferrer');
    } catch (err) {
      reportClientError('client.flightclaw_checkout_failed', err);
      checkoutError = err instanceof Error ? err.message : 'Checkout request failed.';
    } finally {
      checkoutSubmitting = false;
    }
  }

  // Do not auto-populate or auto-run flight search on mount; wait for user input.
</script>

<svelte:head>
  <title>Flights — Travel App</title>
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
        {@const collapsedDep = departureDate || searchResponse.queryIntent.departureDate}
        {@const collapsedRet = searchResponse.queryIntent.returnDate || (tripType !== 'oneway' ? returnDate : '')}
        {@const collapsedTrip = searchResponse.queryIntent.tripType || tripType}
        <div class="collapsed-search-bar">
          <div class="collapsed-summary tabular-nums">
            <strong>{searchResponse.queryIntent.origin} {collapsedTrip === 'roundtrip' ? '⇄' : '→'} {searchResponse.queryIntent.destination}</strong>
            <span>{collapsedDep}{collapsedRet ? ` – ${collapsedRet}` : ''}</span>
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

          <div class="toolbar-right">
            {#if authState.flightclawStatus === 'connected'}
              <div class="fc-status-pill connected" title="Connected to FlightClaw (5-minute session)">
                <span class="fc-dot" aria-hidden="true"></span>
                <span>FlightClaw Live</span>
                <button
                  type="button"
                  class="fc-disconnect-btn"
                  disabled={disconnectingFlightClaw}
                  onclick={handleDisconnectFlightClaw}
                >
                  {disconnectingFlightClaw ? '…' : 'Disconnect'}
                </button>
              </div>
            {:else if authState.flightclawStatus === 'expired'}
              <button
                type="button"
                class="fc-connect-btn expired"
                onclick={() => connectFlightClaw('/')}
                title={authState.flightclawReason || 'Your FlightClaw session expired — reconnect to resume live fares'}
              >
                Reconnect FlightClaw
              </button>
            {:else}
              <button
                type="button"
                class="fc-connect-btn"
                onclick={() => connectFlightClaw('/')}
                title="Connect your FlightClaw account via OAuth 2.1 for live airline fares"
              >
                Connect FlightClaw
              </button>
            {/if}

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
                ✨ AI Search
              </button>
            </div>
          </div>
        </div>

        {#if searchMode === 'structured'}
          <!-- Unified Horizontal Search Bar -->
          <div class="unified-search-bar" class:oneway-bar={tripType === 'oneway'}>
            <div class="input-segment origin-segment airport-autocomplete">
              <label for="flight-origin" class="card-label">
                {activeVertical === 'stays' ? 'CITY OR HOTEL' : activeVertical === 'cars' ? 'PICK-UP' : 'FROM'}
              </label>
              <input
                id="flight-origin"
                type="text"
                autocomplete="off"
                bind:value={origin}
                oninput={(e) => handleAirportInput('origin', (e.currentTarget as HTMLInputElement).value)}
                onfocus={() => { if (origin.trim()) fetchAirportSuggestions('origin', origin); }}
                onblur={() => { originDropdownOpen = false; origin = normalizeIATA(origin); }}
                placeholder={activeVertical === 'stays' ? 'London, UK' : 'City or IATA (e.g. NYC, JFK)'}
                maxlength="32"
                class="airport-input"
              />
              {#if originDropdownOpen && originGroups.length > 0}
                <div class="airport-dropdown" role="listbox" aria-label="Origin airport suggestions">
                  {#each originGroups as group (group.code)}
                    {#if group.isMetro}
                      <button
                        type="button"
                        role="option"
                        aria-selected={origin.toUpperCase() === group.code}
                        class="airport-option metro-option"
                        onmousedown={(e) => { e.preventDefault(); selectAirportOption('origin', group.code); }}
                      >
                        <span class="airport-icon-tile" aria-hidden="true">✈</span>
                        <span class="airport-option-text">
                          <span class="airport-option-title">
                            <strong>{group.city}, {group.country}</strong>
                            <span class="airport-option-code">{group.code}</span>
                          </span>
                          <span class="airport-option-sub">All airports ({group.airports.map((a) => a.code).join(', ')})</span>
                        </span>
                      </button>
                      {#each group.airports as ap (ap.code)}
                        <button
                          type="button"
                          role="option"
                          aria-selected={origin.toUpperCase() === ap.code}
                          class="airport-option child-option"
                          onmousedown={(e) => { e.preventDefault(); selectAirportOption('origin', ap.code); }}
                        >
                          <span class="child-branch" aria-hidden="true">↳</span>
                          <span class="airport-icon-tile" aria-hidden="true">✈</span>
                          <span class="airport-option-text">
                            <span class="airport-option-title">
                              <strong>{ap.name}</strong>
                              <span class="airport-option-code">{ap.code}</span>
                            </span>
                            <span class="airport-option-sub">{ap.city}, {ap.country}</span>
                          </span>
                        </button>
                      {/each}
                    {:else if group.airports[0]}
                      {@const ap = group.airports[0]}
                      <button
                        type="button"
                        role="option"
                        aria-selected={origin.toUpperCase() === ap.code}
                        class="airport-option"
                        onmousedown={(e) => { e.preventDefault(); selectAirportOption('origin', ap.code); }}
                      >
                        <span class="airport-icon-tile" aria-hidden="true">✈</span>
                        <span class="airport-option-text">
                          <span class="airport-option-title">
                            <strong>{ap.name}</strong>
                            <span class="airport-option-code">{ap.code}</span>
                          </span>
                          <span class="airport-option-sub">{ap.city}, {ap.country}</span>
                        </span>
                      </button>
                    {/if}
                  {/each}
                </div>
              {/if}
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

            <div class="input-segment dest-segment airport-autocomplete">
              <label for="flight-destination" class="card-label">
                {activeVertical === 'cars' ? 'DROP-OFF' : 'TO'}
              </label>
              <input
                id="flight-destination"
                type="text"
                autocomplete="off"
                bind:value={destination}
                oninput={(e) => handleAirportInput('destination', (e.currentTarget as HTMLInputElement).value)}
                onfocus={() => { if (destination.trim()) fetchAirportSuggestions('destination', destination); }}
                onblur={() => { destDropdownOpen = false; destination = normalizeIATA(destination); }}
                placeholder="City or IATA (e.g. Mumbai, LON)"
                maxlength="32"
                class="airport-input"
              />
              {#if destDropdownOpen && destGroups.length > 0}
                <div class="airport-dropdown" role="listbox" aria-label="Destination airport suggestions">
                  {#each destGroups as group (group.code)}
                    {#if group.isMetro}
                      <button
                        type="button"
                        role="option"
                        aria-selected={destination.toUpperCase() === group.code}
                        class="airport-option metro-option"
                        onmousedown={(e) => { e.preventDefault(); selectAirportOption('destination', group.code); }}
                      >
                        <span class="airport-icon-tile" aria-hidden="true">✈</span>
                        <span class="airport-option-text">
                          <span class="airport-option-title">
                            <strong>{group.city}, {group.country}</strong>
                            <span class="airport-option-code">{group.code}</span>
                          </span>
                          <span class="airport-option-sub">All airports ({group.airports.map((a) => a.code).join(', ')})</span>
                        </span>
                      </button>
                      {#each group.airports as ap (ap.code)}
                        <button
                          type="button"
                          role="option"
                          aria-selected={destination.toUpperCase() === ap.code}
                          class="airport-option child-option"
                          onmousedown={(e) => { e.preventDefault(); selectAirportOption('destination', ap.code); }}
                        >
                          <span class="child-branch" aria-hidden="true">↳</span>
                          <span class="airport-icon-tile" aria-hidden="true">✈</span>
                          <span class="airport-option-text">
                            <span class="airport-option-title">
                              <strong>{ap.name}</strong>
                              <span class="airport-option-code">{ap.code}</span>
                            </span>
                            <span class="airport-option-sub">{ap.city}, {ap.country}</span>
                          </span>
                        </button>
                      {/each}
                    {:else if group.airports[0]}
                      {@const ap = group.airports[0]}
                      <button
                        type="button"
                        role="option"
                        aria-selected={destination.toUpperCase() === ap.code}
                        class="airport-option"
                        onmousedown={(e) => { e.preventDefault(); selectAirportOption('destination', ap.code); }}
                      >
                        <span class="airport-icon-tile" aria-hidden="true">✈</span>
                        <span class="airport-option-text">
                          <span class="airport-option-title">
                            <strong>{ap.name}</strong>
                            <span class="airport-option-code">{ap.code}</span>
                          </span>
                          <span class="airport-option-sub">{ap.city}, {ap.country}</span>
                        </span>
                      </button>
                    {/if}
                  {/each}
                </div>
              {/if}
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

            {#if isFlightClawConnected}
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
            {:else}
              <button
                type="button"
                class="search-submit-btn connect-cta"
                onclick={() => connectFlightClaw('/')}
                title={authState.flightclawStatus === 'expired'
                  ? 'Your FlightClaw session expired — reconnect via OAuth to search live fares'
                  : 'Connect your FlightClaw account via OAuth to search live fares'}
              >
                {flightClawCtaLabel}
              </button>
            {/if}
          </div>
        {:else}
          <!-- Natural Language AI Search Mode -->
          <div class="ai-prompt-box ai-mode-active">
            <div class="ai-prompt-header">
              <label for="ai-flight-query" class="ai-prompt-title">
                <span aria-hidden="true">✨</span> AI Natural Language Flight Search
              </label>
            </div>
            <div class="ai-prompt-input-row">
              <input
                id="ai-flight-query"
                type="text"
                bind:value={naturalLanguagePrompt}
                placeholder="e.g. Find nonstop flights from JFK to London next month under $700..."
                class="ai-input"
                onkeydown={(e) => { if (e.key === 'Enter' && isFlightClawConnected) handleLLMFlightSearch(); }}
              />
              {#if isFlightClawConnected}
                <button
                  type="button"
                  class="search-submit-btn ai-mode-submit"
                  disabled={loading}
                  onclick={() => handleLLMFlightSearch()}
                >
                  {loading ? 'Searching…' : 'Ask AI'}
                </button>
              {:else}
                <button
                  type="button"
                  class="search-submit-btn ai-mode-submit connect-cta"
                  onclick={() => connectFlightClaw('/')}
                >
                  {flightClawCtaLabel}
                </button>
              {/if}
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

        {#if !isFlightClawConnected}
          <div class="flightclaw-gate-banner" role="status">
            <span class="flightclaw-gate-text">
              {#if authState.flightclawStatus === 'expired'}
                Your FlightClaw session expired. Reconnect via OAuth to search live fares across 300+ airlines, or jump straight to KAYAK.
              {:else}
                Connect FlightClaw via OAuth to search live fares across 300+ airlines, or jump straight to KAYAK.
              {/if}
            </span>
            <a
              href={kayakShortcutUrl}
              target="_blank"
              rel="noopener noreferrer"
              class="kayak-cta-btn flightclaw-gate-kayak"
            >
              Search on KAYAK ↗
            </a>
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
              {activeVertical === 'stays' ? 'Go to Bookings Hub →' : 'Open Route Finder →'}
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
      {#if flightclawNotice}
        <div
          class={flightclawNotice.kind === 'success' ? 'toast-success' : 'error-banner'}
          role={flightclawNotice.kind === 'success' ? 'status' : 'alert'}
          aria-live="polite"
        >
          <span>{flightclawNotice.kind === 'success' ? '✓' : '⚠️'} {flightclawNotice.text}</span>
          <button type="button" class="retry-btn" onclick={() => (flightclawNotice = null)}>
            Dismiss
          </button>
        </div>
      {/if}

      {#if bookingSuccessMessage}
        <div class="toast-success" role="status" aria-live="polite">
          <span>✓ {bookingSuccessMessage}</span>
          <a href="/bookings" class="view-bookings-link">View in Bookings →</a>
        </div>
      {/if}

      {#if error}
        <div class="error-banner" role="alert">
          <div class="error-banner-copy">
            <span aria-hidden="true">⚠️</span>
            <span>{error}</span>
          </div>
          <button type="button" class="retry-btn" onclick={() => handleLLMFlightSearch()}>
            Retry Search
          </button>
        </div>
      {/if}

      {#if loading && !searchResponse}
        <!-- Progressive Live Search Status Banner + Skeleton Grid -->
        <div class="search-progress-card" role="status" aria-live="polite" aria-busy="true">
          <div class="search-progress-top">
            <div class="search-progress-heading">
              <span class="progress-plane-badge" aria-hidden="true">✈</span>
              <div>
                <div class="progress-title-row">
                  <strong class="progress-route tabular-nums">
                    {#if searchIntentPreview}
                      {searchIntentPreview.origin} → {searchIntentPreview.destination}
                    {:else if origin && destination}
                      {origin} → {destination}
                    {:else}
                      Searching Live Flights
                    {/if}
                  </strong>
                  {#if searchIntentPreview?.departureDate}
                    <span class="progress-meta tabular-nums">
                      {searchIntentPreview.departureDate}{searchIntentPreview.returnDate ? ` – ${searchIntentPreview.returnDate}` : ''} · {searchIntentPreview.cabinClass}
                    </span>
                  {/if}
                </div>
                <p class="progress-stage-message">{searchStageMessage}</p>
              </div>
            </div>

            <div class="search-progress-actions">
              <span class="progress-elapsed tabular-nums">{searchElapsedSecs}s</span>
              <button type="button" class="progress-cancel-btn" onclick={cancelFlightSearch}>
                Cancel
              </button>
            </div>
          </div>

          <div class="progress-bar-track" aria-hidden="true">
            <div
              class="progress-bar-fill"
              class:stage-fetching={searchStage === 'fetching'}
              class:stage-explaining={searchStage === 'explaining'}
            ></div>
          </div>

          <div class="progress-steps">
            <span class="progress-step" class:done={Boolean(searchIntentPreview)} class:active={searchStage === 'parsing' && !searchIntentPreview}>
              1. Trip details
            </span>
            <span class="progress-step" class:active={searchStage === 'fetching'} class:done={searchStage === 'explaining'}>
              2. Live FlightClaw fares
            </span>
            <span class="progress-step" class:active={searchStage === 'explaining'}>
              3. Loyalty &amp; AI ranking
            </span>
          </div>

          {#if searchElapsedSecs >= 5}
            <p class="progress-patience-note">
              Querying live airline schedules via FlightClaw — this usually takes 10–25 seconds.
            </p>
          {/if}
        </div>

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
            {#if explainPending}
              <span class="badge-explaining">Analyzing perks…</span>
            {/if}
            {#if searchResponse.source === 'flightclaw'}
              <span class="badge-source live">Live via FlightClaw</span>
            {:else if searchResponse.source === 'route_directory'}
              <span class="badge-source demo">Operating Routes · No Live Prices</span>
            {:else if searchResponse.source === 'not_connected'}
              <span class="badge-source demo">Connect FlightClaw for Live Fares</span>
            {:else}
              <span class="badge-source demo">Live Fares Unavailable</span>
            {/if}
            <span class="route-badge">
              {searchResponse.queryIntent.origin}{#if (searchResponse.queryIntent.originAirports?.length ?? 0) > 1}{' '}({searchResponse.queryIntent.originAirports?.join(', ')}){/if}
              {searchResponse.queryIntent.tripType === 'roundtrip' ? ' ⇄ ' : ' ➔ '}
              {searchResponse.queryIntent.destination}{#if (searchResponse.queryIntent.destinationAirports?.length ?? 0) > 1}{' '}({searchResponse.queryIntent.destinationAirports?.join(', ')}){/if}
              ({searchResponse.queryIntent.cabinClass}{#if searchResponse.queryIntent.returnDate}{' · '}Round-trip{/if})
            </span>
          </div>
          {#if searchResponse.sourceNote}
            <div class="source-note-row">
              <p class="source-note">{searchResponse.sourceNote}</p>
              {#if searchResponse.source === 'route_directory'}
                <div class="source-note-actions">
                  {#if !authState.flightclawConnected}
                    <button type="button" class="fc-connect-btn" onclick={() => connectFlightClaw('/')}>
                      Connect FlightClaw
                    </button>
                  {/if}
                  {#if searchResponse.partnerUrl}
                    <a
                      href={searchResponse.partnerUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      class="fc-connect-btn"
                      style="text-decoration: none;"
                    >
                      Compare All on KAYAK ↗
                    </a>
                  {/if}
                </div>
              {/if}
            </div>
          {/if}
          <p class="summary-text">{searchResponse.summary}</p>
          {#if searchResponse.reasoning}
            <p class="reasoning-text">💡 <strong>Why this recommendation:</strong> {searchResponse.reasoning}</p>
          {:else if explainPending}
            <div class="skeleton-line w-75" aria-hidden="true"></div>
          {/if}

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

        <!-- Two-Column Results Layout (or Connect / Empty Card when 0 live results) -->
        {#if searchResponse.results.length === 0}
          <div class="empty-filter-state connect-empty-card">
            <div class="empty-icon" aria-hidden="true">✈️</div>
            <h3>
              {searchResponse.source === 'not_connected'
                ? `Connect FlightClaw to search live flights for ${searchResponse.queryIntent.origin} → ${searchResponse.queryIntent.destination}`
                : `No live flights found for ${searchResponse.queryIntent.origin} → ${searchResponse.queryIntent.destination}`}
            </h3>
            <p>
              {searchResponse.source === 'not_connected'
                ? 'We only display real, bookable itineraries. Connect your FlightClaw account via OAuth 2.1 to search 300+ airlines live, or jump straight to KAYAK.'
                : searchResponse.sourceNote || 'Try adjusting your dates or check live availability directly on KAYAK.'}
            </p>
            <div class="empty-actions-row">
              {#if !authState.flightclawConnected}
                <button
                  type="button"
                  class="reset-cta-btn"
                  onclick={() => connectFlightClaw('/')}
                >
                  Connect FlightClaw
                </button>
              {/if}
              {#if searchResponse.partnerUrl}
                <a
                  href={searchResponse.partnerUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  class="kayak-cta-btn"
                >
                  View Deal on KAYAK ↗
                </a>
              {/if}
            </div>
          </div>
        {:else}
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
                <span class="filter-value tabular-nums">{currencySymbol(resultsCurrency)}{maxPriceFilter}</span>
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
                <span>{currencySymbol(resultsCurrency)}{priceBounds.min}</span>
                <span>{currencySymbol(resultsCurrency)}{priceBounds.max}</span>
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
                <span class="track-icon" aria-hidden="true">🔔</span>
                <div>
                  <strong>Track Prices for {origin || searchResponse.queryIntent.origin} → {destination || searchResponse.queryIntent.destination}</strong>
                  <p>
                    {trackPricesEnabled
                      ? 'Price alerts active — we will watch fare drops for your dates.'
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
                <div class="empty-icon" aria-hidden="true">🧭</div>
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
                  {@const displayLegs = getDisplayLegs(flight)}
                  {@const isMultiLeg = displayLegs.length > 1}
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

                    <div class="itinerary-three-zone" class:has-multi-legs={isMultiLeg}>
                      <!-- Left & Center Zones: Outbound (and Return / Multi-city) Legs -->
                      <div class="legs-stack">
                        {#each displayLegs as leg, legIdx (legIdx)}
                          {@const legAirline = leg.airline || flight.airline}
                          {@const legCode = leg.airlineCode || flight.airlineCode}
                          {@const legFlightNum = leg.flightNumber || (legIdx === 0 ? flight.flightNumber : '')}
                          {@const legDate = legDepartureDateLabel(flight, leg, legIdx)}
                          <div class="leg-row">
                            <div class="zone-left">
                              <div class="carrier-logo-box" aria-hidden="true">
                                <span>{legCode || '✈'}</span>
                              </div>
                              <div class="carrier-meta">
                                {#if isMultiLeg}
                                  <span class="leg-direction-label">{legBadgeLabel(legIdx, displayLegs.length)}</span>
                                {/if}
                                <span class="carrier-title">{legAirline}</span>
                                <span class="flight-num tabular-nums">{legFlightNum ? `${legFlightNum} · ` : ''}{flight.cabinClass}</span>
                              </div>
                            </div>

                            <div class="zone-center">
                              <div class="schedule-endpoint">
                                {#if leg.departureTime}
                                  <span class="flight-time tabular-nums">{leg.departureTime}</span>
                                  <span class="airport-code">{leg.origin}</span>
                                {:else}
                                  <span class="flight-time tabular-nums">{leg.origin}</span>
                                  <span class="airport-code">{leg.originCity || leg.origin}</span>
                                {/if}
                                {#if legDate}
                                  <span class="flight-date-sub tabular-nums">{legDate}</span>
                                {/if}
                              </div>

                              <div class="route-line-block">
                                <span class="duration-text tabular-nums">{leg.duration}</span>
                                <div class="route-visual">
                                  <span class="dot"></span>
                                  <span class="line"></span>
                                  {#if leg.stops > 0}
                                    <span class="layover-dot" title="{leg.stops} stop: {leg.stopAirports?.join(', ')}"></span>
                                  {/if}
                                  <span class="dot"></span>
                                </div>
                                <span class="stops-text tabular-nums" class:nonstop={leg.stops === 0}>
                                  {leg.stops < 0
                                    ? 'Stops info on booking site'
                                    : leg.stops === 0
                                      ? 'Nonstop'
                                      : `${leg.stops} stop · ${leg.stopAirports?.join(', ') || 'Layover'}`}
                                </span>
                              </div>

                              <div class="schedule-endpoint align-end">
                                {#if leg.arrivalTime}
                                  <span class="flight-time tabular-nums">
                                    {leg.arrivalTime}
                                    {#if isOvernightLeg(leg)}
                                      <sup class="next-day-badge" title="Arrives next day">+1 day</sup>
                                    {/if}
                                  </span>
                                  <span class="airport-code">{leg.destination}</span>
                                {:else}
                                  <span class="flight-time tabular-nums">{leg.destination}</span>
                                  <span class="airport-code">{leg.destinationCity || leg.destination}</span>
                                {/if}
                              </div>
                            </div>
                          </div>
                        {/each}
                      </div>

                      <!-- Right Zone: Provider Summary, Tabular Price & Save / View Deal CTAs -->
                      <div class="zone-right">
                        {#if flight.price > 0}
                          <span class="provider-summary">
                            {flight.airline} · {displayLegs.length === 2 ? 'Round-trip' : displayLegs.length > 2 ? 'Multi-city' : 'Direct fare'}
                          </span>
                          <div class="price-display tabular-nums">
                            <span class="currency-symbol">{currencySymbol(flight.currency)}</span>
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
                            {#if searchResponse?.source === 'flightclaw' && flight.id && !/^fc-\d+$/.test(flight.id)}
                              <button
                                type="button"
                                class="flightclaw-checkout-btn"
                                onclick={() => openFlightClawCheckout(flight)}
                                title="Book this live fare directly via FlightClaw checkout"
                              >
                                {hasDirectBookingLink(flight) ? 'FlightClaw Checkout ↗' : 'Book Direct'}
                              </button>
                            {/if}
                            {#if flight.bookingLink || flight.partnerUrl}
                              <a
                                href={flight.bookingLink || flight.partnerUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                class="save-booking-btn"
                              >
                                {hasDirectBookingLink(flight) ? 'Open Checkout ↗' : 'View Deal ↗'}
                              </a>
                            {/if}
                          </div>
                        {:else}
                          <span class="provider-summary">
                            {flight.airline} · {displayLegs.length === 2 ? 'Round-trip route info' : 'Route info'}
                          </span>
                          <div class="price-unpriced">Live price on KAYAK</div>
                          <div class="actions-group">
                            <button
                              type="button"
                              class="view-deal-btn"
                              onclick={() => handleBookFlight(flight)}
                              title="Save route to your trips"
                            >
                              Save to trips
                            </button>
                            {#if flight.bookingLink || flight.partnerUrl}
                              <a
                                href={flight.bookingLink || flight.partnerUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                class="save-booking-btn"
                              >
                                Check Price on KAYAK ↗
                              </a>
                            {/if}
                          </div>
                        {/if}
                      </div>
                    </div>

                    {#if flight.llmRecommendationReason}
                      <div class="card-footer-ai">
                        <span class="sparkle-tiny">✨</span>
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
          <a href="/route-finder" class="deals-explore-link">Try Sample Route Finder →</a>
        </div>

        <div class="deals-grid">
          {#each popularDestinations as deal (deal.routeTitle)}
            <button
              type="button"
              class="deal-card"
              onclick={() => handleSelectDestinationDeal(deal)}
            >
              <div class="deal-media" style:background={deal.gradient}>
                <svg class="deal-skyline" viewBox="0 0 320 180" fill="none" aria-hidden="true">
                  <path d="M0 140 L36 140 L36 96 L58 96 L58 140 L76 140 L76 68 L98 68 L98 140 L122 140 L122 86 L146 86 L146 140 L172 140 L172 52 L196 52 L196 140 L220 140 L220 92 L248 92 L248 140 L272 140 L272 78 L296 78 L296 140 L320 140 L320 180 L0 180 Z" fill="rgba(255,255,255,0.12)" />
                  <circle cx="268" cy="42" r="16" fill="rgba(255,255,255,0.16)" />
                </svg>
                <div class="deal-overlay">
                  <span class="deal-overlay-badge">{deal.badge}</span>
                  <div class="deal-overlay-codes tabular-nums">{deal.originCode} → {deal.destCode}</div>
                </div>
              </div>
              <div class="deal-body">
                <div class="deal-title-row">
                  <span class="deal-route-title">{deal.routeTitle}</span>
                  <span class="deal-price tabular-nums">
                    <span class="deal-from">from</span> ${deal.startingPrice}
                  </span>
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

{#if checkoutFlight}
  <div
    class="fc-modal-backdrop"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) closeFlightClawCheckout();
    }}
  >
    <div
      class="fc-modal-card"
      role="dialog"
      aria-modal="true"
      aria-labelledby="fc-checkout-title"
    >
      <div class="fc-modal-header">
        <div>
          <h2 id="fc-checkout-title">Book Direct via FlightClaw</h2>
          <p class="fc-modal-subtitle tabular-nums">
            {checkoutFlight.airline} ({checkoutFlight.flightNumber}) · {checkoutFlight.origin} {(checkoutFlight.legs?.length ?? 0) === 2 ? '⇄' : '→'} {checkoutFlight.destination} · {currencySymbol(checkoutFlight.currency)}{checkoutFlight.price.toFixed(0)}
          </p>
        </div>
        <button type="button" class="fc-modal-close" aria-label="Close checkout dialog" onclick={closeFlightClawCheckout}>
          ✕
        </button>
      </div>

      {#if checkoutResult}
        <div class="fc-checkout-ready">
          <p class="fc-checkout-ready-title">FlightClaw checkout link is ready</p>
          {#if checkoutResult.totalAmount}
            <p class="fc-checkout-total tabular-nums">
              Total (including FlightClaw booking fee): <strong>{checkoutResult.totalAmount.toFixed(2)} {checkoutResult.totalCurrency || checkoutFlight.currency}</strong>
            </p>
          {/if}
          <div class="fc-modal-actions">
            <a
              href={checkoutResult.checkoutUrl}
              target="_blank"
              rel="noopener noreferrer"
              class="flightclaw-checkout-btn"
              style="text-decoration: none;"
            >
              Continue to FlightClaw Checkout ↗
            </a>
            <button type="button" class="save-booking-btn" onclick={closeFlightClawCheckout}>
              Done
            </button>
          </div>
        </div>
      {:else}
        <div class="fc-checkout-mode-tabs" role="tablist" aria-label="Traveler input method">
          <button
            type="button"
            role="tab"
            aria-selected={checkoutMode === 'details'}
            class="fc-mode-tab"
            class:active={checkoutMode === 'details'}
            onclick={() => (checkoutMode = 'details')}
          >
            Traveler Details
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={checkoutMode === 'saved'}
            class="fc-mode-tab"
            class:active={checkoutMode === 'saved'}
            onclick={() => (checkoutMode = 'saved')}
          >
            Saved FlightClaw Profile
          </button>
        </div>

        {#if checkoutError}
          <div class="fc-checkout-error" role="alert">
            <span>{checkoutError}</span>
            {#if checkoutExpired}
              <button type="button" class="fc-connect-btn expired" onclick={() => connectFlightClaw('/')}>
                Reconnect FlightClaw
              </button>
            {/if}
          </div>
        {/if}

        <form class="fc-checkout-form" onsubmit={submitFlightClawCheckout}>
          {#if checkoutMode === 'saved'}
            <label class="fc-field">
              <span>Saved FlightClaw traveler name(s)</span>
              <input
                type="text"
                placeholder="e.g. jack, jane"
                bind:value={checkoutSavedTravelers}
                required
              />
              <small class="fc-field-hint">Comma-separated traveler nicknames saved in your FlightClaw account.</small>
            </label>
          {:else}
            {#each checkoutPassengers as pax, idx}
              <div class="fc-passenger-block">
                {#if checkoutPassengers.length > 1}
                  <div class="fc-passenger-heading">Traveler {idx + 1}</div>
                {/if}
                <div class="fc-field-grid">
                  <label class="fc-field">
                    <span>First name</span>
                    <input type="text" required bind:value={pax.givenName} placeholder="Jack" />
                  </label>
                  <label class="fc-field">
                    <span>Last name</span>
                    <input type="text" required bind:value={pax.familyName} placeholder="Smith" />
                  </label>
                  <label class="fc-field">
                    <span>Date of birth</span>
                    <input type="date" required bind:value={pax.bornOn} />
                  </label>
                  <label class="fc-field">
                    <span>Gender</span>
                    <select bind:value={pax.gender}>
                      <option value="m">Male</option>
                      <option value="f">Female</option>
                    </select>
                  </label>
                  <label class="fc-field">
                    <span>Title</span>
                    <select bind:value={pax.title}>
                      <option value="mr">Mr</option>
                      <option value="ms">Ms</option>
                      <option value="mrs">Mrs</option>
                      <option value="miss">Miss</option>
                      <option value="dr">Dr</option>
                    </select>
                  </label>
                  <label class="fc-field">
                    <span>Nationality</span>
                    <select required bind:value={pax.nationality}>
                      <option value="" disabled>Select country…</option>
                      <optgroup label="Popular">
                        {#each COMMON_COUNTRIES as c}
                          <option value={c.code}>{c.name} ({c.code})</option>
                        {/each}
                      </optgroup>
                      <optgroup label="All other countries">
                        {#each OTHER_COUNTRIES as c}
                          <option value={c.code}>{c.name} ({c.code})</option>
                        {/each}
                      </optgroup>
                    </select>
                  </label>
                  <label class="fc-field">
                    <span>Phone (E.164)</span>
                    <input type="tel" required bind:value={pax.phoneNumber} placeholder="+15551234567" />
                  </label>
                  <label class="fc-field">
                    <span>Email</span>
                    <input type="email" required bind:value={pax.email} placeholder="jack@example.com" />
                  </label>
                </div>
              </div>
            {/each}
          {/if}

          <div class="fc-modal-actions">
            <button type="submit" class="flightclaw-checkout-btn" disabled={checkoutSubmitting}>
              {checkoutSubmitting ? 'Creating Checkout…' : 'Create Checkout Link ↗'}
            </button>
            {#if checkoutFlight.partnerUrl}
              <a
                href={checkoutFlight.partnerUrl}
                target="_blank"
                rel="noopener noreferrer"
                class="save-booking-btn"
              >
                Or Book on KAYAK ↗
              </a>
            {/if}
          </div>
        </form>
      {/if}
    </div>
  </div>
{/if}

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
    margin-bottom: 1.5rem;
  }

  /* Vertical Category Switcher */
  .vertical-tabs {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    margin-bottom: 0.9rem;
    padding: 0.25rem;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: 999px;
    flex-wrap: wrap;
  }

  .vertical-tab {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    padding: 0.5rem 1rem;
    border: none;
    border-radius: 999px;
    background: transparent;
    color: var(--text-muted);
    font-size: 0.9rem;
    font-weight: 600;
    cursor: pointer;
    transition: color 0.15s ease, background-color 0.15s ease, box-shadow 0.15s ease;
  }

  .vertical-tab:hover {
    color: var(--text);
  }

  .vertical-tab.active {
    background-color: var(--surface);
    color: var(--brand-primary);
    box-shadow: var(--shadow-sm);
  }

  .vertical-tab.active::after {
    content: '';
    position: absolute;
    left: 22%;
    right: 22%;
    bottom: 2px;
    height: 2px;
    border-radius: 2px;
    background-color: var(--brand-primary);
  }

  .vertical-icon {
    width: 1rem;
    height: 1rem;
    flex-shrink: 0;
  }

  .search-box {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: 1.25rem 1.35rem 1.35rem;
    box-shadow: var(--shadow-md);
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
    background-color: var(--surface-alt);
    color: var(--text);
    border: 1px solid var(--border);
    padding: 0.35rem 0.75rem;
    border-radius: 999px;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
    transition: border-color 0.15s ease, background-color 0.15s ease;
  }

  .select-pill:hover,
  .select-pill:focus {
    border-color: var(--border-focus);
    outline: none;
  }

  /* Unified Horizontal Search Bar */
  .unified-search-bar {
    display: grid;
    grid-template-columns: minmax(0, 1.15fr) 0px minmax(0, 1.15fr) minmax(0, 0.95fr) minmax(0, 0.95fr) auto;
    align-items: stretch;
    background-color: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-sm);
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
    font-size: 0.8rem;
    font-weight: 700;
    color: var(--text-muted);
    letter-spacing: 0.04em;
    text-transform: uppercase;
  }

  .toolbar-right {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    flex-wrap: wrap;
  }

  .fc-connect-btn {
    border: 1px solid var(--border);
    background-color: var(--surface-alt);
    color: var(--text-main);
    font-size: 0.8rem;
    font-weight: 600;
    padding: 0.35rem 0.75rem;
    border-radius: 999px;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .fc-connect-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .fc-status-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.25rem 0.65rem;
    border-radius: 999px;
    font-size: 0.78rem;
    font-weight: 600;
    background-color: rgba(16, 185, 129, 0.12);
    color: #059669;
    border: 1px solid rgba(16, 185, 129, 0.3);
  }

  .fc-connect-btn.expired {
    border-color: rgba(245, 158, 11, 0.5);
    background-color: rgba(245, 158, 11, 0.12);
    color: #b45309;
  }

  .fc-connect-btn.expired:hover {
    border-color: #d97706;
    color: #92400e;
  }

  .fc-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background-color: #10b981;
  }

  .fc-disconnect-btn {
    border: none;
    background: transparent;
    color: inherit;
    font-size: 0.74rem;
    font-weight: 600;
    text-decoration: underline;
    cursor: pointer;
    padding: 0 0.15rem;
    opacity: 0.85;
  }

  .fc-disconnect-btn:hover {
    opacity: 1;
  }

  .mode-toggle {
    display: inline-flex;
    padding: 0.2rem;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: 999px;
    gap: 0.2rem;
  }

  .mode-btn {
    border: none;
    background: transparent;
    color: var(--text-muted);
    font-size: 0.82rem;
    font-weight: 600;
    padding: 0.3rem 0.75rem;
    border-radius: 999px;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .mode-btn.active {
    background-color: var(--surface);
    color: var(--brand-primary);
    box-shadow: var(--shadow-sm);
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
    background-color: var(--surface);
    border: 1px solid var(--border-strong);
    color: var(--text);
    width: 34px;
    height: 34px;
    border-radius: 50%;
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    font-size: 1rem;
    box-shadow: var(--shadow-sm);
    transition: all 0.15s ease;
    flex-shrink: 0;
  }

  .swap-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
    transform: rotate(180deg);
  }

  .search-submit-btn {
    background-color: var(--brand-cta);
    color: var(--brand-cta-contrast);
    border: none;
    padding: 0 1.75rem;
    border-top-right-radius: calc(var(--radius-md) - 1px);
    border-bottom-right-radius: calc(var(--radius-md) - 1px);
    font-size: 1rem;
    font-weight: 700;
    cursor: pointer;
    transition: background-color 0.15s ease;
    white-space: nowrap;
  }

  .search-submit-btn:hover:not(:disabled) {
    background-color: var(--brand-cta-hover);
  }

  .search-submit-btn:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }

  .flightclaw-gate-banner {
    margin-top: 0.85rem;
    padding: 0.65rem 0.9rem;
    border-radius: var(--radius-sm);
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    font-size: 0.84rem;
    color: var(--text-muted);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .flightclaw-gate-text {
    line-height: 1.4;
  }

  .flightclaw-gate-kayak {
    padding: 0.42rem 0.9rem;
    font-size: 0.82rem;
    white-space: nowrap;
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

  .retry-btn:hover {
    background-color: var(--color-price-rise);
    color: var(--brand-primary-contrast);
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
    color: var(--brand-primary-contrast);
    font-size: 0.75rem;
    font-weight: 800;
    padding: 2px 8px;
    border-radius: 4px;
    letter-spacing: 0.5px;
  }

  .badge-source {
    font-size: 0.72rem;
    font-weight: 700;
    padding: 2px 8px;
    border-radius: 999px;
    letter-spacing: 0.02em;
  }

  .badge-source.live {
    background-color: rgba(16, 185, 129, 0.14);
    color: #059669;
    border: 1px solid rgba(16, 185, 129, 0.35);
  }

  .badge-source.demo {
    background-color: var(--surface-alt);
    color: var(--text-muted);
    border: 1px solid var(--border);
  }

  .source-note-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .source-note-actions {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .source-note {
    font-size: 0.8rem;
    color: var(--text-muted);
    margin: 0;
  }

  .price-unpriced {
    font-size: 0.85rem;
    font-weight: 700;
    color: var(--text-muted);
    margin: 0.2rem 0 0.35rem;
  }

  .airport-autocomplete {
    position: relative;
  }

  .airport-dropdown {
    position: absolute;
    top: calc(100% + 6px);
    left: 0;
    min-width: 340px;
    max-width: min(440px, 90vw);
    max-height: 360px;
    overflow-y: auto;
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-lg, 0 12px 32px rgba(15, 23, 42, 0.16));
    padding: 0.4rem;
    z-index: 60;
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
  }

  .airport-option {
    width: 100%;
    border: none;
    background: transparent;
    color: var(--text-main);
    display: flex;
    align-items: center;
    gap: 0.65rem;
    padding: 0.55rem 0.65rem;
    border-radius: 8px;
    cursor: pointer;
    text-align: left;
    transition: background-color 0.12s ease;
  }

  .airport-option:hover {
    background-color: var(--surface-alt);
  }

  .airport-option.child-option {
    padding-left: 1.35rem;
  }

  .child-branch {
    color: var(--text-muted);
    font-size: 0.9rem;
    flex-shrink: 0;
  }

  .airport-icon-tile {
    width: 34px;
    height: 34px;
    border-radius: 8px;
    background-color: var(--surface-alt);
    color: var(--text-muted);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 0.95rem;
    flex-shrink: 0;
  }

  .airport-option-text {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 0.1rem;
  }

  .airport-option-title {
    display: flex;
    align-items: baseline;
    gap: 0.45rem;
    font-size: 0.9rem;
    line-height: 1.25;
  }

  .airport-option-title strong {
    font-weight: 700;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .airport-option-code {
    font-size: 0.8rem;
    font-weight: 600;
    color: var(--text-muted);
    flex-shrink: 0;
  }

  .airport-option-sub {
    font-size: 0.78rem;
    color: var(--text-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .connect-empty-card {
    margin-top: 1rem;
  }

  .empty-actions-row {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.75rem;
    flex-wrap: wrap;
    margin-top: 0.75rem;
  }

  .kayak-cta-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 0.65rem 1.25rem;
    border-radius: var(--radius-md);
    border: 1px solid var(--border);
    background-color: var(--surface);
    color: var(--text-main);
    font-weight: 700;
    font-size: 0.9rem;
    text-decoration: none;
    transition: all 0.15s ease;
  }

  .kayak-cta-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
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
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: 1.15rem;
    box-shadow: var(--shadow-sm);
    display: flex;
    flex-direction: column;
    gap: 1.1rem;
  }

  .filter-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding-bottom: 0.65rem;
    border-bottom: 1px solid var(--border);
  }

  .filter-header h2 {
    font-size: 1rem;
    font-weight: 700;
  }

  .reset-filters-btn {
    background: transparent;
    border: none;
    color: var(--brand-primary);
    font-size: 0.8rem;
    font-weight: 700;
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
    font-size: 0.78rem;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--text-muted);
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
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text-muted);
    padding: 0.35rem 0.5rem;
    border-radius: var(--radius-sm);
    font-size: 0.75rem;
    font-weight: 600;
    cursor: pointer;
    text-align: center;
    transition: all 0.15s ease;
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
    width: 42px;
    height: 24px;
    border-radius: 999px;
    background-color: var(--border-strong);
    padding: 3px;
    display: inline-flex;
    align-items: center;
    transition: background-color 0.15s ease;
  }

  .toggle-thumb {
    width: 18px;
    height: 18px;
    border-radius: 50%;
    background-color: #ffffff;
    box-shadow: var(--shadow-sm);
    transition: transform 0.15s ease;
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
    padding: 0.65rem 1.15rem;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    justify-content: center;
    text-align: left;
    gap: 0.15rem;
    cursor: pointer;
    border-right: 1px solid var(--border);
    transition: background-color 0.15s ease;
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
    margin-top: 0.35rem;
    background-color: var(--brand-primary);
    color: var(--brand-primary-contrast);
    border: none;
    padding: 0.55rem 1.15rem;
    border-radius: var(--radius-sm);
    font-size: 0.85rem;
    font-weight: 700;
    cursor: pointer;
    transition: background-color 0.15s ease;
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
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: 1.15rem 1.35rem;
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    box-shadow: var(--shadow-sm);
    transition: border-color 0.15s ease, box-shadow 0.15s ease;
  }

  .flight-card:hover {
    border-color: var(--border-focus);
    box-shadow: var(--shadow-md);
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
    grid-template-columns: minmax(0, 3.1fr) minmax(175px, 1fr);
    align-items: center;
    gap: 1.25rem;
  }

  .legs-stack {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    min-width: 0;
  }

  .leg-row {
    display: grid;
    grid-template-columns: minmax(150px, 1.1fr) minmax(240px, 2fr);
    align-items: center;
    gap: 1.25rem;
  }

  .has-multi-legs .leg-row + .leg-row {
    padding-top: 0.9rem;
    border-top: 1px dashed var(--border);
  }

  .leg-direction-label {
    display: inline-block;
    align-self: flex-start;
    font-size: 0.68rem;
    font-weight: 800;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--brand-primary);
    background-color: var(--brand-primary-soft);
    padding: 0.08rem 0.45rem;
    border-radius: 999px;
    margin-bottom: 0.18rem;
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
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 0.45rem;
    margin-top: 0.2rem;
  }

  .flightclaw-checkout-btn {
    background-color: var(--brand-primary);
    color: var(--brand-primary-contrast);
    border: none;
    padding: 0.5rem 0.85rem;
    border-radius: var(--radius-sm);
    font-weight: 700;
    font-size: 0.82rem;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition: opacity 0.15s ease;
    white-space: nowrap;
  }

  .flightclaw-checkout-btn:hover:not(:disabled) {
    opacity: 0.92;
  }

  .flightclaw-checkout-btn:disabled {
    opacity: 0.6;
    cursor: wait;
  }

  .fc-modal-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(15, 23, 42, 0.55);
    backdrop-filter: blur(4px);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 1rem;
    z-index: 100;
  }

  .fc-modal-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md, 14px);
    width: 100%;
    max-width: 540px;
    max-height: 90vh;
    overflow-y: auto;
    padding: 1.25rem 1.35rem;
    box-shadow: 0 20px 50px rgba(0, 0, 0, 0.25);
  }

  .fc-modal-header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 1rem;
    margin-bottom: 1rem;
  }

  .fc-modal-header h2 {
    margin: 0;
    font-size: 1.15rem;
  }

  .fc-modal-subtitle {
    margin: 0.25rem 0 0;
    font-size: 0.85rem;
    color: var(--text-muted);
  }

  .fc-modal-close {
    background: transparent;
    border: 1px solid var(--border);
    color: var(--text-muted);
    border-radius: 8px;
    width: 30px;
    height: 30px;
    cursor: pointer;
    flex-shrink: 0;
  }

  .fc-checkout-mode-tabs {
    display: flex;
    gap: 0.4rem;
    margin-bottom: 0.9rem;
    background: var(--surface-alt);
    padding: 0.25rem;
    border-radius: 10px;
  }

  .fc-mode-tab {
    flex: 1;
    border: none;
    background: transparent;
    color: var(--text-muted);
    padding: 0.45rem 0.65rem;
    border-radius: 8px;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
  }

  .fc-mode-tab.active {
    background: var(--surface);
    color: var(--text);
    box-shadow: 0 1px 3px rgba(0, 0, 0, 0.1);
  }

  .fc-checkout-error {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    background: rgba(239, 68, 68, 0.1);
    border: 1px solid rgba(239, 68, 68, 0.35);
    color: var(--text);
    padding: 0.7rem 0.85rem;
    border-radius: 8px;
    font-size: 0.84rem;
    margin-bottom: 0.85rem;
  }

  .fc-checkout-form {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
  }

  .fc-passenger-block {
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
    padding: 0.75rem;
    border: 1px solid var(--border);
    border-radius: 10px;
    background: var(--surface-alt);
  }

  .fc-passenger-heading {
    font-size: 0.8rem;
    font-weight: 700;
    color: var(--text-muted);
  }

  .fc-field-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.65rem;
  }

  .fc-field {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.8rem;
    font-weight: 600;
    color: var(--text);
  }

  .fc-field input,
  .fc-field select {
    width: 100%;
    min-width: 0;
    padding: 0.48rem 0.6rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    color: var(--text);
    font-size: 0.86rem;
  }

  .fc-field-hint {
    color: var(--text-muted);
    font-weight: 400;
    font-size: 0.76rem;
  }

  .fc-modal-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.6rem;
    margin-top: 0.35rem;
  }

  .fc-checkout-ready {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    padding: 0.85rem;
    border: 1px solid var(--border);
    border-radius: 10px;
    background: var(--surface-alt);
  }

  .fc-checkout-ready-title {
    margin: 0;
    font-weight: 700;
  }

  .fc-checkout-total {
    margin: 0;
    font-size: 0.9rem;
    color: var(--text-muted);
  }

  .view-deal-btn {
    background-color: var(--brand-cta);
    color: var(--brand-cta-contrast);
    border: none;
    padding: 0.5rem 0.95rem;
    border-radius: var(--radius-sm);
    font-weight: 700;
    font-size: 0.85rem;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition: background-color 0.15s ease;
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

  .sparkle-tiny {
    color: var(--brand-primary);
  }

  /* Skeleton Loading State */
  @keyframes shimmer {
    0% { background-position: 200% 0; }
    100% { background-position: -200% 0; }
  }

  .skeleton-line,
  .skeleton-logo,
  .skeleton-btn {
    background: linear-gradient(90deg, var(--surface-alt) 25%, var(--border) 50%, var(--surface-alt) 75%);
    background-size: 200% 100%;
    animation: shimmer 1.4s infinite linear;
    border-radius: 6px;
  }

  /* Progressive Search Loading Banner */
  @keyframes planePulse {
    0%, 100% { transform: translateX(0); opacity: 0.9; }
    50% { transform: translateX(3px); opacity: 1; }
  }

  @keyframes progressSlide {
    0% { background-position: 200% 0; }
    100% { background-position: -200% 0; }
  }

  .search-progress-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: 1rem 1.25rem;
    margin-bottom: 1.1rem;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    box-shadow: var(--shadow-sm);
  }

  .search-progress-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    flex-wrap: wrap;
  }

  .search-progress-heading {
    display: flex;
    align-items: center;
    gap: 0.85rem;
  }

  .progress-plane-badge {
    width: 38px;
    height: 38px;
    border-radius: 10px;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--brand-primary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 1.05rem;
    flex-shrink: 0;
    animation: planePulse 1.6s ease-in-out infinite;
  }

  .progress-title-row {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 0.55rem;
  }

  .progress-route {
    font-size: 1rem;
    color: var(--text);
  }

  .progress-meta {
    font-size: 0.82rem;
    color: var(--text-muted);
  }

  .progress-stage-message {
    margin: 0.15rem 0 0;
    font-size: 0.86rem;
    color: var(--text-muted);
  }

  .search-progress-actions {
    display: flex;
    align-items: center;
    gap: 0.6rem;
  }

  .progress-elapsed {
    font-size: 0.8rem;
    font-weight: 700;
    color: var(--text-muted);
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    padding: 0.25rem 0.55rem;
    border-radius: 999px;
  }

  .progress-cancel-btn {
    background: transparent;
    border: 1px solid var(--border);
    color: var(--text-muted);
    padding: 0.3rem 0.7rem;
    border-radius: var(--radius-sm);
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
  }

  .progress-cancel-btn:hover {
    border-color: var(--brand-primary);
    color: var(--text);
  }

  .progress-bar-track {
    width: 100%;
    height: 6px;
    border-radius: 999px;
    background-color: var(--surface-alt);
    overflow: hidden;
  }

  .progress-bar-fill {
    height: 100%;
    width: 28%;
    border-radius: 999px;
    background: linear-gradient(90deg, var(--brand-primary), var(--brand-cta), var(--brand-primary));
    background-size: 200% 100%;
    animation: progressSlide 1.8s linear infinite;
    transition: width 0.35s ease;
  }

  .progress-bar-fill.stage-fetching {
    width: 68%;
  }

  .progress-bar-fill.stage-explaining {
    width: 90%;
  }

  .progress-steps {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
  }

  .progress-step {
    font-size: 0.76rem;
    font-weight: 600;
    color: var(--text-muted);
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    padding: 0.2rem 0.6rem;
    border-radius: 999px;
  }

  .progress-step.active {
    color: var(--brand-primary);
    border-color: var(--brand-primary);
  }

  .progress-step.done {
    color: var(--color-nonstop, #15803d);
    border-color: var(--color-nonstop-bg, rgba(22, 163, 74, 0.25));
    background-color: var(--color-nonstop-bg, rgba(22, 163, 74, 0.1));
  }

  .progress-patience-note {
    margin: 0;
    font-size: 0.8rem;
    color: var(--text-muted);
  }

  .badge-explaining {
    font-size: 0.72rem;
    font-weight: 600;
    color: var(--brand-primary);
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    padding: 0.15rem 0.55rem;
    border-radius: 999px;
  }

  @media (prefers-reduced-motion: reduce) {
    .progress-plane-badge,
    .progress-bar-fill {
      animation: none;
    }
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
    .leg-row,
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

  /* Popular Route Deals (16:9 Grid) */
  .deals-section {
    margin-top: 1.5rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }

  .deals-header {
    display: flex;
    justify-content: space-between;
    align-items: flex-end;
    gap: 1rem;
    flex-wrap: wrap;
  }

  .deals-header h2 {
    font-size: 1.35rem;
    font-weight: 800;
    letter-spacing: -0.02em;
  }

  .deals-subtitle {
    font-size: 0.9rem;
    color: var(--text-muted);
    margin-top: 0.2rem;
  }

  .deals-explore-link {
    font-size: 0.85rem;
    font-weight: 700;
    color: var(--brand-primary);
  }

  .deals-explore-link:hover {
    text-decoration: underline;
  }

  .deals-grid {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 1rem;
  }

  .deal-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    overflow: hidden;
    text-align: left;
    cursor: pointer;
    box-shadow: var(--shadow-sm);
    transition: transform 0.15s ease, border-color 0.15s ease, box-shadow 0.15s ease;
    display: flex;
    flex-direction: column;
    padding: 0;
  }

  .deal-card:hover {
    transform: translateY(-2px);
    border-color: var(--border-focus);
    box-shadow: var(--shadow-md);
  }

  .deal-media {
    position: relative;
    width: 100%;
    aspect-ratio: 16 / 9;
    overflow: hidden;
  }

  .deal-skyline {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
  }

  .deal-overlay {
    position: absolute;
    inset: 0;
    background: linear-gradient(180deg, rgba(15, 23, 42, 0.08) 0%, rgba(15, 23, 42, 0.82) 100%);
    padding: 0.75rem;
    display: flex;
    flex-direction: column;
    justify-content: space-between;
  }

  .deal-overlay-badge {
    align-self: flex-start;
    background-color: rgba(15, 23, 42, 0.72);
    color: #F8FAFC;
    border: 1px solid rgba(255, 255, 255, 0.2);
    font-size: 0.7rem;
    font-weight: 700;
    padding: 0.15rem 0.55rem;
    border-radius: 999px;
    backdrop-filter: blur(4px);
  }

  .deal-overlay-codes {
    color: #FFFFFF;
    font-family: var(--font-display);
    font-size: 1.05rem;
    font-weight: 800;
    letter-spacing: 0.02em;
  }

  .deal-body {
    padding: 0.85rem 1rem 1rem;
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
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

  .deal-price {
    font-size: 1rem;
    font-weight: 800;
    color: var(--brand-primary);
    white-space: nowrap;
  }

  .deal-from {
    font-size: 0.72rem;
    font-weight: 600;
    color: var(--text-muted);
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

    .fc-field-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
