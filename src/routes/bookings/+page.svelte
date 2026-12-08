<script lang="ts">
  import { onMount } from 'svelte';
  import type { Booking, BookingType } from '$lib/types';
  import {
    authState,
    initAuth,
    startOAuthLogin,
    demoLogin,
    clearSessionUser,
  } from '$lib/auth.svelte';

  // State
  let bookings = $state<Booking[]>([]);
  let loading = $state(true);
  let error = $state<string | null>(null);
  let toastMessage = $state<string | null>(null);

  // Filters
  let activeTypeFilter = $state<string>('all');
  let activeStatusFilter = $state<string>('all');
  let searchQuery = $state<string>('');

  // Modal State for New / Edit Reservation
  let showModal = $state(false);
  let modalMode = $state<'create' | 'edit'>('create');
  let editingId = $state<string | null>(null);

  // Form State
  let formType = $state<BookingType>('flight');
  let formConfirmation = $state('');
  let formCarrier = $state('');
  let formVehicleNumber = $state('');
  let formOrigin = $state('');
  let formOriginName = $state('');
  let formDestination = $state('');
  let formDestinationName = $state('');
  let formDepartureTime = $state('');
  let formArrivalTime = $state('');
  let formSeat = $state('');
  let formCabinClass = $state('Economy');
  let formPassengerName = $state('Alex Rivers');
  let formPrice = $state(150);
  let formStatus = $state<'confirmed' | 'upcoming' | 'completed' | 'cancelled'>('upcoming');
  let formNotes = $state('');

  // ----------------------------------------------------------------------
  // FUNCTION STUBS & TODOs
  // ----------------------------------------------------------------------

  /**
   * FUNCTION STUB: Load all bookings with active filters.
   *
   * TODO(bookings-load):
   *  1. Call GET /api/bookings?type=...&status=...&search=...
   *  2. Support client-side and server-side pagination for large trip archives.
   *  3. Handle real-time WebSocket updates for delay and gate change alerts.
   */
  async function loadBookings() {
    if (!authState.user) {
      bookings = [];
      loading = false;
      return;
    }
    loading = true;
    error = null;
    try {
      const params = new URLSearchParams();
      if (activeTypeFilter !== 'all') params.set('type', activeTypeFilter);
      if (activeStatusFilter !== 'all') params.set('status', activeStatusFilter);
      if (searchQuery.trim()) params.set('search', searchQuery.trim());

      const res = await fetch(`/api/bookings?${params.toString()}`, { credentials: 'same-origin' });
      if (res.status === 401) {
        clearSessionUser();
        bookings = [];
        return;
      }
      if (!res.ok) {
        throw new Error(`Failed to load bookings: HTTP ${res.status}`);
      }
      const data = await res.json();
      bookings = data.bookings || [];
    } catch (err) {
      console.error('[STUB] loadBookings failed:', err);
      error = err instanceof Error ? err.message : 'Failed to fetch bookings';
    } finally {
      loading = false;
    }
  }

  /**
   * FUNCTION STUB: Create or Update a reservation.
   *
   * TODO(booking-save):
   *  1. Validate IATA airport / Amtrak / Bus station codes.
   *  2. If 'create', POST to /api/bookings.
   *  3. If 'edit', PUT to /api/bookings/:id.
   *  4. Update local state optimistically and notify user with toast.
   */
  async function handleSaveBooking() {
    try {
      const isLodging = formType === 'hotel' || formType === 'airbnb' || formType === 'homestay';
      const defaultCarriers: Record<string, string> = {
        flight: 'Delta',
        plane: 'Delta',
        train: 'Amtrak',
        bus: 'FlixBus',
        hotel: 'Marriott',
      };
      const defaultVehicles: Record<string, string> = {
        flight: 'DL 240',
        plane: 'DL 240',
        train: 'Acela 2150',
        bus: 'Line 101',
        hotel: 'Room 3102',
      };
      const defaultCarrier = defaultCarriers[formType] ?? 'Airbnb';
      const defaultVehicle = defaultVehicles[formType] ?? 'Listing #8472910';

      const payload: Partial<Booking> = {
        type: formType,
        confirmationCode: formConfirmation || `${formType.toUpperCase().slice(0, 2)}-${Math.floor(10000 + Math.random() * 90000)}`,
        carrier: formCarrier || defaultCarrier,
        vehicleNumber: formVehicleNumber || defaultVehicle,
        origin: formOrigin.toUpperCase() || (isLodging ? 'TYO' : 'JFK'),
        originName: formOriginName || formOrigin || (isLodging ? 'Destination City' : 'Departure Station'),
        destination: formDestination.toUpperCase() || (isLodging ? 'PROP' : 'BOS'),
        destinationName: formDestinationName || formDestination || (isLodging ? 'Property Location' : 'Arrival Station'),
        departureTime: formDepartureTime || new Date().toISOString().slice(0, 16).replace('T', ' '),
        arrivalTime: formArrivalTime || new Date(Date.now() + 4 * 3600000).toISOString().slice(0, 16).replace('T', ' '),
        seat: formSeat || (isLodging ? 'Room / Unit' : '12A'),
        cabinClass: formCabinClass || (isLodging ? 'Standard Room' : 'Economy'),
        passengerName: formPassengerName,
        price: Number(formPrice) || 120,
        currency: 'USD',
        status: formStatus,
        notes: formNotes
      };

      if (modalMode === 'create') {
        const res = await fetch('/api/bookings', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          credentials: 'same-origin',
          body: JSON.stringify(payload)
        });
        if (res.status === 401) {
          clearSessionUser();
          showModal = false;
          return;
        }
        if (!res.ok) throw new Error('Create booking failed');
        showToast('Reservation successfully created!');
      } else if (modalMode === 'edit' && editingId) {
        const res = await fetch(`/api/bookings/${editingId}`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          credentials: 'same-origin',
          body: JSON.stringify(payload)
        });
        if (res.status === 401) {
          clearSessionUser();
          showModal = false;
          return;
        }
        if (!res.ok) throw new Error('Update booking failed');
        showToast('Reservation updated!');
      }

      showModal = false;
      await loadBookings();
    } catch (err) {
      console.error('[STUB] handleSaveBooking error:', err);
      alert('TODO: Implement reservation validation and error dialog');
    }
  }

  /**
   * FUNCTION STUB: Delete / Cancel a reservation.
   *
   * TODO(booking-delete):
   *  1. Prompt user with confirmation modal explaining cancellation fees.
   *  2. Call DELETE /api/bookings/:id.
   *  3. Remove from UI optimistically.
   */
  async function handleDeleteBooking(id: string, confirmationCode: string) {
    if (!confirm(`Cancel and remove reservation ${confirmationCode}?`)) {
      return;
    }
    try {
      const res = await fetch(`/api/bookings/${id}`, {
        method: 'DELETE',
        credentials: 'same-origin'
      });
      if (res.status === 401) {
        clearSessionUser();
        return;
      }
      if (!res.ok) throw new Error('Delete failed');
      bookings = bookings.filter((b) => b.id !== id);
      showToast(`Reservation ${confirmationCode} cancelled.`);
    } catch (err) {
      console.error('[STUB] handleDeleteBooking failed:', err);
      alert('TODO: Handle deletion failure');
    }
  }

  /**
   * FUNCTION STUB: Quick status change (e.g. mark Completed or Cancelled).
   *
   * TODO(booking-status-toggle):
   *  1. Call PUT /api/bookings/:id with new status.
   *  2. Dispatch email receipt or check-in alert.
   */
  async function handleToggleStatus(booking: Booking, newStatus: Booking['status']) {
    try {
      const updated = { ...booking, status: newStatus };
      const res = await fetch(`/api/bookings/${booking.id}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify(updated)
      });
      if (res.status === 401) {
        clearSessionUser();
        return;
      }
      if (!res.ok) throw new Error('Failed to update status');
      booking.status = newStatus;
      showToast(`Booking status changed to ${newStatus}`);
    } catch (err) {
      console.error('[STUB] status update failed:', err);
    }
  }

  /**
   * FUNCTION STUB: Copy confirmation code to clipboard.
   *
   * TODO(booking-clipboard):
   *  1. Use navigator.clipboard.writeText.
   *  2. Show micro-interaction checkmark feedback.
   */
  function handleCopyConfirmation(code: string) {
    navigator.clipboard?.writeText(code);
    showToast(`Copied ${code} to clipboard!`);
  }

  /**
   * FUNCTION STUB: Export reservations to calendar (.ics) or PDF.
   *
   * TODO(booking-export):
   *  1. Generate standard iCalendar .ics format for Apple/Google Calendar.
   *  2. Generate printable PDF boarding summary.
   */
  function handleExportItinerary(format: 'ics' | 'pdf' | 'csv') {
    alert(`[STUB] TODO: Exporting ${bookings.length} reservations as .${format} itinerary file!`);
  }

  /**
   * FUNCTION STUB: Sync reservations from confirmation email (Gmail / Outlook).
   *
   * TODO(booking-sync-email):
   *  1. Trigger email webhook or OAuth email inbox scanner.
   *  2. Use LLM to extract PNR, flight #, train #, hotel from raw email text.
   */
  function handleSyncEmailReservations() {
    alert('[STUB] TODO: Scanning connected email for new flight, train, bus, hotel, or homestay receipts...');
  }

  function openCreateModal() {
    modalMode = 'create';
    editingId = null;
    formType = 'flight';
    formConfirmation = '';
    formCarrier = '';
    formVehicleNumber = '';
    formOrigin = '';
    formOriginName = '';
    formDestination = '';
    formDestinationName = '';
    formDepartureTime = '';
    formArrivalTime = '';
    formSeat = '';
    formCabinClass = 'Economy';
    formPassengerName = authState.user?.name || 'Alex Rivers';
    formPrice = 120;
    formStatus = 'upcoming';
    formNotes = '';
    showModal = true;
  }

  function openEditModal(booking: Booking) {
    modalMode = 'edit';
    editingId = booking.id;
    formType = booking.type;
    formConfirmation = booking.confirmationCode;
    formCarrier = booking.carrier;
    formVehicleNumber = booking.vehicleNumber;
    formOrigin = booking.origin;
    formOriginName = booking.originName;
    formDestination = booking.destination;
    formDestinationName = booking.destinationName;
    formDepartureTime = booking.departureTime;
    formArrivalTime = booking.arrivalTime;
    formSeat = booking.seat;
    formCabinClass = booking.cabinClass;
    formPassengerName = booking.passengerName;
    formPrice = booking.price;
    formStatus = booking.status;
    formNotes = booking.notes;
    showModal = true;
  }

  function showToast(msg: string) {
    toastMessage = msg;
    setTimeout(() => {
      if (toastMessage === msg) toastMessage = null;
    }, 4000);
  }

  function getModeIcon(type: string): string {
    switch (type) {
      case 'flight':
      case 'plane':
        return '✈️';
      case 'train':
        return '🚆';
      case 'bus':
        return '🚌';
      case 'hotel':
        return '🏨';
      case 'airbnb':
      case 'homestay':
        return '🏡';
      default:
        return '🧳';
    }
  }

  // Summary computed numbers
  const flightCount = $derived(bookings.filter((b) => b.type === 'flight' || b.type === 'plane').length);
  const trainCount = $derived(bookings.filter((b) => b.type === 'train').length);
  const busCount = $derived(bookings.filter((b) => b.type === 'bus').length);
  const hotelCount = $derived(bookings.filter((b) => b.type === 'hotel').length);
  const homestayCount = $derived(bookings.filter((b) => b.type === 'airbnb' || b.type === 'homestay').length);
  const upcomingCount = $derived(bookings.filter((b) => b.status === 'upcoming' || b.status === 'confirmed').length);

  let lastLoadedUserId = $state<string | null>(null);

  onMount(() => {
    initAuth();
  });

  // Fetch bookings once whenever the signed-in user changes.
  $effect(() => {
    if (!authState.initialized) return;
    if (authState.user) {
      if (lastLoadedUserId !== authState.user.id) {
        lastLoadedUserId = authState.user.id;
        loadBookings();
      }
    } else {
      lastLoadedUserId = null;
      bookings = [];
      loading = false;
    }
  });
</script>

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
      <div class="auth-gate-icon">🔒</div>
      <h1>Sign in to Manage Bookings</h1>
      <p class="auth-gate-desc">
        Flight Search and Route Finder are open to everyone, while your personal reservations and itineraries require an account.
      </p>
      <div class="auth-gate-actions">
        <button
          class="action-btn-primary"
          onclick={() => startOAuthLogin('google', '/bookings')}
        >
          Continue with Google
        </button>
        <button
          class="action-btn-secondary"
          onclick={() => startOAuthLogin('github', '/bookings')}
        >
          Continue with GitHub
        </button>
      </div>
      {#if authState.demoLoginEnabled}
        <div class="auth-gate-demo">
          <button class="demo-gate-btn" onclick={() => demoLogin()}>
            Dev Bypass: Continue as Demo User
          </button>
        </div>
      {/if}
      <div class="auth-gate-links">
        <a href="/">← Back to Flight Search</a>
        <a href="/route-finder">Open Route Finder →</a>
      </div>
    </div>
  </div>
{:else}
<div class="bookings-page">
  <!-- Top Header Banner -->
  <header class="bookings-header">
    <div class="header-container">
      <div class="header-titles">
        <h1 class="page-title">Manage All Bookings</h1>
        <p class="page-subtitle">Unified itinerary management for flights, rail, regional bus trips, hotels, and homestays.</p>
      </div>

      <div class="header-actions">
        <button class="action-btn-secondary" onclick={handleSyncEmailReservations}>
          📧 Auto-Sync Email (Stub)
        </button>
        <button class="action-btn-secondary" onclick={() => handleExportItinerary('ics')}>
          📅 Export to Calendar (Stub)
        </button>
        <button class="action-btn-primary" onclick={openCreateModal}>
          + Add Reservation (Stub)
        </button>
      </div>
    </div>
  </header>

  <!-- Metrics Bar -->
  <section class="metrics-section">
    <div class="metrics-grid">
      <div class="metric-card">
        <span class="metric-label">Total Reservations</span>
        <span class="metric-value">{bookings.length}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">Upcoming Trips</span>
        <span class="metric-value active-val">{upcomingCount}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">Flights ✈️</span>
        <span class="metric-value">{flightCount}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">Trains 🚆</span>
        <span class="metric-value">{trainCount}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">Buses 🚌</span>
        <span class="metric-value">{busCount}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">Hotels 🏨</span>
        <span class="metric-value">{hotelCount}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">Homestays 🏡</span>
        <span class="metric-value">{homestayCount}</span>
      </div>
    </div>
  </section>

  <!-- Filter Bar -->
  <section class="filters-section">
    <div class="filters-container">
      <!-- Mode Tabs (All, Flight, Train, Bus, Hotel, Homestay) -->
      <div class="type-filter-tabs">
        <button
          class="type-tab"
          class:active={activeTypeFilter === 'all'}
          onclick={() => { activeTypeFilter = 'all'; loadBookings(); }}
        >
          All Types
        </button>
        <button
          class="type-tab"
          class:active={activeTypeFilter === 'flight'}
          onclick={() => { activeTypeFilter = 'flight'; loadBookings(); }}
        >
          ✈️ Flights ({flightCount})
        </button>
        <button
          class="type-tab"
          class:active={activeTypeFilter === 'train'}
          onclick={() => { activeTypeFilter = 'train'; loadBookings(); }}
        >
          🚆 Trains ({trainCount})
        </button>
        <button
          class="type-tab"
          class:active={activeTypeFilter === 'bus'}
          onclick={() => { activeTypeFilter = 'bus'; loadBookings(); }}
        >
          🚌 Buses ({busCount})
        </button>
        <button
          class="type-tab"
          class:active={activeTypeFilter === 'hotel'}
          onclick={() => { activeTypeFilter = 'hotel'; loadBookings(); }}
        >
          🏨 Hotels ({hotelCount})
        </button>
        <button
          class="type-tab"
          class:active={activeTypeFilter === 'airbnb'}
          onclick={() => { activeTypeFilter = 'airbnb'; loadBookings(); }}
        >
          🏡 Homestays ({homestayCount})
        </button>
      </div>

      <!-- Search Input & Status Pills -->
      <div class="filter-controls-row">
        <div class="search-input-wrapper">
          <span class="search-icon">🔍</span>
          <input
            type="text"
            bind:value={searchQuery}
            placeholder="Search by carrier, PNR, passenger, or city..."
            class="search-input"
            oninput={() => loadBookings()}
          />
        </div>

        <div class="status-pills">
          {#each ['all', 'confirmed', 'upcoming', 'completed', 'cancelled'] as statusOption}
            <button
              class="status-pill"
              class:active={activeStatusFilter === statusOption}
              onclick={() => { activeStatusFilter = statusOption; loadBookings(); }}
            >
              {statusOption.charAt(0).toUpperCase() + statusOption.slice(1)}
            </button>
          {/each}
        </div>
      </div>
    </div>
  </section>

  <!-- Content & Bookings Grid -->
  <section class="bookings-content">
    <div class="content-container">
      {#if toastMessage}
        <div class="toast-bar">
          <span>✓ {toastMessage}</span>
          <button class="toast-close" onclick={() => toastMessage = null}>✕</button>
        </div>
      {/if}

      {#if error}
        <div class="error-banner">
          <span>⚠️ {error}</span>
        </div>
      {/if}

      {#if loading}
        <div class="loading-state">
          <div class="spinner"></div>
          <p>Loading reservations database…</p>
        </div>
      {:else if bookings.length === 0}
        <div class="empty-state">
          <span class="empty-icon">🧳</span>
          <h2>No reservations found</h2>
          <p>No bookings match the selected filters or search query.</p>
          <button class="action-btn-primary" onclick={openCreateModal}>
            + Add First Reservation
          </button>
        </div>
      {:else}
        <div class="bookings-grid">
          {#each bookings as b (b.id)}
            <div class="booking-card" class:cancelled-card={b.status === 'cancelled'}>
              <!-- Card Header -->
              <div class="card-header">
                <div class="header-left">
                  <span class="mode-icon">{getModeIcon(b.type)}</span>
                  <div>
                    <span class="mode-tag">{b.type.toUpperCase()}</span>
                    <h3 class="carrier-title">{b.carrier} · {b.vehicleNumber}</h3>
                  </div>
                </div>

                <div class="header-right">
                  <span class="status-badge status-{b.status}">
                    {b.status}
                  </span>
                  <button type="button" class="pnr-badge" onclick={() => handleCopyConfirmation(b.confirmationCode)} title="Click to copy PNR">
                    <span>PNR: {b.confirmationCode}</span>
                    <span class="copy-hint">📋</span>
                  </button>
                </div>
              </div>

              <!-- Journey Details Row -->
              <div class="journey-row">
                <div class="station-block">
                  <span class="station-code">{b.origin}</span>
                  <span class="station-name">{b.originName}</span>
                  <span class="journey-time">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Check-in: ' : 'Dep: '}{b.departureTime}</span>
                </div>

                <div class="journey-arrow">
                  <span class="arrow-line">➔</span>
                  <span class="cabin-text">{b.cabinClass}</span>
                </div>

                <div class="station-block dest-align">
                  <span class="station-code">{b.destination}</span>
                  <span class="station-name">{b.destinationName}</span>
                  <span class="journey-time">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Check-out: ' : 'Arr: '}{b.arrivalTime}</span>
                </div>
              </div>

              <!-- Passenger & Meta Info -->
              <div class="meta-row">
                <div class="meta-item">
                  <span class="meta-label">Passenger / Guest</span>
                  <span class="meta-val">{b.passengerName}</span>
                </div>
                <div class="meta-item">
                  <span class="meta-label">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Room / Unit' : 'Seat Assignment'}</span>
                  <span class="meta-val">{b.seat || 'Unassigned'}</span>
                </div>
                <div class="meta-item">
                  <span class="meta-label">Price Paid</span>
                  <span class="meta-val price-val">${b.price.toFixed(2)}</span>
                </div>
              </div>

              <!-- Notes Snippet -->
              {#if b.notes}
                <div class="notes-snippet">
                  📝 {b.notes}
                </div>
              {/if}

              <!-- Actions Toolbar -->
              <div class="card-actions">
                <div class="status-toggle-group">
                  <span class="action-label">Status (Stub):</span>
                  <select
                    value={b.status}
                    class="status-select"
                    onchange={(e) => handleToggleStatus(b, e.currentTarget.value as Booking['status'])}
                  >
                    <option value="confirmed">Confirmed</option>
                    <option value="upcoming">Upcoming</option>
                    <option value="completed">Completed</option>
                    <option value="cancelled">Cancelled</option>
                  </select>
                </div>

                <div class="buttons-right">
                  <button class="btn-subtle" onclick={() => openEditModal(b)}>
                    Edit (Stub)
                  </button>
                  <button class="btn-danger" onclick={() => handleDeleteBooking(b.id, b.confirmationCode)}>
                    Delete (Stub)
                  </button>
                </div>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  </section>

  <!-- Add / Edit Modal -->
  {#if showModal}
    <div
      class="modal-backdrop"
      role="presentation"
      onclick={(e) => { if (e.target === e.currentTarget) showModal = false; }}
      onkeydown={(e) => { if (e.key === 'Escape') showModal = false; }}
    >
      <div class="modal-card" role="dialog" aria-modal="true" tabindex="-1">
        <div class="modal-header">
          <h2>{modalMode === 'create' ? '+ Add Travel Reservation' : 'Edit Reservation'} (Function Stub)</h2>
          <button class="close-btn" onclick={() => showModal = false}>✕</button>
        </div>

        <form class="modal-form" onsubmit={(e) => { e.preventDefault(); handleSaveBooking(); }}>
          <div class="form-row">
            <label class="form-group">
              <span class="label-text">Travel / Lodging Mode</span>
              <select bind:value={formType} class="modal-input">
                <option value="flight">✈️ Flight</option>
                <option value="train">🚆 Train</option>
                <option value="bus">🚌 Bus</option>
                <option value="hotel">🏨 Hotel</option>
                <option value="airbnb">🏡 Airbnb / Homestay</option>
              </select>
            </label>

            <label class="form-group">
              <span class="label-text">Confirmation Code / PNR</span>
              <input type="text" bind:value={formConfirmation} placeholder="e.g. DL-88912, HT-55412" class="modal-input" />
            </label>
          </div>

          <div class="form-row">
            <label class="form-group">
              <span class="label-text">{formType === 'hotel' ? 'Hotel Brand / Property' : formType === 'airbnb' || formType === 'homestay' ? 'Host / Platform' : 'Carrier'}</span>
              <input
                type="text"
                bind:value={formCarrier}
                placeholder={formType === 'hotel' ? 'e.g. Marriott, Hyatt, Hilton' : formType === 'airbnb' || formType === 'homestay' ? 'e.g. Airbnb, Superhost' : 'e.g. Delta, Amtrak, FlixBus'}
                class="modal-input"
                required
              />
            </label>

            <label class="form-group">
              <span class="label-text">{formType === 'hotel' ? 'Room # / Reference' : formType === 'airbnb' || formType === 'homestay' ? 'Listing ID / Reference' : 'Flight / Train / Route #'}</span>
              <input
                type="text"
                bind:value={formVehicleNumber}
                placeholder={formType === 'hotel' ? 'e.g. Room 3102' : formType === 'airbnb' || formType === 'homestay' ? 'e.g. Listing #8472910' : 'e.g. DL 112, Acela 2150'}
                class="modal-input"
              />
            </label>
          </div>

          <div class="form-row">
            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'City Code' : 'Origin Code'}</span>
              <input
                type="text"
                bind:value={formOrigin}
                placeholder={formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'e.g. TYO, NYC, PAR' : 'e.g. JFK, NYP, BOS'}
                class="modal-input"
                required
              />
            </label>

            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'City / Area Name' : 'Origin Name'}</span>
              <input
                type="text"
                bind:value={formOriginName}
                placeholder={formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'e.g. Shinjuku, Tokyo' : 'e.g. JFK Airport, Penn Station'}
                class="modal-input"
              />
            </label>
          </div>

          <div class="form-row">
            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'Property / Neighborhood Code' : 'Destination Code'}</span>
              <input
                type="text"
                bind:value={formDestination}
                placeholder={formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'e.g. PROP, LOFT' : 'e.g. LHR, WAS, MIA'}
                class="modal-input"
                required
              />
            </label>

            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'Property Address / Location' : 'Destination Name'}</span>
              <input
                type="text"
                bind:value={formDestinationName}
                placeholder={formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'e.g. Park Hyatt, 3-7-1 Nishishinjuku' : 'e.g. London Heathrow, Union Station'}
                class="modal-input"
              />
            </label>
          </div>

          <div class="form-row">
            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'Check-in Date & Time' : 'Departure Date & Time'}</span>
              <input type="text" bind:value={formDepartureTime} placeholder="YYYY-MM-DD HH:MM" class="modal-input" />
            </label>

            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'Check-out Date & Time' : 'Arrival Date & Time'}</span>
              <input type="text" bind:value={formArrivalTime} placeholder="YYYY-MM-DD HH:MM" class="modal-input" />
            </label>
          </div>

          <div class="form-row">
            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'Room / Unit' : 'Seat Assignment'}</span>
              <input
                type="text"
                bind:value={formSeat}
                placeholder={formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'e.g. Suite 3102, Entire Flat' : 'e.g. 14A, Car 3 Seat 12'}
                class="modal-input"
              />
            </label>

            <label class="form-group">
              <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'Room / Lodging Type' : 'Cabin / Class'}</span>
              <input
                type="text"
                bind:value={formCabinClass}
                placeholder={formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'e.g. Deluxe Suite, 2 Bedroom Flat' : 'e.g. Economy, Business, Standard'}
                class="modal-input"
              />
            </label>
          </div>

          <div class="form-row">
            <label class="form-group">
              <span class="label-text">Passenger Name</span>
              <input type="text" bind:value={formPassengerName} class="modal-input" required />
            </label>

            <label class="form-group">
              <span class="label-text">Price ($)</span>
              <input type="number" step="0.01" bind:value={formPrice} class="modal-input" />
            </label>
          </div>

          <label class="form-group">
            <span class="label-text">Notes / Preferences</span>
            <textarea bind:value={formNotes} placeholder="Special meals, baggage details, transit instructions..." class="modal-textarea"></textarea>
          </label>

          <div class="modal-actions">
            <button type="button" class="btn-cancel" onclick={() => showModal = false}>
              Cancel
            </button>
            <button type="submit" class="action-btn-primary">
              {modalMode === 'create' ? 'Create Reservation (Stub)' : 'Save Changes (Stub)'}
            </button>
          </div>
        </form>
      </div>
    </div>
  {/if}
</div>
{/if}

<style>
  .bookings-page {
    display: flex;
    flex-direction: column;
    gap: 1.5rem;
    padding-bottom: 3rem;
  }

  .bookings-header {
    background-color: var(--surface);
    border-bottom: 1px solid var(--border);
    padding: 2rem 1.5rem;
  }

  .header-container {
    max-width: 1200px;
    margin: 0 auto;
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 1.25rem;
  }

  .page-title {
    font-size: 2rem;
    font-weight: 800;
    margin-bottom: 0.35rem;
    letter-spacing: -0.5px;
  }

  .page-subtitle {
    color: var(--text-muted);
    font-size: 0.95rem;
  }

  .header-actions {
    display: flex;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .action-btn-primary {
    background-color: var(--brand-primary);
    color: #ffffff;
    border: none;
    padding: 0.65rem 1.25rem;
    border-radius: var(--radius-sm);
    font-weight: 700;
    font-size: 0.9rem;
    cursor: pointer;
    transition: background-color 0.15s ease;
  }

  .action-btn-primary:hover {
    background-color: var(--brand-primary-hover);
  }

  .action-btn-secondary {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.65rem 1.1rem;
    border-radius: var(--radius-sm);
    font-weight: 600;
    font-size: 0.85rem;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .action-btn-secondary:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  /* Metrics */
  .metrics-section {
    max-width: 1200px;
    margin: 0 auto;
    width: 100%;
    padding: 0 1.5rem;
  }

  .metrics-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
    gap: 1rem;
  }

  .metric-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 1rem 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
  }

  .metric-label {
    font-size: 0.75rem;
    font-weight: 700;
    color: var(--text-muted);
    text-transform: uppercase;
  }

  .metric-value {
    font-size: 1.85rem;
    font-weight: 900;
    color: var(--text);
  }

  .metric-value.active-val {
    color: var(--brand-primary);
  }

  /* Filters */
  .filters-section {
    max-width: 1200px;
    margin: 0 auto;
    width: 100%;
    padding: 0 1.5rem;
  }

  .filters-container {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 1rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }

  .type-filter-tabs {
    display: flex;
    gap: 0.5rem;
    flex-wrap: wrap;
    border-bottom: 1px solid var(--border);
    padding-bottom: 0.75rem;
  }

  .type-tab {
    background: transparent;
    border: none;
    color: var(--text-muted);
    font-weight: 700;
    font-size: 0.9rem;
    padding: 0.4rem 0.9rem;
    border-radius: var(--radius-sm);
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .type-tab:hover {
    color: var(--text);
    background-color: var(--surface-alt);
  }

  .type-tab.active {
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
  }

  .filter-controls-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 1rem;
  }

  .search-input-wrapper {
    display: flex;
    align-items: center;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.45rem 0.75rem;
    gap: 0.5rem;
    flex: 1;
    min-width: 250px;
  }

  .search-input {
    background: transparent;
    border: none;
    color: var(--text);
    outline: none;
    font-size: 0.9rem;
    width: 100%;
  }

  .status-pills {
    display: flex;
    gap: 0.35rem;
    flex-wrap: wrap;
  }

  .status-pill {
    background: transparent;
    border: 1px solid var(--border);
    color: var(--text-muted);
    font-size: 0.8rem;
    font-weight: 600;
    padding: 0.35rem 0.75rem;
    border-radius: 16px;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .status-pill:hover {
    border-color: var(--text-muted);
    color: var(--text);
  }

  .status-pill.active {
    background-color: var(--surface-alt);
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  /* Content */
  .bookings-content {
    max-width: 1200px;
    margin: 0 auto;
    width: 100%;
    padding: 0 1.5rem;
  }

  .content-container {
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }

  .toast-bar {
    background-color: var(--success-soft);
    border: 1px solid var(--success);
    color: #6ee7b7;
    padding: 0.75rem 1.25rem;
    border-radius: var(--radius-md);
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-weight: 600;
  }

  .toast-close {
    background: none;
    border: none;
    color: inherit;
    cursor: pointer;
    font-size: 1rem;
  }

  .bookings-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(360px, 1fr));
    gap: 1.25rem;
  }

  .booking-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.25);
    transition: border-color 0.15s ease;
  }

  .booking-card:hover {
    border-color: var(--border-focus);
  }

  .cancelled-card {
    opacity: 0.65;
    border-style: dashed;
  }

  .card-header {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
  }

  .header-left {
    display: flex;
    align-items: center;
    gap: 0.75rem;
  }

  .mode-icon {
    font-size: 1.6rem;
  }

  .mode-tag {
    font-size: 0.7rem;
    font-weight: 800;
    color: var(--brand-primary);
    letter-spacing: 0.5px;
  }

  .carrier-title {
    font-size: 1.1rem;
    font-weight: 700;
  }

  .header-right {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 0.35rem;
  }

  .status-badge {
    font-size: 0.7rem;
    font-weight: 800;
    padding: 2px 8px;
    border-radius: 10px;
    text-transform: uppercase;
    letter-spacing: 0.5px;
  }

  .status-confirmed {
    background-color: var(--success-soft);
    color: #34d399;
    border: 1px solid var(--success);
  }

  .status-upcoming {
    background-color: rgba(59, 130, 246, 0.15);
    color: #60a5fa;
    border: 1px solid #3b82f6;
  }

  .status-completed {
    background-color: var(--surface-alt);
    color: var(--text-muted);
    border: 1px solid var(--border);
  }

  .status-cancelled {
    background-color: var(--danger-soft);
    color: #f87171;
    border: 1px solid var(--danger);
  }

  .pnr-badge {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text-muted);
    font-size: 0.75rem;
    font-family: monospace;
    padding: 2px 6px;
    border-radius: 4px;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .pnr-badge:hover {
    color: var(--brand-primary);
    border-color: var(--brand-primary);
  }

  .journey-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    background-color: var(--surface-alt);
    border-radius: var(--radius-md);
    padding: 0.85rem 1rem;
  }

  .station-block {
    display: flex;
    flex-direction: column;
  }

  .dest-align {
    align-items: flex-end;
    text-align: right;
  }

  .station-code {
    font-size: 1.35rem;
    font-weight: 800;
    color: var(--text);
  }

  .station-name {
    font-size: 0.75rem;
    color: var(--text-muted);
    max-width: 110px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .journey-time {
    font-size: 0.75rem;
    color: var(--brand-primary);
    font-weight: 600;
    margin-top: 0.2rem;
  }

  .journey-arrow {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.2rem;
  }

  .arrow-line {
    color: var(--text-muted);
    font-size: 1.2rem;
  }

  .cabin-text {
    font-size: 0.7rem;
    color: var(--text-muted);
    font-weight: 600;
  }

  .meta-row {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 0.5rem;
    border-top: 1px solid var(--border);
    padding-top: 0.75rem;
  }

  .meta-item {
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
  }

  .meta-label {
    font-size: 0.7rem;
    color: var(--text-muted);
    text-transform: uppercase;
  }

  .meta-val {
    font-size: 0.85rem;
    font-weight: 600;
  }

  .price-val {
    color: var(--brand-primary);
    font-weight: 800;
  }

  .notes-snippet {
    background-color: rgba(255, 255, 255, 0.03);
    border-radius: 4px;
    padding: 0.4rem 0.65rem;
    font-size: 0.8rem;
    color: var(--text-muted);
  }

  .card-actions {
    display: flex;
    justify-content: space-between;
    align-items: center;
    border-top: 1px solid var(--border);
    padding-top: 0.75rem;
    flex-wrap: wrap;
    gap: 0.5rem;
  }

  .status-toggle-group {
    display: flex;
    align-items: center;
    gap: 0.35rem;
  }

  .action-label {
    font-size: 0.75rem;
    color: var(--text-muted);
  }

  .status-select {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    font-size: 0.75rem;
    padding: 0.2rem 0.4rem;
    border-radius: 4px;
  }

  .buttons-right {
    display: flex;
    gap: 0.4rem;
  }

  .btn-subtle {
    background: transparent;
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.3rem 0.6rem;
    border-radius: 4px;
    font-size: 0.75rem;
    cursor: pointer;
  }

  .btn-subtle:hover {
    border-color: var(--brand-primary);
  }

  .btn-danger {
    background: transparent;
    border: 1px solid var(--danger-soft);
    color: #f87171;
    padding: 0.3rem 0.6rem;
    border-radius: 4px;
    font-size: 0.75rem;
    cursor: pointer;
  }

  .btn-danger:hover {
    background-color: var(--danger-soft);
  }

  /* Empty / Loading */
  .empty-state {
    text-align: center;
    padding: 4rem 1.5rem;
    background-color: var(--surface);
    border: 1px dashed var(--border);
    border-radius: var(--radius-lg);
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.75rem;
  }

  .empty-icon {
    font-size: 3rem;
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

  /* Modal */
  .modal-backdrop {
    position: fixed;
    top: 0;
    left: 0;
    right: 0;
    bottom: 0;
    background-color: rgba(0, 0, 0, 0.75);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 200;
    padding: 1.5rem;
  }

  .modal-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    width: 100%;
    max-width: 600px;
    max-height: 90vh;
    overflow-y: auto;
    padding: 1.5rem;
    box-shadow: 0 16px 36px rgba(0, 0, 0, 0.5);
  }

  .modal-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 1.25rem;
    border-bottom: 1px solid var(--border);
    padding-bottom: 0.75rem;
  }

  .modal-header h2 {
    font-size: 1.25rem;
    font-weight: 700;
  }

  .close-btn {
    background: none;
    border: none;
    color: var(--text-muted);
    font-size: 1.2rem;
    cursor: pointer;
  }

  .modal-form {
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }

  .form-row {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 1rem;
  }

  .form-group {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
  }

  .label-text {
    font-size: 0.75rem;
    font-weight: 700;
    color: var(--text-muted);
    text-transform: uppercase;
  }

  .modal-input, .modal-textarea {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.55rem 0.75rem;
    border-radius: var(--radius-sm);
    font-size: 0.9rem;
    outline: none;
  }

  .modal-input:focus, .modal-textarea:focus {
    border-color: var(--brand-primary);
  }

  .modal-textarea {
    min-height: 70px;
    resize: vertical;
  }

  .modal-actions {
    display: flex;
    justify-content: flex-end;
    gap: 0.75rem;
    margin-top: 0.75rem;
    border-top: 1px solid var(--border);
    padding-top: 1rem;
  }

  .btn-cancel {
    background: transparent;
    border: 1px solid var(--border);
    color: var(--text-muted);
    padding: 0.65rem 1.2rem;
    border-radius: var(--radius-sm);
    cursor: pointer;
  }

  @media (max-width: 640px) {
    .form-row {
      grid-template-columns: 1fr;
    }
    .bookings-grid {
      grid-template-columns: 1fr;
    }
  }

  .auth-gate-wrapper {
    max-width: 640px;
    margin: 4rem auto;
    padding: 0 1.5rem;
  }

  .auth-gate-card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg, 14px);
    box-shadow: var(--shadow-sm);
    padding: 2.5rem 2rem;
    text-align: center;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 1rem;
  }

  .auth-gate-icon {
    font-size: 2.5rem;
  }

  .auth-gate-card h1 {
    margin: 0;
    font-size: 1.5rem;
  }

  .auth-gate-desc {
    margin: 0;
    color: var(--text-muted);
    max-width: 460px;
    line-height: 1.5;
  }

  .auth-gate-actions {
    display: flex;
    gap: 0.75rem;
    flex-wrap: wrap;
    justify-content: center;
    margin-top: 0.5rem;
  }

  .auth-gate-demo {
    margin-top: 0.25rem;
  }

  .demo-gate-btn {
    background: var(--surface-alt);
    border: 1px dashed var(--border);
    color: var(--text-muted);
    padding: 0.45rem 0.9rem;
    border-radius: var(--radius-sm);
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
  }

  .demo-gate-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .auth-gate-links {
    display: flex;
    gap: 1.5rem;
    margin-top: 0.75rem;
    font-size: 0.9rem;
  }

  .auth-gate-links a {
    color: var(--brand-primary);
    text-decoration: none;
    font-weight: 500;
  }

  .auth-gate-links a:hover {
    text-decoration: underline;
  }
</style>
