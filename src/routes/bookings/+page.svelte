<script lang="ts">
  import { onMount } from 'svelte';
  import SeatMap from '$lib/SeatMap.svelte';
  import type { Booking, BookingSegment, BookingType, CreditCardSpec, FlightBenefits, LoyaltyProgram, LoyaltyStatus, PaymentCard, SeatMapItem, Trip, TripType } from '$lib/types';
  import {
    authState,
    initAuth,
    startOAuthLogin,
    demoLogin,
    clearSessionUser,
  } from '$lib/auth.svelte';
  import { reportClientError } from '$lib/telemetry';
  import {
    parseRetryAfterSeconds,
    tooManyRequestsMessage,
    temporarilyUnavailableMessage
  } from '$lib/rateLimit';

  // State
  let bookings = $state<Booking[]>([]);
  let tripsList = $state<Trip[]>([]);
  let unassignedBookings = $state<Booking[]>([]);
  let activeView = $state<'bookings' | 'trips'>('bookings');
  let tripsLoading = $state(false);
  let editingTripId = $state<string | null>(null);
  let editingTripName = $state('');
  let loading = $state(true);
  let error = $state<string | null>(null);
  let toastMessage = $state<string | null>(null);

  // Filters
  let activeTypeFilter = $state<string>('all');
  let activeStatusFilter = $state<string>('all');
  let searchQuery = $state<string>('');

  // Selected reservation for responsive side drawer (desktop) / bottom sheet (mobile)
  let selectedBookingId = $state<string | null>(null);
  let selectedBooking = $derived(bookings.find((b) => b.id === selectedBookingId) ?? null);

  function openBookingDetails(id: string) {
    selectedBookingId = selectedBookingId === id ? null : id;
  }

  function closeBookingDetails() {
    selectedBookingId = null;
  }

  function seatMapItemsFor(b: Booking): SeatMapItem[] {
    if (b.segments && b.segments.length > 0) {
      const items: SeatMapItem[] = b.segments.map((seg, idx) => {
        const segMap = b.segmentSeatMaps?.[idx] ?? (idx === 0 ? b.seatMap : null);
        return {
          id: seg.id || `${b.id}-seg-${idx}`,
          label: `Leg ${idx + 1}`,
          route: `${seg.origin} → ${seg.destination}`,
          vehicle: seg.vehicleNumber || seg.carrier || b.vehicleNumber || b.carrier,
          seatMap: segMap,
          seat: seg.seat || (idx === 0 ? b.seat : ''),
          aeroLopaUrl: segMap?.aeroLopaUrl || b.carrierMeta?.aeroLopaUrl,
          carrier: seg.carrier || b.carrier,
        };
      });
      if (items.some((item) => Boolean(item.seatMap))) {
        return items;
      }
    }
    if (b.seatMap) {
      return [
        {
          id: `${b.id}-main`,
          label: 'Leg 1',
          route: `${b.origin} → ${b.destination}`,
          vehicle: b.vehicleNumber || b.carrier,
          seatMap: b.seatMap,
          seat: b.seat,
          aeroLopaUrl: b.carrierMeta?.aeroLopaUrl || b.seatMap.aeroLopaUrl,
          carrier: b.carrier,
        },
      ];
    }
    return [];
  }

  // Modal State for New / Edit Reservation
  let showModal = $state(false);
  let modalMode = $state<'create' | 'edit'>('create');
  let editingId = $state<string | null>(null);

  // Form State
  let formType = $state<BookingType>('flight');
  let formTripType = $state<TripType>('oneway');
  let formLookupDate = $state('');
  let formConfirmation = $state('');
  let formCarrier = $state('');
  let formVehicleNumber = $state('');
  let formOrigin = $state('');
  let formOriginName = $state('');
  let formDestination = $state('');
  let formDestinationName = $state('');
  let formDepartureTime = $state('');
  let formArrivalTime = $state('');
  let formOriginTz = $state('');
  let formDestinationTz = $state('');
  let formDepartureTz = $state('');
  let formArrivalTz = $state('');
  let formSeat = $state('');
  let formCabinClass = $state('Economy');
  let formBookingClass = $state('');
  let formLoyaltyOverride = $state('');
  let formPaymentCard = $state('');
  let formAircraftType = $state('');
  let formAircraftName = $state('');
  let previewBenefits = $state<FlightBenefits | null>(null);
  let failedLogos = $state<Record<string, boolean>>({});
  let formPassengerName = $state('Alex Rivers');

  interface ExtraLegDraft {
    carrier: string;
    vehicleNumber: string;
    origin: string;
    originName: string;
    destination: string;
    destinationName: string;
    departureTime: string;
    arrivalTime: string;
    departureTz?: string;
    arrivalTz?: string;
    seat: string;
    cabinClass: string;
    bookingClass: string;
    originTimezone?: string;
    destinationTimezone?: string;
    aircraftType?: string;
    aircraftName?: string;
    lookupDate?: string;
    lookupLoading?: boolean;
    lookupStatus?: string | null;
    lookupError?: string | null;
  }
  let extraLegs = $state<ExtraLegDraft[]>([]);
  let stashedExtraLegs = $state<ExtraLegDraft[]>([]);

  function createEmptyLeg(origin = '', destination = ''): ExtraLegDraft {
    return {
      carrier: formCarrier,
      vehicleNumber: '',
      origin,
      originName: '',
      destination,
      destinationName: '',
      departureTime: '',
      arrivalTime: '',
      departureTz: '',
      arrivalTz: '',
      seat: '',
      cabinClass: formCabinClass || 'Economy',
      bookingClass: formBookingClass,
    };
  }

  function segmentToExtraLegDraft(seg: BookingSegment, tzInfo?: { originTimezone?: string; destinationTimezone?: string }): ExtraLegDraft {
    return {
      carrier: seg.carrier || '',
      vehicleNumber: seg.vehicleNumber || '',
      origin: seg.origin || '',
      originName: seg.originName || '',
      destination: seg.destination || '',
      destinationName: seg.destinationName || '',
      departureTime: toDateTimeLocal(seg.departureTime || ''),
      arrivalTime: toDateTimeLocal(seg.arrivalTime || ''),
      departureTz: seg.departureTz || '',
      arrivalTz: seg.arrivalTz || '',
      seat: seg.seat || '',
      cabinClass: seg.cabinClass || '',
      bookingClass: seg.bookingClass || '',
      originTimezone: tzInfo?.originTimezone,
      destinationTimezone: tzInfo?.destinationTimezone,
      aircraftType: seg.aircraftType || '',
      aircraftName: seg.aircraftName || '',
      lookupDate: seg.departureTime ? seg.departureTime.slice(0, 10) : '',
    };
  }

  function setTripType(nextType: TripType) {
    if (nextType === formTripType) return;
    if (nextType === 'oneway') {
      if (extraLegs.length > 0) {
        stashedExtraLegs = extraLegs;
      }
      extraLegs = [];
    } else if (nextType === 'roundtrip') {
      if (extraLegs.length > 0) {
        extraLegs = [extraLegs[0]];
      } else if (stashedExtraLegs.length > 0) {
        extraLegs = [stashedExtraLegs[0]];
      } else {
        extraLegs = [createEmptyLeg(formDestination, formOrigin)];
      }
    } else if (nextType === 'multicity') {
      if (extraLegs.length === 0) {
        extraLegs = stashedExtraLegs.length > 0
          ? stashedExtraLegs
          : [createEmptyLeg(formDestination, '')];
      }
    }
    formTripType = nextType;
  }

  function mirrorLeg1Route(index: number) {
    extraLegs = extraLegs.map((leg, i) => {
      if (i !== index) return leg;
      return {
        ...leg,
        carrier: leg.carrier || formCarrier,
        origin: formDestination.trim().toUpperCase(),
        originName: formDestinationName,
        destination: formOrigin.trim().toUpperCase(),
        destinationName: formOriginName,
        departureTz: formArrivalTz || leg.departureTz,
        arrivalTz: formDepartureTz || leg.arrivalTz,
        originTimezone: formDestinationTz || leg.originTimezone,
        destinationTimezone: formOriginTz || leg.destinationTimezone,
      };
    });
  }

  function summaryDisplayFields(b: Booking) {
    const firstSeg = b.segments && b.segments.length > 0 ? b.segments[0] : null;
    const isRoundTrip = b.tripType === 'roundtrip' && b.segments && b.segments.length >= 2;
    const returnSeg = isRoundTrip ? b.segments![1] : null;

    const depText = firstSeg && isRoundTrip
      ? `${formatWallClock(firstSeg.departureUtc, firstSeg.departureTime, firstSeg.departureTz)}${b.segmentTimezones?.[0]?.originTimezone ? ` ${b.segmentTimezones[0].originTimezone}` : ''}`
      : `${formatWallClock(b.departureUtc, b.departureTime, b.departureTz)}${b.originTimezone ? ` ${b.originTimezone}` : ''}`;

    const arrText = firstSeg && isRoundTrip
      ? `${formatWallClock(firstSeg.arrivalUtc, firstSeg.arrivalTime, firstSeg.arrivalTz)}${b.segmentTimezones?.[0]?.destinationTimezone ? ` ${b.segmentTimezones[0].destinationTimezone}` : ''}`
      : `${formatWallClock(b.arrivalUtc, b.arrivalTime, b.arrivalTz)}${b.destinationTimezone ? ` ${b.destinationTimezone}` : ''}`;

    const returnText = returnSeg
      ? `${formatWallClock(returnSeg.departureUtc, returnSeg.departureTime, returnSeg.departureTz)}${b.segmentTimezones?.[1]?.originTimezone ? ` ${b.segmentTimezones[1].originTimezone}` : ''} – ${formatWallClock(returnSeg.arrivalUtc, returnSeg.arrivalTime, returnSeg.arrivalTz)}${b.segmentTimezones?.[1]?.destinationTimezone ? ` ${b.segmentTimezones[1].destinationTimezone}` : ''}`
      : '';

    return {
      depText,
      arrText,
      returnSeg,
      returnText,
    };
  }

  function bookingCardTitle(b: Booking): string {
    const city = (b.destinationCity || '').trim();
    if (city) {
      return `${city} trip`;
    }
    const rawName = (b.destinationName || '').trim();
    if (rawName) {
      const parenMatch = rawName.match(/\(([^)]+)\)\s*$/);
      if (parenMatch && parenMatch[1]) {
        return `${parenMatch[1].trim()} trip`;
      }
      if (rawName.includes(',')) {
        const lastPart = rawName.split(',').pop()?.trim();
        if (lastPart && lastPart.length > 2) {
          return `${lastPart} trip`;
        }
      }
      return `${rawName} trip`;
    }
    if (b.destination) {
      return `${b.destination} trip`;
    }
    return `${b.carrier} · ${b.vehicleNumber}`;
  }

  async function lookupExtraLegFlight(index: number) {
    const leg = extraLegs[index];
    if (!leg) return;
    const code = leg.vehicleNumber.trim();
    if (!code) return;
    leg.lookupLoading = true;
    leg.lookupError = null;
    try {
      const params = new URLSearchParams({ code });
      const lookupDate = (leg.lookupDate || leg.departureTime).trim().slice(0, 10);
      if (/^\d{4}-\d{2}-\d{2}$/.test(lookupDate)) {
        params.set('date', lookupDate);
      }
      const res = await fetch(`/api/flights/lookup?${params.toString()}`);
      if (!res.ok) {
        leg.lookupStatus = null;
        const errData = await res.json().catch(() => ({}));
        if (res.status === 429) {
          leg.lookupError = tooManyRequestsMessage(parseRetryAfterSeconds(res, errData));
        } else if (res.status === 503) {
          leg.lookupError = temporarilyUnavailableMessage(parseRetryAfterSeconds(res, errData));
        } else if (res.status === 404) {
          leg.lookupError = 'Airline code not recognized.';
        }
        return;
      }
      const data = await res.json();
      leg.carrier = data.airlineName || leg.carrier;
      leg.vehicleNumber = data.flightNumber || leg.vehicleNumber;
      leg.origin = data.origin || leg.origin;
      leg.originName = data.originName || leg.originName;
      leg.destination = data.destination || leg.destination;
      leg.destinationName = data.destinationName || leg.destinationName;
      leg.departureTime = toDateTimeLocal(data.departureTime || '') || leg.departureTime;
      leg.arrivalTime = toDateTimeLocal(data.arrivalTime || '') || leg.arrivalTime;
      leg.originTimezone = data.originTimezone || leg.originTimezone;
      leg.destinationTimezone = data.destinationTimezone || leg.destinationTimezone;
      leg.aircraftType = data.aircraftType || leg.aircraftType;
      leg.aircraftName = data.aircraftName || leg.aircraftName;
      if (data.departureTime) leg.lookupDate = data.departureTime.slice(0, 10);
      const depTz = data.originTimezone ? ` ${data.originTimezone}` : '';
      const arrTz = data.destinationTimezone ? ` ${data.destinationTimezone}` : '';
      leg.lookupStatus = `${data.origin} → ${data.destination} · ${data.departureTime}${depTz} – ${data.arrivalTime}${arrTz}`;
    } catch {
      leg.lookupError = 'Unable to look up flight.';
    } finally {
      leg.lookupLoading = false;
    }
  }

  // Loyalty & Card Profile State (managed on /profile)
  let loyaltyPrograms = $state<LoyaltyProgram[]>([]);
  let userLoyalty = $state<LoyaltyStatus[]>([]);
  let cardCatalog = $state<CreditCardSpec[]>([]);
  let userCards = $state<PaymentCard[]>([]);
  let formPrice = $state(150);
  let formStatus = $state<'confirmed' | 'upcoming' | 'completed' | 'cancelled'>('upcoming');
  let formNotes = $state('');
  let formConfirmationPdfKey = $state('');
  let formConfirmationPdfName = $state('');
  let pdfSelectedFile = $state<File | null>(null);
  let pdfParsing = $state(false);
  let pdfStatus = $state<string | null>(null);
  let pdfError = $state<string | null>(null);
  let flightLookupLoading = $state(false);
  let flightLookupStatus = $state<string | null>(null);
  let flightLookupError = $state<string | null>(null);

  function handlePDFFileChange(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    pdfSelectedFile = input.files?.[0] ?? null;
    pdfError = null;
    pdfStatus = null;
  }

  async function handleParseConfirmationPDF(autoCreate: boolean) {
    if (!pdfSelectedFile) {
      pdfError = 'Choose a confirmation PDF file first.';
      return;
    }
    pdfParsing = true;
    pdfError = null;
    pdfStatus = null;
    try {
      const formData = new FormData();
      formData.append('file', pdfSelectedFile);
      if (autoCreate) {
        formData.append('autoCreate', 'true');
      }

      const res = await fetch('/api/bookings/parse-confirmation', {
        method: 'POST',
        credentials: 'same-origin',
        body: formData,
      });

      if (res.status === 401) {
        clearSessionUser();
        showModal = false;
        return;
      }

      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        if (res.status === 429) {
          pdfError = tooManyRequestsMessage(parseRetryAfterSeconds(res, data));
          return;
        }
        pdfError = data.error || `PDF parsing failed (HTTP ${res.status})`;
        return;
      }

      const p = data.parsed;
      if (p) {
        if (p.type) formType = p.type;
        if (p.tripType) formTripType = p.tripType;
        if (p.confirmationCode) formConfirmation = p.confirmationCode;
        const firstSeg = p.segments && p.segments.length > 0 ? p.segments[0] : null;
        if (firstSeg?.carrier || p.carrier) formCarrier = firstSeg?.carrier || p.carrier;
        if (firstSeg?.vehicleNumber || p.vehicleNumber) formVehicleNumber = firstSeg?.vehicleNumber || p.vehicleNumber;
        if (firstSeg?.origin || p.origin) formOrigin = firstSeg?.origin || p.origin;
        if (firstSeg?.originName || p.originName) formOriginName = firstSeg?.originName || p.originName;
        if (firstSeg?.destination || p.destination) formDestination = firstSeg?.destination || p.destination;
        if (firstSeg?.destinationName || p.destinationName) formDestinationName = firstSeg?.destinationName || p.destinationName;
        const depRaw = firstSeg?.departureTime || p.departureTime;
        if (depRaw) {
          formDepartureTime = toDateTimeLocal(depRaw);
          formLookupDate = depRaw.slice(0, 10);
        }
        const arrRaw = firstSeg?.arrivalTime || p.arrivalTime;
        if (arrRaw) formArrivalTime = toDateTimeLocal(arrRaw);
        if (firstSeg?.seat || p.seat) formSeat = firstSeg?.seat || p.seat;
        if (firstSeg?.cabinClass || p.cabinClass) formCabinClass = firstSeg?.cabinClass || p.cabinClass;
        if (firstSeg?.bookingClass || p.bookingClass) formBookingClass = firstSeg?.bookingClass || p.bookingClass;
        if (p.passengerName) formPassengerName = p.passengerName;
        if (typeof p.price === 'number' && p.price > 0) formPrice = p.price;
        if (p.status) formStatus = p.status;
        if (p.notes) formNotes = p.notes;
        if (p.segments && p.segments.length > 1) {
          extraLegs = p.segments.slice(1).map((seg: BookingSegment) => segmentToExtraLegDraft(seg));
          if (!p.tripType || p.tripType === 'oneway') {
            formTripType = p.segments.length === 2 ? 'roundtrip' : 'multicity';
          }
        } else if (formTripType === 'roundtrip' && extraLegs.length === 0) {
          extraLegs = [createEmptyLeg(formDestination, formOrigin)];
        }
      }
      if (data.confirmationPdfKey) formConfirmationPdfKey = data.confirmationPdfKey;
      if (data.confirmationPdfName) formConfirmationPdfName = data.confirmationPdfName;

      if (autoCreate && data.booking) {
        showModal = false;
        showToast(`Imported & saved ${data.booking.confirmationCode || 'reservation'} from PDF!`);
        await loadBookings();
        return;
      }

      const engine = data.parserEngine ? ` (${data.parserEngine})` : '';
      const storageInfo = data.storageBucket ? ` · Saved to ${data.storageProvider}/${data.storageBucket}` : '';
      pdfStatus = `Autofilled from ${data.confirmationPdfName || pdfSelectedFile.name}${engine}${storageInfo}`;
    } catch {
      pdfError = 'Could not upload or parse confirmation PDF.';
    } finally {
      pdfParsing = false;
    }
  }

  /** Convert stored "YYYY-MM-DD HH:MM" (or ISO) string to HTML datetime-local "YYYY-MM-DDTHH:MM". */
  function toDateTimeLocal(value: string): string {
    const trimmed = value.trim();
    if (!trimmed) return '';
    const normalized = trimmed.includes('T') ? trimmed : trimmed.replace(' ', 'T');
    return normalized.slice(0, 16);
  }

  /** Convert HTML datetime-local "YYYY-MM-DDTHH:MM" back to "YYYY-MM-DD HH:MM" for storage/display. */
  function fromDateTimeLocal(value: string): string {
    const trimmed = value.trim();
    if (!trimmed) return '';
    return trimmed.replace('T', ' ').slice(0, 16);
  }

  let flightLookupAbort: AbortController | null = null;
  let flightLookupSeq = 0;

  function cancelPendingFlightLookup() {
    flightLookupSeq += 1;
    flightLookupAbort?.abort();
    flightLookupAbort = null;
    flightLookupLoading = false;
  }

  async function lookupFlightByCode(rawCode?: string) {
    const code = (rawCode ?? formVehicleNumber).trim();
    if (!code || (formType !== 'flight' && formType !== 'plane')) return;
    const seq = ++flightLookupSeq;
    flightLookupAbort?.abort();
    const controller = new AbortController();
    flightLookupAbort = controller;
    flightLookupLoading = true;
    flightLookupError = null;
    try {
      const params = new URLSearchParams({ code });
      const lookupDate = (formLookupDate || formDepartureTime).trim().slice(0, 10);
      if (/^\d{4}-\d{2}-\d{2}$/.test(lookupDate)) {
        params.set('date', lookupDate);
      }
      const res = await fetch(`/api/flights/lookup?${params.toString()}`, {
        signal: controller.signal,
      });
      if (seq !== flightLookupSeq) return;
      if (!res.ok) {
        flightLookupStatus = null;
        const errData = await res.json().catch(() => ({}));
        if (res.status === 429) {
          flightLookupError = tooManyRequestsMessage(parseRetryAfterSeconds(res, errData));
        } else if (res.status === 503) {
          flightLookupError = temporarilyUnavailableMessage(parseRetryAfterSeconds(res, errData));
        } else if (res.status === 404) {
          flightLookupError = 'Airline code not recognized — enter details manually below.';
        }
        return;
      }
      const data = await res.json();
      if (seq !== flightLookupSeq) return;
      formCarrier = data.airlineName || formCarrier;
      formVehicleNumber = data.flightNumber || formVehicleNumber;
      formOrigin = data.origin || formOrigin;
      formOriginName = data.originName || formOriginName;
      formDestination = data.destination || formDestination;
      formDestinationName = data.destinationName || formDestinationName;
      formDepartureTime = toDateTimeLocal(data.departureTime || '') || formDepartureTime;
      formArrivalTime = toDateTimeLocal(data.arrivalTime || '') || formArrivalTime;
      formOriginTz = data.originTimezone || '';
      formDestinationTz = data.destinationTimezone || '';
      formAircraftType = data.aircraftType || formAircraftType;
      formAircraftName = data.aircraftName || formAircraftName;
      if (data.departureTime) formLookupDate = data.departureTime.slice(0, 10);
      const depTz = data.originTimezone ? ` ${data.originTimezone}` : '';
      const arrTz = data.destinationTimezone ? ` ${data.destinationTimezone}` : '';
      const sourceNote = data.source ? ` · ${data.source}` : '';
      flightLookupStatus = `${data.origin} (${data.originCity}) → ${data.destination} (${data.destinationCity}) · ${data.departureTime}${depTz} – ${data.arrivalTime}${arrTz}${sourceNote}`;
    } catch (err) {
      if ((err as { name?: string })?.name === 'AbortError' || seq !== flightLookupSeq) return;
      flightLookupError = 'Unable to look up flight right now.';
    } finally {
      if (seq === flightLookupSeq) {
        flightLookupLoading = false;
      }
    }
  }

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
      void loadTrips();
    } catch (err) {
      console.error('[STUB] loadBookings failed:', err);
      reportClientError('client.load_bookings_failed', err);
      error = err instanceof Error ? err.message : 'Failed to fetch bookings';
    } finally {
      loading = false;
    }
  }

  async function loadTrips() {
    if (!authState.user) {
      tripsList = [];
      unassignedBookings = [];
      return;
    }
    tripsLoading = true;
    try {
      const res = await fetch('/api/trips', { credentials: 'same-origin' });
      if (res.status === 401) {
        clearSessionUser();
        return;
      }
      if (!res.ok) return;
      const data = await res.json();
      tripsList = data.trips || [];
      unassignedBookings = data.unassigned || [];
    } catch (err) {
      reportClientError('client.load_trips_failed', err);
    } finally {
      tripsLoading = false;
    }
  }

  async function handleRegroupTrips() {
    try {
      const res = await fetch('/api/trips/regroup', { method: 'POST', credentials: 'same-origin' });
      if (!res.ok) throw new Error('Regroup failed');
      const data = await res.json();
      tripsList = data.trips || [];
      unassignedBookings = data.unassigned || [];
      showToast('Unlocked trips regrouped.');
    } catch (err) {
      reportClientError('client.regroup_trips_failed', err);
    }
  }

  async function handleToggleTripLock(trip: Trip) {
    try {
      const res = await fetch(`/api/trips/${trip.id}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ isLocked: !trip.isLocked }),
      });
      if (!res.ok) throw new Error('Failed to update lock');
      await loadTrips();
    } catch (err) {
      reportClientError('client.toggle_trip_lock_failed', err);
    }
  }

  async function handleSaveTripName(trip: Trip) {
    const trimmed = editingTripName.trim();
    if (!trimmed) {
      editingTripId = null;
      return;
    }
    try {
      const res = await fetch(`/api/trips/${trip.id}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ name: trimmed, isLocked: true }),
      });
      if (!res.ok) throw new Error('Failed to rename trip');
      editingTripId = null;
      await loadTrips();
      showToast('Trip renamed and locked.');
    } catch (err) {
      reportClientError('client.rename_trip_failed', err);
    }
  }

  async function handleSplitBooking(tripId: string, bookingId: string) {
    try {
      const res = await fetch(`/api/trips/${tripId}/split`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ bookingIds: [bookingId] }),
      });
      if (!res.ok) throw new Error('Failed to split trip');
      const data = await res.json();
      tripsList = data.trips || [];
      unassignedBookings = data.unassigned || [];
      showToast('Booking split into a new locked trip.');
    } catch (err) {
      reportClientError('client.split_trip_failed', err);
    }
  }

  async function handleMergeTrip(targetId: string, sourceTripId: string) {
    if (!sourceTripId) return;
    try {
      const res = await fetch(`/api/trips/${targetId}/merge`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ sourceTripId }),
      });
      if (!res.ok) throw new Error('Failed to merge trips');
      const data = await res.json();
      tripsList = data.trips || [];
      unassignedBookings = data.unassigned || [];
      showToast('Trips merged and locked.');
    } catch (err) {
      reportClientError('client.merge_trips_failed', err);
    }
  }

  async function handleMarkNightCovered(tripId: string, date: string) {
    try {
      const res = await fetch(`/api/trips/${tripId}/covered-nights`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ date }),
      });
      if (!res.ok) throw new Error('Failed to mark night covered');
      await loadTrips();
      showToast(`Marked night of ${date} as covered.`);
    } catch (err) {
      reportClientError('client.mark_night_covered_failed', err);
    }
  }

  async function handleUnmarkNightCovered(tripId: string, date: string) {
    try {
      const res = await fetch(`/api/trips/${tripId}/covered-nights/${encodeURIComponent(date)}`, {
        method: 'DELETE',
        credentials: 'same-origin',
      });
      if (!res.ok) throw new Error('Failed to remove covered night');
      await loadTrips();
    } catch (err) {
      reportClientError('client.unmark_night_covered_failed', err);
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

      const isFlight = formType === 'flight' || formType === 'plane';
      const depTimeStr = fromDateTimeLocal(formDepartureTime) || new Date().toISOString().slice(0, 16).replace('T', ' ');
      const arrTimeStr = fromDateTimeLocal(formArrivalTime) || new Date(Date.now() + 4 * 3600000).toISOString().slice(0, 16).replace('T', ' ');

      const segments: BookingSegment[] = isFlight && formTripType !== 'oneway' && extraLegs.length > 0
        ? [
            {
              segmentIndex: 0,
              carrier: formCarrier || defaultCarrier,
              vehicleNumber: formVehicleNumber || defaultVehicle,
              origin: formOrigin.toUpperCase() || 'JFK',
              originName: formOriginName || formOrigin || 'Departure Airport',
              destination: formDestination.toUpperCase() || 'BOS',
              destinationName: formDestinationName || formDestination || 'Arrival Airport',
              departureTime: depTimeStr,
              arrivalTime: arrTimeStr,
              departureTz: formDepartureTz.trim() || undefined,
              arrivalTz: formArrivalTz.trim() || undefined,
              seat: formSeat || '12A',
              cabinClass: formCabinClass || 'Economy',
              bookingClass: formBookingClass.trim(),
              aircraftType: formAircraftType.trim(),
              aircraftName: formAircraftName.trim(),
            },
            ...extraLegs.map((leg, i) => ({
              segmentIndex: i + 1,
              carrier: leg.carrier || formCarrier || defaultCarrier,
              vehicleNumber: leg.vehicleNumber || defaultVehicle,
              origin: leg.origin.toUpperCase() || formDestination.toUpperCase() || 'BOS',
              originName: leg.originName || leg.origin || 'Departure Airport',
              destination: leg.destination.toUpperCase() || formOrigin.toUpperCase() || 'JFK',
              destinationName: leg.destinationName || leg.destination || 'Arrival Airport',
              departureTime: fromDateTimeLocal(leg.departureTime) || arrTimeStr,
              arrivalTime: fromDateTimeLocal(leg.arrivalTime) || arrTimeStr,
              departureTz: leg.departureTz?.trim() || undefined,
              arrivalTz: leg.arrivalTz?.trim() || undefined,
              seat: leg.seat || formSeat || '12A',
              cabinClass: leg.cabinClass || formCabinClass || 'Economy',
              bookingClass: leg.bookingClass.trim() || formBookingClass.trim(),
              aircraftType: leg.aircraftType || formAircraftType.trim(),
              aircraftName: leg.aircraftName || formAircraftName.trim(),
            })),
          ]
        : [];

      const payload: Partial<Booking> = {
        type: formType,
        tripType: isFlight ? formTripType : 'oneway',
        confirmationCode: formConfirmation || `${formType.toUpperCase().slice(0, 2)}-${Math.floor(10000 + Math.random() * 90000)}`,
        carrier: formCarrier || defaultCarrier,
        vehicleNumber: formVehicleNumber || defaultVehicle,
        origin: formOrigin.toUpperCase() || (isLodging ? 'TYO' : 'JFK'),
        originName: formOriginName || formOrigin || (isLodging ? 'Destination City' : 'Departure Station'),
        destination: formDestination.toUpperCase() || (isLodging ? 'PROP' : 'BOS'),
        destinationName: formDestinationName || formDestination || (isLodging ? 'Property Location' : 'Arrival Station'),
        departureTime: depTimeStr,
        arrivalTime: arrTimeStr,
        departureTz: formDepartureTz.trim() || undefined,
        arrivalTz: formArrivalTz.trim() || undefined,
        seat: formSeat || (isLodging ? 'Room / Unit' : '12A'),
        cabinClass: formCabinClass || (isLodging ? 'Standard Room' : 'Economy'),
        bookingClass: formBookingClass.trim(),
        loyaltyOverride: formLoyaltyOverride,
        paymentCard: formPaymentCard,
        aircraftType: formAircraftType.trim(),
        aircraftName: formAircraftName.trim(),
        segments,
        passengerName: formPassengerName,
        price: Number(formPrice) || 120,
        currency: 'USD',
        status: formStatus,
        notes: formNotes,
        confirmationPdfKey: formConfirmationPdfKey,
        confirmationPdfName: formConfirmationPdfName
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
      reportClientError('client.save_booking_failed', err);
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
      if (selectedBookingId === id) {
        selectedBookingId = null;
      }
      void loadTrips();
      showToast(`Reservation ${confirmationCode} cancelled.`);
    } catch (err) {
      console.error('[STUB] handleDeleteBooking failed:', err);
      reportClientError('client.delete_booking_failed', err);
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
      void loadTrips();
      showToast(`Booking status changed to ${newStatus}`);
    } catch (err) {
      console.error('[STUB] status update failed:', err);
      reportClientError('client.update_booking_status_failed', err);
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
    formTripType = 'oneway';
    formLookupDate = '';
    extraLegs = [];
    stashedExtraLegs = [];
    formConfirmation = '';
    formCarrier = '';
    formVehicleNumber = '';
    formOrigin = '';
    formOriginName = '';
    formDestination = '';
    formDestinationName = '';
    formDepartureTime = '';
    formArrivalTime = '';
    formOriginTz = '';
    formDestinationTz = '';
    formDepartureTz = '';
    formArrivalTz = '';
    formSeat = '';
    formCabinClass = 'Economy';
    formBookingClass = '';
    formLoyaltyOverride = '';
    formPaymentCard = '';
    formAircraftType = '';
    formAircraftName = '';
    previewBenefits = null;
    formPassengerName = authState.user?.name || 'Alex Rivers';
    formPrice = 120;
    formStatus = 'upcoming';
    formNotes = '';
    formConfirmationPdfKey = '';
    formConfirmationPdfName = '';
    pdfSelectedFile = null;
    pdfStatus = null;
    pdfError = null;
    flightLookupStatus = null;
    flightLookupError = null;
    showModal = true;
  }

  function openEditModal(booking: Booking) {
    selectedBookingId = null;
    modalMode = 'edit';
    editingId = booking.id;
    formType = booking.type;
    formTripType = booking.tripType || 'oneway';
    formConfirmation = booking.confirmationCode;

    const firstSeg = booking.segments && booking.segments.length > 0 ? booking.segments[0] : null;
    formCarrier = firstSeg?.carrier || booking.carrier;
    formVehicleNumber = firstSeg?.vehicleNumber || booking.vehicleNumber;
    formOrigin = firstSeg?.origin || booking.origin;
    formOriginName = firstSeg?.originName || booking.originName;
    formDestination = firstSeg?.destination || booking.destination;
    formDestinationName = firstSeg?.destinationName || booking.destinationName;
    formDepartureTime = toDateTimeLocal(firstSeg?.departureTime || booking.departureTime);
    formArrivalTime = toDateTimeLocal(firstSeg?.arrivalTime || booking.arrivalTime);
    formOriginTz = booking.segmentTimezones?.[0]?.originTimezone || booking.originTimezone || '';
    formDestinationTz = booking.segmentTimezones?.[0]?.destinationTimezone || booking.destinationTimezone || '';
    formDepartureTz = firstSeg?.departureTz || booking.departureTz || '';
    formArrivalTz = firstSeg?.arrivalTz || booking.arrivalTz || '';
    const depForLookup = firstSeg?.departureTime || booking.departureTime;
    formLookupDate = depForLookup ? depForLookup.slice(0, 10) : '';
    formSeat = firstSeg?.seat || booking.seat;
    formCabinClass = firstSeg?.cabinClass || booking.cabinClass;
    formBookingClass = firstSeg?.bookingClass || booking.bookingClass || '';
    formLoyaltyOverride = booking.loyaltyOverride || '';
    formPaymentCard = booking.paymentCard || '';
    formAircraftType = firstSeg?.aircraftType || booking.aircraftType || '';
    formAircraftName = firstSeg?.aircraftName || booking.aircraftName || '';
    previewBenefits = booking.benefits || null;
    stashedExtraLegs = [];
    extraLegs = (booking.segments && booking.segments.length > 1)
      ? booking.segments.slice(1).map((seg, i) =>
          segmentToExtraLegDraft(seg, booking.segmentTimezones?.[i + 1])
        )
      : (formTripType === 'roundtrip'
          ? [createEmptyLeg(formDestination, formOrigin)]
          : []);
    formPassengerName = booking.passengerName;
    formPrice = booking.price;
    formStatus = booking.status;
    formNotes = booking.notes;
    formConfirmationPdfKey = booking.confirmationPdfKey || '';
    formConfirmationPdfName = booking.confirmationPdfName || '';
    pdfSelectedFile = null;
    pdfStatus = null;
    pdfError = null;
    flightLookupStatus = null;
    flightLookupError = null;
    showModal = true;
  }

  function showToast(msg: string) {
    toastMessage = msg;
    setTimeout(() => {
      if (toastMessage === msg) toastMessage = null;
    }, 4000);
  }

  function formatWallClock(utcIso?: string, localFallback?: string, ianaTz?: string): string {
    if (utcIso && ianaTz) {
      try {
        const dt = new Date(utcIso);
        if (!Number.isNaN(dt.getTime())) {
          const parts = new Intl.DateTimeFormat('en-US', {
            timeZone: ianaTz,
            month: 'short',
            day: 'numeric',
            hour: 'numeric',
            minute: '2-digit',
            hour12: true,
          }).formatToParts(dt);
          const get = (t: string) => parts.find((p) => p.type === t)?.value || '';
          const dayPeriod = get('dayPeriod').toLowerCase();
          return `${get('hour')}:${get('minute')}${dayPeriod} ${get('month')} ${get('day')}`;
        }
      } catch {
        // Fallback to local wall-clock string if timezone is unrecognized
      }
    }
    return localFallback || '';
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

  async function loadLoyaltyData() {
    try {
      const [progRes, userRes, catRes, cardRes] = await Promise.all([
        fetch('/api/loyalty/programs'),
        fetch('/api/profile/loyalty', { credentials: 'same-origin' }),
        fetch('/api/cards/catalog'),
        fetch('/api/profile/cards', { credentials: 'same-origin' }),
      ]);
      if (progRes.ok) {
        loyaltyPrograms = (await progRes.json()).programs || [];
      }
      if (userRes.ok) {
        userLoyalty = (await userRes.json()).statuses || [];
      }
      if (catRes.ok) {
        cardCatalog = (await catRes.json()).cards || [];
      }
      if (cardRes.ok) {
        userCards = (await cardRes.json()).cards || [];
      }
    } catch {
      // Non-fatal: profile metadata stays empty
    }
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

  const defaultCardName = $derived(
    userCards.find((c) => c.isDefault)?.cardName || userCards[0]?.cardName || ''
  );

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
        loadLoyaltyData();
      }
    } else {
      lastLoadedUserId = null;
      bookings = [];
      userLoyalty = [];
      loading = false;
    }
  });

  // Live benefits preview in the Add/Edit Flight modal
  $effect(() => {
    if (!showModal || !authState.user || (formType !== 'flight' && formType !== 'plane')) {
      previewBenefits = null;
      return;
    }
    const carrier = formCarrier.trim();
    const vehicleNumber = formVehicleNumber.trim();
    if (!carrier && !vehicleNumber) {
      previewBenefits = null;
      return;
    }
    const params = new URLSearchParams({
      carrier,
      vehicleNumber,
      cabinClass: formCabinClass,
      bookingClass: formBookingClass,
      loyaltyOverride: formLoyaltyOverride,
    });
    const controller = new AbortController();
    fetch(`/api/bookings/benefits?${params.toString()}`, {
      credentials: 'same-origin',
      signal: controller.signal,
    })
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (data?.benefits) previewBenefits = data.benefits;
      })
      .catch(() => {});
    return () => controller.abort();
  });
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape' && selectedBooking && !showModal) {
      closeBookingDetails();
    }
  }}
/>

<svelte:head>
  <title>Manage Bookings — Travel App</title>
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
        <a href="/">← Back to Trip Solver</a>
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
        <div class="view-switcher" role="tablist" aria-label="View mode">
          <button
            type="button"
            role="tab"
            aria-selected={activeView === 'bookings'}
            class="view-tab"
            class:active={activeView === 'bookings'}
            onclick={() => { activeView = 'bookings'; }}
          >
            All Bookings ({bookings.length})
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeView === 'trips'}
            class="view-tab"
            class:active={activeView === 'trips'}
            onclick={() => { activeView = 'trips'; void loadTrips(); }}
          >
            Trips &amp; Timeline ({tripsList.length})
          </button>
        </div>
        <a href="/profile" class="action-btn-secondary">
          🪪 Profile &amp; Cards{userLoyalty.length + userCards.length > 0 ? ` (${userLoyalty.length + userCards.length})` : ''}
        </a>
        <button class="action-btn-secondary future-feature-btn" disabled title="Future feature">
          📧 Auto-Sync Email · Future feature
        </button>
        <button class="action-btn-secondary future-feature-btn" disabled title="Future feature">
          📅 Export to Calendar · Future feature
        </button>
        <button class="action-btn-primary" onclick={openCreateModal}>
          + Add Reservation
        </button>
      </div>
    </div>
  </header>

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

      {#if activeView === 'trips'}
        <div class="trips-toolbar">
          <div>
            <h2 class="trips-section-title">Grouped Trips &amp; Day-by-Day Timelines</h2>
            <p class="trips-section-sub">Clustered by metro area and 7-day gap. Locked trips preserve manual edits.</p>
          </div>
          <button type="button" class="action-btn-secondary" onclick={handleRegroupTrips}>
            ↻ Regroup Unlocked
          </button>
        </div>

        {#if tripsLoading && tripsList.length === 0}
          <div class="loading-state">
            <div class="spinner"></div>
            <p>Building trip timelines…</p>
          </div>
        {:else if tripsList.length === 0}
          <div class="empty-state">
            <span class="empty-icon">🗺️</span>
            <h2>No active trips yet</h2>
            <p>Add non-cancelled flights, rail, buses, or lodging to see grouped timelines.</p>
            <button class="action-btn-primary" onclick={openCreateModal}>
              + Add Reservation
            </button>
          </div>
        {:else}
          <div class="trips-stack">
            {#each tripsList as trip (trip.id)}
              <article class="trip-card" data-testid="trip-card">
                <div class="trip-card-header">
                  <div class="trip-title-group">
                    {#if editingTripId === trip.id}
                      <form
                        class="trip-rename-form"
                        onsubmit={(e) => { e.preventDefault(); handleSaveTripName(trip); }}
                      >
                        <input
                          type="text"
                          class="modal-input trip-rename-input"
                          bind:value={editingTripName}
                          aria-label="Trip name"
                        />
                        <button type="submit" class="btn-small-action">Save</button>
                        <button type="button" class="btn-small-action" onclick={() => { editingTripId = null; }}>Cancel</button>
                      </form>
                    {:else}
                      <h3 class="trip-name">{trip.name}</h3>
                      <button
                        type="button"
                        class="btn-small-action"
                        onclick={() => { editingTripId = trip.id; editingTripName = trip.name; }}
                      >
                        Rename
                      </button>
                    {/if}
                    <span class="trip-lock-badge" class:locked={trip.isLocked}>
                      {trip.isLocked ? '🔒 Locked' : 'Auto-grouped'}
                    </span>
                  </div>

                  <div class="trip-header-actions">
                    <button
                      type="button"
                      class="btn-small-action"
                      onclick={() => handleToggleTripLock(trip)}
                    >
                      {trip.isLocked ? 'Unlock' : 'Lock Trip'}
                    </button>
                    {#if tripsList.length > 1}
                      <select
                        class="trip-merge-select"
                        aria-label="Merge another trip into this trip"
                        onchange={(e) => {
                          const val = (e.currentTarget as HTMLSelectElement).value;
                          if (val) {
                            handleMergeTrip(trip.id, val);
                            (e.currentTarget as HTMLSelectElement).value = '';
                          }
                        }}
                      >
                        <option value="">Merge trip…</option>
                        {#each tripsList.filter((other) => other.id !== trip.id) as other}
                          <option value={other.id}>{other.name}</option>
                        {/each}
                      </select>
                    {/if}
                  </div>
                </div>

                {#if trip.timeline?.alerts && trip.timeline.alerts.length > 0}
                  <div class="timeline-alerts">
                    {#each trip.timeline.alerts as alert (alert.id)}
                      <div class="timeline-alert alert-{alert.severity}" role="status">
                        <div class="alert-text">
                          <strong>{alert.title}:</strong> {alert.message}
                        </div>
                        {#if alert.code === 'uncovered_night' && alert.date}
                          <button
                            type="button"
                            class="btn-dismiss-night"
                            onclick={() => handleMarkNightCovered(trip.id, alert.date!)}
                          >
                            Dismiss / mark night covered
                          </button>
                        {/if}
                      </div>
                    {/each}
                  </div>
                {/if}

                {#if trip.coveredNights && trip.coveredNights.length > 0}
                  <div class="covered-nights-row">
                    <span class="covered-label">Covered nights (other lodging):</span>
                    {#each trip.coveredNights as night}
                      <span class="covered-pill">
                        {night}
                        <button
                          type="button"
                          class="covered-remove"
                          title="Undo covered night"
                          onclick={() => handleUnmarkNightCovered(trip.id, night)}
                        >
                          ✕
                        </button>
                      </span>
                    {/each}
                  </div>
                {/if}

                <div class="timeline-days">
                  {#each trip.timeline?.days || [] as day (day.date)}
                    <div class="timeline-day">
                      <div class="timeline-day-label">{day.label}</div>
                      <div class="timeline-day-items">
                        {#each day.items as item (item.id)}
                          {#if item.metroTransfer}
                            <div class="metro-transfer-badge" class:tight={item.metroTransfer.isTight}>
                              🚆 Metro transfer: {item.metroTransfer.fromCode} → {item.metroTransfer.toCode} ({item.metroTransfer.cityCode}) · {item.metroTransfer.transferMinutes}m
                            </div>
                          {/if}
                          <div class="timeline-item-row">
                            <span class="timeline-icon">{getModeIcon(item.bookingType)}</span>
                            <div class="timeline-item-main">
                              <div class="timeline-item-title">
                                <strong>{item.carrier}</strong>
                                {#if item.vehicleNumber}
                                  <span class="timeline-veh">{item.vehicleNumber}</span>
                                {/if}
                                <span class="timeline-route">
                                  {#if item.kind === 'lodging'}
                                    {item.destinationName || item.destination}
                                  {:else}
                                    {item.origin} → {item.destination}
                                  {/if}
                                </span>
                              </div>
                              <div class="timeline-item-times">
                                {item.startLocal}{item.startShortTz ? ` ${item.startShortTz}` : ''}
                                →
                                {item.endLocal}{item.endShortTz ? ` ${item.endShortTz}` : ''}
                                · PNR {item.confirmationCode}
                              </div>
                            </div>
                            {#if (trip.bookings?.length || 0) > 1}
                              <button
                                type="button"
                                class="btn-small-action"
                                onclick={() => handleSplitBooking(trip.id, item.bookingId)}
                              >
                                Split out
                              </button>
                            {/if}
                          </div>
                        {/each}
                      </div>
                    </div>
                  {/each}
                </div>
              </article>
            {/each}
          </div>
        {/if}

        {#if unassignedBookings.length > 0}
          <div class="unassigned-note">
            {unassignedBookings.length} cancelled or unscheduled booking(s) excluded from active trips.
          </div>
        {/if}
      {:else if loading}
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
            {@const isSelected = selectedBookingId === b.id}
            {@const summaryMeta = summaryDisplayFields(b)}
            <div class="booking-card" class:cancelled-card={b.status === 'cancelled'} class:selected-card={isSelected}>
              <!-- Summary (click to open details drawer/sheet) -->
              <div
                class="card-summary"
                role="button"
                tabindex="0"
                aria-haspopup="dialog"
                aria-expanded={isSelected}
                onclick={() => openBookingDetails(b.id)}
                onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openBookingDetails(b.id); } }}
              >
                <!-- Card Header -->
                <div class="card-header">
                  <div class="header-left">
                    <span class="mode-icon">
                      {#if b.carrierMeta?.logoUrl && !failedLogos[b.id]}
                        <img
                          src={b.carrierMeta.logoUrl}
                          alt={b.carrier}
                          class="carrier-logo"
                          onerror={() => { failedLogos = { ...failedLogos, [b.id]: true }; }}
                        />
                      {:else}
                        {getModeIcon(b.type)}
                      {/if}
                    </span>
                    <div>
                      <h3 class="carrier-title">{bookingCardTitle(b)}</h3>
                      <p class="carrier-subtitle">{b.carrier} · {b.vehicleNumber}</p>
                    </div>
                  </div>

                  <div class="header-right">
                    {#if b.tripType === 'roundtrip'}
                      <span class="trip-type-pill">Round-trip</span>
                    {:else if b.tripType === 'multicity'}
                      <span class="trip-type-pill">Multi-city ({b.segments?.length || 2} legs)</span>
                    {/if}
                    <span class="status-badge status-{b.status}">
                      {b.status}
                    </span>
                    <button
                      type="button"
                      class="pnr-badge"
                      onclick={(e) => { e.stopPropagation(); handleCopyConfirmation(b.confirmationCode); }}
                      title="Click to copy PNR"
                    >
                      <span>PNR: {b.confirmationCode}</span>
                      <span class="copy-hint">📋</span>
                    </button>
                    <span class="expand-indicator" aria-hidden="true">›</span>
                  </div>
                </div>

                <!-- Journey Details Row -->
                <div class="journey-row">
                  <div class="station-block">
                    <span class="station-code">{b.origin}</span>
                    <span class="station-name">{b.originName}</span>
                    <span class="journey-time">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Check-in: ' : 'Dep: '}{summaryMeta.depText}</span>
                  </div>

                  <div class="journey-arrow">
                    <span class="arrow-line">{b.tripType === 'roundtrip' ? '⇄' : '➔'}</span>
                  </div>

                  <div class="station-block dest-align">
                    <span class="station-code">{b.destination}</span>
                    <span class="station-name">{b.destinationName}</span>
                    <span class="journey-time">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Check-out: ' : 'Arr: '}{summaryMeta.arrText}</span>
                  </div>
                </div>

                {#if summaryMeta.returnSeg}
                  <div class="roundtrip-return-line">
                    <span class="return-pill">Return</span>
                    <span>{summaryMeta.returnSeg.vehicleNumber || summaryMeta.returnSeg.carrier} · {summaryMeta.returnSeg.origin} → {summaryMeta.returnSeg.destination}</span>
                    <span class="return-times">{summaryMeta.returnText}</span>
                  </div>
                {/if}
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  </section>

  <!-- Booking Details Drawer (desktop right slide-in) / Sheet (mobile bottom slide-in) -->
  {#if selectedBooking}
    {@const b = selectedBooking}
    {@const drawerMeta = summaryDisplayFields(b)}
    {@const seatMapItems = seatMapItemsFor(b)}
    <div
      class="booking-drawer-backdrop"
      role="presentation"
      onclick={(e) => { if (e.target === e.currentTarget) closeBookingDetails(); }}
    >
      <div
        class="booking-drawer"
        role="dialog"
        aria-modal="true"
        aria-labelledby="booking-drawer-title"
        tabindex="-1"
      >
        <div class="sheet-handle-row" aria-hidden="true">
          <span class="sheet-handle"></span>
        </div>

        <div class="drawer-header">
          <div class="drawer-header-main">
            <div class="header-left">
              <span class="mode-icon">
                {#if b.carrierMeta?.logoUrl && !failedLogos[b.id]}
                  <img
                    src={b.carrierMeta.logoUrl}
                    alt={b.carrier}
                    class="carrier-logo"
                    onerror={() => { failedLogos = { ...failedLogos, [b.id]: true }; }}
                  />
                {:else}
                  {getModeIcon(b.type)}
                {/if}
              </span>
              <div>
                <h2 id="booking-drawer-title" class="drawer-title">{bookingCardTitle(b)}</h2>
                <p class="carrier-subtitle">{b.carrier} · {b.vehicleNumber}</p>
                <div class="drawer-badges">
                  {#if b.tripType === 'roundtrip'}
                    <span class="trip-type-pill">Round-trip</span>
                  {:else if b.tripType === 'multicity'}
                    <span class="trip-type-pill">Multi-city ({b.segments?.length || 2} legs)</span>
                  {/if}
                  <span class="status-badge status-{b.status}">
                    {b.status}
                  </span>
                  <button
                    type="button"
                    class="pnr-badge"
                    onclick={() => handleCopyConfirmation(b.confirmationCode)}
                    title="Click to copy PNR"
                  >
                    <span>PNR: {b.confirmationCode}</span>
                    <span class="copy-hint">📋</span>
                  </button>
                </div>
              </div>
            </div>
            <button
              type="button"
              class="close-btn drawer-close-btn"
              aria-label="Close booking details"
              onclick={closeBookingDetails}
            >
              ✕
            </button>
          </div>

          <div class="journey-row drawer-journey">
            <div class="station-block">
              <span class="station-code">{b.origin}</span>
              <span class="station-name">{b.originName}</span>
              <span class="journey-time">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Check-in: ' : 'Dep: '}{drawerMeta.depText}</span>
            </div>

            <div class="journey-arrow">
              <span class="arrow-line">{b.tripType === 'roundtrip' ? '⇄' : '➔'}</span>
            </div>

            <div class="station-block dest-align">
              <span class="station-code">{b.destination}</span>
              <span class="station-name">{b.destinationName}</span>
              <span class="journey-time">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Check-out: ' : 'Arr: '}{drawerMeta.arrText}</span>
            </div>
          </div>

          {#if drawerMeta.returnSeg}
            <div class="roundtrip-return-line drawer-return-line">
              <span class="return-pill">Return</span>
              <span>{drawerMeta.returnSeg.vehicleNumber || drawerMeta.returnSeg.carrier} · {drawerMeta.returnSeg.origin} → {drawerMeta.returnSeg.destination}</span>
              <span class="return-times">{drawerMeta.returnText}</span>
            </div>
          {/if}
        </div>

        <div class="drawer-body">
          <div class="card-details">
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
                <span class="meta-label">{b.type === 'hotel' || b.type === 'airbnb' || b.type === 'homestay' ? 'Lodging Type' : 'Cabin / Class'}</span>
                <span class="meta-val">{b.cabinClass || 'Standard'}{b.bookingClass ? ` (${b.bookingClass})` : ''}</span>
              </div>
              <div class="meta-item">
                <span class="meta-label">Price Paid</span>
                <span class="meta-val price-val">${b.price.toFixed(2)}</span>
              </div>
            </div>

            {#if b.segments && b.segments.length > 1}
              <div class="itinerary-legs">
                <span class="benefits-title">Itinerary Legs ({b.segments.length})</span>
                {#each b.segments as seg, idx}
                  <div class="itinerary-leg-row">
                    <span class="leg-badge">Leg {idx + 1}</span>
                    <strong>{seg.vehicleNumber || seg.carrier}</strong>
                    <span>{seg.origin} → {seg.destination}</span>
                    <span class="leg-times">{formatWallClock(seg.departureUtc, seg.departureTime, seg.departureTz)}{b.segmentTimezones?.[idx]?.originTimezone ? ` ${b.segmentTimezones[idx].originTimezone}` : ''} – {formatWallClock(seg.arrivalUtc, seg.arrivalTime, seg.arrivalTz)}{b.segmentTimezones?.[idx]?.destinationTimezone ? ` ${b.segmentTimezones[idx].destinationTimezone}` : ''}</span>
                    {#if b.segmentBenefits?.[idx]?.matchedAirlineCode}
                      <span class="benefits-badge">
                        {b.segmentBenefits[idx].matchedAirlineCode} {b.segmentBenefits[idx].matchedTier}
                      </span>
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}

            {#if b.benefits}
              <div class="benefits-box">
                <div class="benefits-header">
                  <span class="benefits-title">Included Benefits</span>
                  {#if b.benefits.matchedAirlineCode}
                    <span class="benefits-badge">
                      {b.benefits.matchedAirlineCode} {b.benefits.matchedTier}
                      {#if b.benefits.allianceTier}
                        · {formatAllianceTier(b.benefits.allianceTier)}
                      {/if}
                    </span>
                  {:else}
                    <span class="benefits-badge muted">Fare rules only</span>
                  {/if}
                </div>
                <div class="benefits-pills">
                  {#each b.benefits.highlights as item}
                    <span class="benefit-pill">✓ {item}</span>
                  {/each}
                </div>
              </div>
            {/if}

            {#if b.rewards}
              <div class="benefits-box">
                <div class="benefits-header">
                  <span class="benefits-title">Estimated Rewards</span>
                  <span class="benefits-badge muted">Estimated</span>
                </div>
                <div class="benefits-pills">
                  {#if b.rewards.cardPoints}
                    <span class="benefit-pill">
                      💳 +{b.rewards.cardPoints.toLocaleString()} {b.rewards.cardCurrency}
                      {#if b.rewards.cardValueUsd} (~${b.rewards.cardValueUsd.toFixed(2)}){/if}
                    </span>
                  {/if}
                  {#if b.rewards.airlineMiles}
                    <span class="benefit-pill">
                      ✈️ +{b.rewards.airlineMiles.toLocaleString()} {b.rewards.airlineCurrency}
                    </span>
                  {/if}
                  {#if b.rewards.tierPoints}
                    <span class="benefit-pill">
                      🏅 +{b.rewards.tierPoints.toLocaleString()} {b.rewards.tierPointsLabel}
                    </span>
                  {/if}
                </div>
                {#if b.rewards.cardProtections && b.rewards.cardProtections.length > 0}
                  <div class="rewards-protections">
                    {b.rewards.cardName}: {b.rewards.cardProtections.join(' · ')}
                  </div>
                {/if}
              </div>
            {/if}

            {#if seatMapItems.length > 0}
              <SeatMap items={seatMapItems} />
            {:else if b.carrierMeta?.aeroLopaUrl}
              <div class="aerolopa-fallback-row">
                <a href={b.carrierMeta.aeroLopaUrl} target="_blank" rel="noopener noreferrer" class="aerolopa-fallback-link">
                  🪑 View {b.carrier} Seat Maps on AeroLOPA ↗
                </a>
              </div>
            {/if}

            <!-- Notes Snippet -->
            {#if b.notes}
              <div class="notes-snippet">
                📝 {b.notes}
              </div>
            {/if}

            <!-- Actions Toolbar -->
            <div class="card-actions">
              <div class="status-toggle-group">
                <span class="action-label">Status:</span>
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
                {#if b.carrierMeta?.manageBookingUrl}
                  <a
                    href={b.carrierMeta.manageBookingUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="btn-manage"
                    onclick={() => {
                      navigator.clipboard?.writeText(b.confirmationCode);
                      showToast(`Copied PNR ${b.confirmationCode} — opening ${b.carrier}`);
                    }}
                  >
                    Manage Booking ↗
                  </a>
                {/if}
                {#if b.confirmationPdfKey}
                  <a
                    href={`/api/bookings/${b.id}/confirmation-pdf`}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="btn-subtle"
                    style="text-decoration: none;"
                    title={b.confirmationPdfName || 'View confirmation PDF'}
                  >
                    📄 Confirmation PDF ↗
                  </a>
                {/if}
                <button class="btn-subtle" onclick={() => openEditModal(b)}>
                  Edit
                </button>
                <button class="btn-danger" onclick={() => handleDeleteBooking(b.id, b.confirmationCode)}>
                  Delete
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  {/if}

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
          <h2>{modalMode === 'create' ? '+ Add Travel Reservation' : 'Edit Reservation'}</h2>
          <button class="close-btn" onclick={() => showModal = false}>✕</button>
        </div>

        <form class="modal-form" onsubmit={(e) => { e.preventDefault(); handleSaveBooking(); }}>
          <!-- Confirmation PDF Import Box (LLM / Built-in Parser + R2/MinIO Storage) -->
          <div class="pdf-import-box">
            <div class="pdf-import-header">
              <span class="label-text">📄 Import from Confirmation PDF</span>
              <span class="lookup-hint">Upload an airline/hotel confirmation PDF to auto-fill or create the trip</span>
            </div>
            <div class="pdf-import-controls">
              <input
                type="file"
                accept="application/pdf,.pdf"
                onchange={handlePDFFileChange}
                class="pdf-file-input"
                aria-label="Upload confirmation PDF"
              />
              <div class="pdf-import-buttons">
                <button
                  type="button"
                  class="btn-pdf-autofill"
                  disabled={!pdfSelectedFile || pdfParsing}
                  onclick={() => handleParseConfirmationPDF(false)}
                >
                  {pdfParsing ? 'Parsing…' : '✨ Parse & Autofill'}
                </button>
                {#if modalMode === 'create'}
                  <button
                    type="button"
                    class="btn-pdf-create"
                    disabled={!pdfSelectedFile || pdfParsing}
                    onclick={() => handleParseConfirmationPDF(true)}
                  >
                    {pdfParsing ? 'Saving…' : 'Quick Create'}
                  </button>
                {/if}
              </div>
            </div>
            {#if pdfStatus}
              <p class="pdf-status-ok">✓ {pdfStatus}</p>
            {/if}
            {#if pdfError}
              <p class="pdf-status-err">⚠️ {pdfError}</p>
            {/if}
          </div>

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

          {#if formType === 'flight' || formType === 'plane'}
            <div class="trip-type-toggle" role="group" aria-label="Trip type">
              <button type="button" class="trip-type-btn" class:active={formTripType === 'oneway'} onclick={() => setTripType('oneway')}>
                One-way
              </button>
              <button type="button" class="trip-type-btn" class:active={formTripType === 'roundtrip'} onclick={() => setTripType('roundtrip')}>
                Round-trip
              </button>
              <button type="button" class="trip-type-btn" class:active={formTripType === 'multicity'} onclick={() => setTripType('multicity')}>
                Multi-city
              </button>
            </div>

            <!-- Outbound Flight (Leg 1) -->
            <div class="extra-leg-card leg-editor-card">
              <div class="extra-leg-header">
                <strong>{formTripType === 'oneway' ? 'Flight Details' : 'Outbound Flight (Leg 1)'}</strong>
                {#if formOrigin.trim() || formDestination.trim()}
                  <span class="leg-route-pill">{formOrigin.trim().toUpperCase() || '---'} → {formDestination.trim().toUpperCase() || '---'}</span>
                {/if}
              </div>

              <div class="flight-lookup-box">
                <div class="flight-lookup-header">
                  <span class="label-text">Airline / Flight Code</span>
                  <span class="lookup-hint">Enter e.g. <code>AA 2388</code> or <code>DL 112</code> + optional date to auto-fill route &amp; times</span>
                </div>
                <div class="flight-lookup-row">
                  <input
                    type="text"
                    bind:value={formVehicleNumber}
                    placeholder="e.g. DL 112, UA 450, BA 117, or DL"
                    class="modal-input"
                    onblur={(e) => {
                      const box = e.currentTarget.closest('.flight-lookup-box');
                      if (e.relatedTarget instanceof Node && box?.contains(e.relatedTarget)) return;
                      if (formVehicleNumber.trim() && !formOrigin.trim()) lookupFlightByCode();
                    }}
                    onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); lookupFlightByCode(); } }}
                  />
                  <input
                    type="date"
                    bind:value={formLookupDate}
                    class="modal-input lookup-date-input"
                    aria-label="Flight lookup date"
                    title="Optional flight date"
                  />
                  <button
                    type="button"
                    class="lookup-btn"
                    disabled={flightLookupLoading || !formVehicleNumber.trim()}
                    onclick={() => lookupFlightByCode()}
                  >
                    {flightLookupLoading ? 'Looking up…' : 'Auto-fill Flight'}
                  </button>
                </div>
                {#if flightLookupStatus}
                  <div class="lookup-status">✓ {flightLookupStatus}</div>
                {:else if flightLookupError}
                  <div class="lookup-error">{flightLookupError}</div>
                {/if}
              </div>

              <div class="form-row">
                <label class="form-group">
                  <span class="label-text">Carrier</span>
                  <input
                    type="text"
                    bind:value={formCarrier}
                    placeholder="e.g. Delta, Amtrak, FlixBus"
                    class="modal-input"
                    required
                  />
                </label>

                <label class="form-group">
                  <span class="label-text">Origin Code</span>
                  <input
                    type="text"
                    bind:value={formOrigin}
                    oninput={cancelPendingFlightLookup}
                    placeholder="e.g. JFK, NYP, BOS"
                    class="modal-input"
                    required
                  />
                </label>
              </div>

              <div class="form-row">
                <label class="form-group">
                  <span class="label-text">Destination Code</span>
                  <input
                    type="text"
                    bind:value={formDestination}
                    oninput={cancelPendingFlightLookup}
                    placeholder="e.g. LHR, WAS, MIA"
                    class="modal-input"
                    required
                  />
                </label>

                <label class="form-group">
                  <span class="label-text">Seat Assignment</span>
                  <input
                    type="text"
                    bind:value={formSeat}
                    placeholder="e.g. 14A, 11D"
                    class="modal-input"
                  />
                </label>
              </div>

              <div class="form-row">
                <label class="form-group">
                  <span class="label-text">Departure Date &amp; Time{formOriginTz ? ` (${formOriginTz})` : ''}</span>
                  <input type="datetime-local" name="departureTime" bind:value={formDepartureTime} class="modal-input" />
                </label>

                <label class="form-group">
                  <span class="label-text">Arrival Date &amp; Time{formDestinationTz ? ` (${formDestinationTz})` : ''}</span>
                  <input type="datetime-local" name="arrivalTime" bind:value={formArrivalTime} class="modal-input" />
                </label>
              </div>

              <details class="more-details">
                <summary>Airport Names &amp; Timezones (auto-resolved)</summary>
                <div class="more-details-body">
                  <div class="form-row">
                    <label class="form-group">
                      <span class="label-text">Origin Name</span>
                      <input
                        type="text"
                        bind:value={formOriginName}
                        placeholder="e.g. JFK Airport, O'Hare"
                        class="modal-input"
                      />
                    </label>
                    <label class="form-group">
                      <span class="label-text">Destination Name</span>
                      <input
                        type="text"
                        bind:value={formDestinationName}
                        placeholder="e.g. London Heathrow, LaGuardia"
                        class="modal-input"
                      />
                    </label>
                  </div>
                  <div class="form-row">
                    <label class="form-group">
                      <span class="label-text">Departure Timezone (IANA)</span>
                      <input
                        type="text"
                        list="iana-tz-options"
                        bind:value={formDepartureTz}
                        placeholder="Auto-resolved (e.g. America/New_York)"
                        class="modal-input"
                      />
                    </label>

                    <label class="form-group">
                      <span class="label-text">Arrival Timezone (IANA)</span>
                      <input
                        type="text"
                        list="iana-tz-options"
                        bind:value={formArrivalTz}
                        placeholder="Auto-resolved (e.g. Europe/London)"
                        class="modal-input"
                      />
                    </label>
                  </div>
                </div>
              </details>
            </div>

            <datalist id="iana-tz-options">
              <option value="America/New_York"></option>
              <option value="America/Chicago"></option>
              <option value="America/Denver"></option>
              <option value="America/Los_Angeles"></option>
              <option value="America/Toronto"></option>
              <option value="America/Vancouver"></option>
              <option value="Europe/London"></option>
              <option value="Europe/Paris"></option>
              <option value="Europe/Berlin"></option>
              <option value="Europe/Madrid"></option>
              <option value="Europe/Rome"></option>
              <option value="Asia/Tokyo"></option>
              <option value="Asia/Seoul"></option>
              <option value="Asia/Singapore"></option>
              <option value="Asia/Kolkata"></option>
              <option value="Australia/Sydney"></option>
            </datalist>

            <!-- Return Flight (Leg 2) / Extra Multi-city Legs directly below Leg 1 -->
            {#if formTripType !== 'oneway'}
              <div class="extra-legs-section">
                {#each extraLegs as leg, idx}
                  <div class="extra-leg-card">
                    <div class="extra-leg-header">
                      <div class="extra-leg-title-group">
                        <strong>{formTripType === 'roundtrip' ? 'Return Flight (Leg 2)' : `Flight Leg ${idx + 2}`}</strong>
                        {#if leg.origin.trim() || leg.destination.trim()}
                          <span class="leg-route-pill">{leg.origin.trim().toUpperCase() || '---'} → {leg.destination.trim().toUpperCase() || '---'}</span>
                        {/if}
                      </div>
                      <div class="extra-leg-header-actions">
                        {#if formTripType === 'roundtrip'}
                          <button type="button" class="btn-mirror-route" onclick={() => mirrorLeg1Route(idx)}>
                            ⇄ Mirror Leg 1 Route
                          </button>
                        {:else if formTripType === 'multicity' && extraLegs.length > 1}
                          <button type="button" class="btn-subtle btn-danger" onclick={() => { extraLegs = extraLegs.filter((_, i) => i !== idx); }}>
                            Remove
                          </button>
                        {/if}
                      </div>
                    </div>

                    <div class="flight-lookup-row">
                      <input
                        type="text"
                        bind:value={leg.vehicleNumber}
                        placeholder="Return Flight # (e.g. AA 2389)"
                        class="modal-input"
                      />
                      <input
                        type="date"
                        bind:value={leg.lookupDate}
                        class="modal-input lookup-date-input"
                        aria-label="Leg lookup date"
                        title="Optional flight date"
                      />
                      <button
                        type="button"
                        class="lookup-btn"
                        disabled={leg.lookupLoading || !leg.vehicleNumber.trim()}
                        onclick={() => lookupExtraLegFlight(idx)}
                      >
                        {leg.lookupLoading ? 'Looking up…' : 'Auto-fill'}
                      </button>
                    </div>
                    {#if leg.lookupStatus}
                      <div class="lookup-status">✓ {leg.lookupStatus}</div>
                    {:else if leg.lookupError}
                      <div class="lookup-error">{leg.lookupError}</div>
                    {/if}

                    <div class="form-row">
                      <label class="form-group">
                        <span class="label-text">Carrier</span>
                        <input type="text" bind:value={leg.carrier} placeholder="e.g. American Airlines" class="modal-input" />
                      </label>
                      <label class="form-group">
                        <span class="label-text">Origin Code</span>
                        <input type="text" bind:value={leg.origin} placeholder="e.g. ORD" class="modal-input" />
                      </label>
                    </div>

                    <div class="form-row">
                      <label class="form-group">
                        <span class="label-text">Destination Code</span>
                        <input type="text" bind:value={leg.destination} placeholder="e.g. LGA" class="modal-input" />
                      </label>
                      <label class="form-group">
                        <span class="label-text">Seat Assignment</span>
                        <input type="text" bind:value={leg.seat} placeholder="Same as Leg 1 or e.g. 12C" class="modal-input" />
                      </label>
                    </div>

                    <div class="form-row">
                      <label class="form-group">
                        <span class="label-text">Departure Date &amp; Time{leg.originTimezone ? ` (${leg.originTimezone})` : ''}</span>
                        <input type="datetime-local" bind:value={leg.departureTime} class="modal-input" />
                      </label>
                      <label class="form-group">
                        <span class="label-text">Arrival Date &amp; Time{leg.destinationTimezone ? ` (${leg.destinationTimezone})` : ''}</span>
                        <input type="datetime-local" bind:value={leg.arrivalTime} class="modal-input" />
                      </label>
                    </div>

                    <details class="more-details">
                      <summary>Leg {idx + 2} Airport Names, Timezones &amp; Fare Override</summary>
                      <div class="more-details-body">
                        <div class="form-row">
                          <label class="form-group">
                            <span class="label-text">Origin Name</span>
                            <input type="text" bind:value={leg.originName} placeholder="Optional airport name" class="modal-input" />
                          </label>
                          <label class="form-group">
                            <span class="label-text">Destination Name</span>
                            <input type="text" bind:value={leg.destinationName} placeholder="Optional airport name" class="modal-input" />
                          </label>
                        </div>
                        <div class="form-row">
                          <label class="form-group">
                            <span class="label-text">Departure Timezone (IANA)</span>
                            <input type="text" list="iana-tz-options" bind:value={leg.departureTz} placeholder="Auto-resolved" class="modal-input" />
                          </label>
                          <label class="form-group">
                            <span class="label-text">Arrival Timezone (IANA)</span>
                            <input type="text" list="iana-tz-options" bind:value={leg.arrivalTz} placeholder="Auto-resolved" class="modal-input" />
                          </label>
                        </div>
                        <div class="form-row">
                          <label class="form-group">
                            <span class="label-text">Leg Cabin / Class</span>
                            <input type="text" bind:value={leg.cabinClass} placeholder="Inherits booking cabin" class="modal-input" />
                          </label>
                          <label class="form-group">
                            <span class="label-text">Leg Fare Class</span>
                            <input type="text" bind:value={leg.bookingClass} placeholder="Inherits fare class" class="modal-input" />
                          </label>
                        </div>
                      </div>
                    </details>
                  </div>
                {/each}
                {#if formTripType === 'multicity'}
                  <button
                    type="button"
                    class="btn-subtle"
                    onclick={() => {
                      const prevDest = extraLegs[extraLegs.length - 1]?.destination || formDestination;
                      extraLegs = [...extraLegs, createEmptyLeg(prevDest, '')];
                    }}
                  >
                    + Add Another Flight Leg
                  </button>
                {/if}
              </div>
            {/if}

            <!-- Shared Passenger, Fare & Perks -->
            <div class="shared-booking-section">
              <div class="form-row">
                <label class="form-group">
                  <span class="label-text">Passenger Name</span>
                  <input type="text" bind:value={formPassengerName} class="modal-input" required />
                </label>

                <label class="form-group">
                  <span class="label-text">Total Price ($)</span>
                  <input type="number" step="0.01" bind:value={formPrice} class="modal-input" />
                </label>
              </div>

              <div class="form-row">
                <label class="form-group">
                  <span class="label-text">Cabin / Class</span>
                  <input
                    type="text"
                    bind:value={formCabinClass}
                    placeholder="e.g. Economy, Business, Standard"
                    class="modal-input"
                  />
                </label>

                <label class="form-group">
                  <span class="label-text">Booking / Fare Class (Optional)</span>
                  <input
                    type="text"
                    bind:value={formBookingClass}
                    placeholder="e.g. O, Y, Main Cabin, Basic Economy"
                    class="modal-input"
                  />
                </label>
              </div>

              <div class="form-row">
                <label class="form-group">
                  <span class="label-text">Booked With Card</span>
                  <select bind:value={formPaymentCard} class="modal-select">
                    <option value="">
                      {defaultCardName ? `Profile default (${defaultCardName})` : 'Profile default (none set)'}
                    </option>
                    <option value="none">None / Debit</option>
                    {#each cardCatalog as card}
                      <option value={card.slug}>
                        {card.name} ({card.flightMultiplier}x flights)
                      </option>
                    {/each}
                  </select>
                </label>

                <label class="form-group">
                  <span class="label-text">Airline Status Applied</span>
                  <select bind:value={formLoyaltyOverride} class="modal-select">
                    <option value="">Auto-match from profile</option>
                    <option value="none">None (fare benefits only)</option>
                    {#each loyaltyPrograms as prog}
                      <optgroup label="{prog.airlineName} ({prog.airlineCode})">
                        {#each prog.tiers as t}
                          <option value="{prog.airlineCode}:{t.tier}">
                            {prog.airlineCode} {t.tier}{t.allianceTier
                              ? ` (${formatAllianceTier(t.allianceTier)})`
                              : ' (no elite status)'}
                          </option>
                        {/each}
                      </optgroup>
                    {/each}
                  </select>
                </label>
              </div>

              {#if previewBenefits}
                <div class="benefits-box">
                  <div class="benefits-header">
                    <span class="benefits-title">Estimated Perks</span>
                    {#if previewBenefits.matchedAirlineCode}
                      <span class="benefits-badge">
                        {previewBenefits.matchedAirlineCode} {previewBenefits.matchedTier}
                        {#if previewBenefits.allianceTier}
                          · {formatAllianceTier(previewBenefits.allianceTier)}
                        {/if}
                      </span>
                    {:else}
                      <span class="benefits-badge muted">Fare rules only</span>
                    {/if}
                  </div>
                  <div class="benefits-pills">
                    {#each previewBenefits.highlights as item}
                      <span class="benefit-pill">✓ {item}</span>
                    {/each}
                  </div>
                </div>
              {/if}

              <label class="form-group">
                <span class="label-text">Notes / Preferences</span>
                <textarea bind:value={formNotes} placeholder="Special meals, baggage details, transit instructions..." class="modal-textarea"></textarea>
              </label>
            </div>
          {:else}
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
                <span class="label-text">{formType === 'hotel' ? 'Room # / Reference' : formType === 'airbnb' || formType === 'homestay' ? 'Listing ID / Reference' : 'Train / Route #'}</span>
                <input
                  type="text"
                  bind:value={formVehicleNumber}
                  placeholder={formType === 'hotel' ? 'e.g. Room 3102' : formType === 'airbnb' || formType === 'homestay' ? 'e.g. Listing #8472910' : 'e.g. Acela 2150'}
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
                <input type="datetime-local" name="departureTime" bind:value={formDepartureTime} class="modal-input" />
              </label>

              <label class="form-group">
                <span class="label-text">{formType === 'hotel' || formType === 'airbnb' || formType === 'homestay' ? 'Check-out Date & Time' : 'Arrival Date & Time'}</span>
                <input type="datetime-local" name="arrivalTime" bind:value={formArrivalTime} class="modal-input" />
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
          {/if}

          <div class="modal-actions">
            <button type="button" class="btn-cancel" onclick={() => showModal = false}>
              Cancel
            </button>
            <button type="submit" class="action-btn-primary">
              {modalMode === 'create' ? 'Create Reservation' : 'Save Changes'}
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
    background-color: var(--brand-cta);
    color: var(--brand-cta-contrast);
    border: none;
    padding: 0.65rem 1.25rem;
    border-radius: var(--radius-sm);
    font-weight: 700;
    font-size: 0.9rem;
    cursor: pointer;
    box-shadow: var(--shadow-sm);
    transition: background-color 0.15s ease, box-shadow 0.15s ease;
  }

  .action-btn-primary:hover {
    background-color: var(--brand-cta-hover);
    box-shadow: var(--shadow-md);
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

  .action-btn-secondary:hover:not(:disabled) {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .action-btn-secondary.future-feature-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
    color: var(--text-muted);
    border-color: var(--border);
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
    background-color: var(--color-price-drop-bg);
    border: 1px solid var(--color-price-drop);
    color: var(--color-price-drop);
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
    align-items: start;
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
    box-shadow: var(--shadow-sm);
    transition: border-color 0.15s ease, box-shadow 0.15s ease;
  }

  .booking-card:hover {
    border-color: var(--border-focus);
    box-shadow: var(--shadow-md);
  }

  .booking-card.selected-card {
    border-color: var(--brand-primary);
    box-shadow: 0 0 0 2px var(--brand-primary-soft), var(--shadow-md);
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

  .carrier-subtitle {
    margin: 0.15rem 0 0;
    font-size: 0.82rem;
    color: var(--text-muted);
    font-weight: 500;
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
    background-color: var(--color-price-drop-bg);
    color: var(--color-price-drop);
    border: 1px solid transparent;
  }

  .status-upcoming {
    background-color: var(--color-nonstop-bg);
    color: var(--color-nonstop);
    border: 1px solid transparent;
  }

  .status-completed {
    background-color: var(--surface-alt);
    color: var(--text-muted);
    border: 1px solid var(--border);
  }

  .status-cancelled {
    background-color: var(--color-price-rise-bg);
    color: var(--color-price-rise);
    border: 1px solid transparent;
  }

  .pnr-badge {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text-muted);
    font-size: 0.75rem;
    font-family: monospace;
    font-variant-numeric: tabular-nums;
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
    font-variant-numeric: tabular-nums;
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
    color: var(--text);
    font-weight: 800;
    font-variant-numeric: tabular-nums;
  }

  .notes-snippet {
    background-color: var(--surface-alt);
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
    color: var(--danger);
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
    max-width: 680px;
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

  .pdf-import-box {
    padding: 0.9rem 1rem;
    border-radius: 10px;
    border: 1px dashed var(--border);
    background-color: var(--surface-alt);
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }

  .pdf-import-header {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .pdf-import-controls {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .pdf-file-input {
    font-size: 0.82rem;
    color: var(--text-main);
    max-width: 100%;
  }

  .pdf-import-buttons {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  .btn-pdf-autofill,
  .btn-pdf-create {
    border: none;
    border-radius: 8px;
    padding: 0.45rem 0.85rem;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
    transition: opacity 0.15s ease;
  }

  .btn-pdf-autofill {
    background-color: var(--brand-primary);
    color: var(--brand-primary-contrast);
  }

  .btn-pdf-create {
    background-color: var(--surface);
    color: var(--text-main);
    border: 1px solid var(--border);
  }

  .btn-pdf-autofill:disabled,
  .btn-pdf-create:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .pdf-status-ok {
    margin: 0;
    font-size: 0.8rem;
    font-weight: 600;
    color: #059669;
  }

  .pdf-status-err {
    margin: 0;
    font-size: 0.8rem;
    font-weight: 600;
    color: #dc2626;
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

  .flight-lookup-box {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.75rem 0.9rem;
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .flight-lookup-header {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .lookup-hint {
    font-size: 0.75rem;
    color: var(--text-muted);
  }

  .flight-lookup-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    align-items: center;
  }

  .flight-lookup-row .modal-input {
    flex: 1 1 160px;
    min-width: 0;
  }

  .lookup-btn {
    background-color: var(--brand-primary);
    color: var(--brand-primary-contrast);
    border: none;
    border-radius: var(--radius-sm);
    padding: 0.55rem 0.9rem;
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
    white-space: nowrap;
  }

  .lookup-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .lookup-status {
    font-size: 0.8rem;
    color: var(--color-price-drop);
    font-weight: 500;
  }

  .lookup-error {
    font-size: 0.8rem;
    color: var(--text-muted);
  }

  .more-details {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.55rem 0.85rem;
    background-color: var(--surface-alt);
  }

  .more-details summary {
    cursor: pointer;
    font-size: 0.85rem;
    font-weight: 600;
    color: var(--text-muted);
  }

  .more-details-body {
    margin-top: 0.75rem;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }

  .card-summary {
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }

  .card-summary:focus-visible {
    outline: 2px solid var(--brand-primary);
    outline-offset: 4px;
    border-radius: var(--radius-sm);
  }

  .expand-indicator {
    font-size: 1.1rem;
    line-height: 1;
    color: var(--text-muted);
    padding-left: 0.25rem;
  }

  .card-details {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }

  /* Booking Details Drawer (desktop right slide-in) / Bottom Sheet (mobile) */
  .booking-drawer-backdrop {
    position: fixed;
    inset: 0;
    background-color: rgba(0, 0, 0, 0.55);
    backdrop-filter: blur(2px);
    z-index: 180;
    display: flex;
    justify-content: flex-end;
  }

  .booking-drawer {
    position: fixed;
    top: 0;
    right: 0;
    bottom: 0;
    width: min(560px, 92vw);
    background-color: var(--surface);
    border-left: 1px solid var(--border);
    box-shadow: -12px 0 36px rgba(0, 0, 0, 0.35);
    display: flex;
    flex-direction: column;
    overflow: hidden;
    animation: slideInRight 0.22s cubic-bezier(0.16, 1, 0.3, 1);
  }

  @keyframes slideInRight {
    from {
      transform: translateX(100%);
    }
    to {
      transform: translateX(0);
    }
  }

  @keyframes slideInBottom {
    from {
      transform: translateY(100%);
    }
    to {
      transform: translateY(0);
    }
  }

  .sheet-handle-row {
    display: none;
  }

  .drawer-header {
    padding: 1.25rem 1.35rem 1rem;
    border-bottom: 1px solid var(--border);
    background-color: var(--surface);
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    flex-shrink: 0;
  }

  .drawer-header-main {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 0.75rem;
  }

  .drawer-title {
    margin: 0;
    font-size: 1.15rem;
    font-weight: 700;
  }

  .drawer-badges {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
    margin-top: 0.4rem;
  }

  .drawer-close-btn {
    padding: 0.25rem 0.5rem;
    border-radius: var(--radius-sm);
    line-height: 1;
  }

  .drawer-close-btn:hover {
    background-color: var(--surface-alt);
    color: var(--text);
  }

  .drawer-journey {
    padding-top: 0.65rem;
    border-top: 1px dashed var(--border);
  }

  .drawer-body {
    flex: 1;
    overflow-y: auto;
    padding: 1.15rem 1.35rem 1.5rem;
  }

  @media (max-width: 640px) {
    .booking-drawer {
      top: auto;
      left: 0;
      right: 0;
      bottom: 0;
      width: 100%;
      max-height: 88vh;
      border-left: none;
      border-top: 1px solid var(--border);
      border-radius: 18px 18px 0 0;
      box-shadow: 0 -12px 32px rgba(0, 0, 0, 0.35);
      animation: slideInBottom 0.24s cubic-bezier(0.16, 1, 0.3, 1);
    }

    .sheet-handle-row {
      display: flex;
      justify-content: center;
      padding: 0.6rem 0 0.1rem;
      flex-shrink: 0;
    }

    .sheet-handle {
      width: 40px;
      height: 4px;
      border-radius: 999px;
      background-color: var(--border);
    }

    .drawer-header {
      padding: 0.75rem 1rem 0.85rem;
    }

    .drawer-body {
      padding: 1rem 1rem 1.5rem;
    }
  }

  .benefits-box {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.7rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
  }

  .benefits-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .benefits-title {
    font-size: 0.8rem;
    font-weight: 700;
    color: var(--text);
  }

  .benefits-badge {
    font-size: 0.72rem;
    font-weight: 700;
    padding: 0.15rem 0.55rem;
    border-radius: 999px;
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
  }

  .benefits-badge.muted {
    background-color: var(--surface);
    color: var(--text-muted);
    border: 1px solid var(--border);
  }

  .benefits-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
  }

  .benefit-pill {
    font-size: 0.78rem;
    padding: 0.2rem 0.55rem;
    border-radius: var(--radius-sm);
    background-color: var(--surface);
    border: 1px solid var(--border);
    color: var(--text);
  }

  .loyalty-desc {
    margin: 0;
    font-size: 0.85rem;
    color: var(--text-muted);
    line-height: 1.45;
  }

  .loyalty-list {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
  }

  .loyalty-item {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.6rem 0.8rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background-color: var(--surface-alt);
  }

  .loyalty-item-info {
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    font-size: 0.85rem;
  }

  .loyalty-meta {
    font-size: 0.76rem;
    color: var(--text-muted);
  }

  .loyalty-empty {
    font-size: 0.84rem;
    color: var(--text-muted);
    padding: 0.65rem 0.8rem;
    border: 1px dashed var(--border);
    border-radius: var(--radius-sm);
  }

  .loyalty-add-form {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    padding-top: 0.5rem;
    border-top: 1px solid var(--border);
  }

  .trip-type-toggle {
    display: inline-flex;
    gap: 0.35rem;
    background-color: var(--surface-alt);
    padding: 0.25rem;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    align-self: flex-start;
  }

  .trip-type-btn {
    border: none;
    background: transparent;
    color: var(--text-muted);
    font-size: 0.82rem;
    font-weight: 600;
    padding: 0.35rem 0.75rem;
    border-radius: 6px;
    cursor: pointer;
  }

  .trip-type-btn.active {
    background-color: var(--surface);
    color: var(--brand-primary);
    box-shadow: var(--shadow-sm);
  }

  .trip-type-pill {
    font-size: 0.72rem;
    font-weight: 700;
    padding: 0.18rem 0.5rem;
    border-radius: 999px;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text-muted);
  }

  .extra-legs-section {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }

  .extra-leg-card {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.75rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
  }

  .extra-leg-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    flex-wrap: wrap;
    font-size: 0.88rem;
  }

  .extra-leg-title-group,
  .extra-leg-header-actions {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .leg-route-pill {
    font-size: 0.72rem;
    font-weight: 700;
    padding: 0.14rem 0.5rem;
    border-radius: 999px;
    background-color: var(--surface);
    border: 1px solid var(--border);
    color: var(--brand-primary);
  }

  .btn-mirror-route {
    font-size: 0.76rem;
    font-weight: 600;
    padding: 0.24rem 0.6rem;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background-color: var(--surface);
    color: var(--text);
    cursor: pointer;
  }

  .btn-mirror-route:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .shared-booking-section {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    padding-top: 0.75rem;
    border-top: 1px solid var(--border);
  }

  .roundtrip-return-line {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 0.45rem;
    padding-top: 0.55rem;
    border-top: 1px dashed var(--border);
    font-size: 0.78rem;
    color: var(--text-muted);
  }

  .drawer-return-line {
    padding-top: 0.5rem;
  }

  .return-pill {
    font-size: 0.68rem;
    font-weight: 800;
    text-transform: uppercase;
    letter-spacing: 0.4px;
    padding: 0.12rem 0.45rem;
    border-radius: 999px;
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
  }

  .return-times {
    margin-left: auto;
    color: var(--text);
    font-weight: 500;
  }

  .itinerary-legs {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.65rem 0.85rem;
  }

  .itinerary-leg-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.82rem;
  }

  .leg-badge {
    font-size: 0.7rem;
    font-weight: 700;
    padding: 0.1rem 0.45rem;
    border-radius: 4px;
    background-color: var(--surface);
    border: 1px solid var(--border);
    color: var(--text-muted);
  }

  .leg-times {
    color: var(--text-muted);
    font-size: 0.78rem;
    font-variant-numeric: tabular-nums;
  }

  .lookup-date-input {
    max-width: 155px;
    flex: 0 1 155px;
  }

  @media (max-width: 640px) {
    .flight-lookup-row .modal-input {
      flex: 1 1 100%;
    }
    .lookup-date-input {
      flex: 1 1 140px;
      max-width: none;
    }
    .flight-lookup-row .lookup-btn {
      flex: 0 0 auto;
    }
  }

  .carrier-logo {
    width: 28px;
    height: 28px;
    object-fit: contain;
    border-radius: 6px;
    background-color: #ffffff;
    padding: 2px;
    border: 1px solid var(--border);
  }

  .btn-manage {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    padding: 0.42rem 0.78rem;
    border-radius: var(--radius-sm);
    font-size: 0.82rem;
    font-weight: 600;
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
    text-decoration: none;
    border: 1px solid transparent;
  }

  .btn-manage:hover {
    border-color: var(--brand-primary);
  }

  .aerolopa-fallback-row {
    display: flex;
    align-items: center;
  }

  .aerolopa-fallback-link {
    font-size: 0.82rem;
    font-weight: 600;
    color: var(--brand-primary);
    text-decoration: none;
  }

  .aerolopa-fallback-link:hover {
    text-decoration: underline;
  }

  .rewards-protections {
    font-size: 0.74rem;
    color: var(--text-muted);
  }

  .view-switcher {
    display: inline-flex;
    background: var(--surface-alt, #f1f5f9);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 2px;
    gap: 2px;
  }

  .view-tab {
    border: none;
    background: transparent;
    color: var(--text-muted);
    padding: 0.42rem 0.75rem;
    border-radius: calc(var(--radius-sm) - 2px);
    font-size: 0.84rem;
    font-weight: 600;
    cursor: pointer;
  }

  .view-tab.active {
    background: var(--surface);
    color: var(--text-main);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.08);
  }

  .trips-toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 1rem;
    margin-bottom: 1rem;
    flex-wrap: wrap;
  }

  .trips-section-title {
    margin: 0;
    font-size: 1.1rem;
  }

  .trips-section-sub {
    margin: 0.2rem 0 0;
    font-size: 0.84rem;
    color: var(--text-muted);
  }

  .trips-stack {
    display: flex;
    flex-direction: column;
    gap: 1.25rem;
  }

  .trip-card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 1.1rem 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }

  .trip-card-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 0.75rem;
    flex-wrap: wrap;
    border-bottom: 1px solid var(--border);
    padding-bottom: 0.75rem;
  }

  .trip-title-group,
  .trip-header-actions,
  .trip-rename-form {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .trip-name {
    margin: 0;
    font-size: 1.05rem;
  }

  .trip-rename-input {
    max-width: 240px;
    padding: 0.3rem 0.55rem;
  }

  .trip-lock-badge {
    font-size: 0.74rem;
    font-weight: 600;
    padding: 0.18rem 0.55rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    color: var(--text-muted);
  }

  .trip-lock-badge.locked {
    background: var(--brand-primary-soft);
    color: var(--brand-primary);
    border-color: var(--brand-primary);
  }

  .btn-small-action,
  .trip-merge-select {
    font-size: 0.78rem;
    padding: 0.28rem 0.6rem;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--text-main);
    cursor: pointer;
  }

  .timeline-alerts {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .timeline-alert {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 0.75rem;
    padding: 0.55rem 0.8rem;
    border-radius: var(--radius-sm);
    font-size: 0.84rem;
    flex-wrap: wrap;
  }

  .timeline-alert.alert-error {
    background: rgba(220, 38, 38, 0.1);
    border: 1px solid rgba(220, 38, 38, 0.35);
    color: #b91c1c;
  }

  .timeline-alert.alert-warning {
    background: rgba(217, 119, 6, 0.12);
    border: 1px solid rgba(217, 119, 6, 0.35);
    color: #b45309;
  }

  .timeline-alert.alert-info {
    background: rgba(37, 99, 235, 0.08);
    border: 1px solid rgba(37, 99, 235, 0.28);
    color: #1d4ed8;
  }

  .btn-dismiss-night {
    font-size: 0.76rem;
    font-weight: 600;
    padding: 0.25rem 0.6rem;
    border-radius: var(--radius-sm);
    border: 1px solid currentColor;
    background: transparent;
    color: inherit;
    cursor: pointer;
  }

  .covered-nights-row {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    flex-wrap: wrap;
    font-size: 0.78rem;
    color: var(--text-muted);
  }

  .covered-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    padding: 0.15rem 0.5rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--surface-alt, #f8fafc);
  }

  .covered-remove {
    border: none;
    background: transparent;
    cursor: pointer;
    color: var(--text-muted);
    padding: 0;
    font-size: 0.72rem;
  }

  .timeline-days {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }

  .timeline-day {
    border-left: 3px solid var(--brand-primary);
    padding-left: 0.85rem;
  }

  .timeline-day-label {
    font-size: 0.82rem;
    font-weight: 700;
    color: var(--brand-primary);
    margin-bottom: 0.35rem;
  }

  .timeline-day-items {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .metro-transfer-badge {
    align-self: flex-start;
    font-size: 0.76rem;
    font-weight: 600;
    padding: 0.2rem 0.55rem;
    border-radius: 999px;
    background: rgba(217, 119, 6, 0.12);
    color: #b45309;
    border: 1px solid rgba(217, 119, 6, 0.35);
  }

  .metro-transfer-badge.tight {
    background: rgba(220, 38, 38, 0.1);
    color: #b91c1c;
    border-color: rgba(220, 38, 38, 0.35);
  }

  .timeline-item-row {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    padding: 0.45rem 0.65rem;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-alt, #f8fafc);
  }

  .timeline-item-main {
    flex: 1;
    min-width: 0;
  }

  .timeline-item-title {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    flex-wrap: wrap;
    font-size: 0.88rem;
  }

  .timeline-veh {
    color: var(--text-muted);
    font-size: 0.8rem;
  }

  .timeline-item-times {
    font-size: 0.78rem;
    color: var(--text-muted);
    margin-top: 0.12rem;
  }

  .unassigned-note {
    margin-top: 0.85rem;
    font-size: 0.82rem;
    color: var(--text-muted);
  }
</style>
