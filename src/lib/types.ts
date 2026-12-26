// Booking type enumerations for the travel app
export enum BookingTypeEnum {
  FLIGHT = 'flight',
  PLANE = 'plane',
  TRAIN = 'train',
  BUS = 'bus',
  HOTEL = 'hotel',
  AIRBNB = 'airbnb',
  HOMESTAY = 'homestay',
}

export const BOOKING_TYPES = [
  'flight',
  'train',
  'bus',
  'hotel',
  'airbnb',
  'homestay',
] as const;

export type BookingType = (typeof BOOKING_TYPES)[number] | 'plane';

export interface User {
  id: string;
  email: string;
  name: string;
  avatarUrl?: string;
  createdAt?: string;
}

export interface LoyaltyTierOption {
  tier: string;
  allianceTier: string;
  rank: number;
}

export interface LoyaltyProgram {
  airlineCode: string;
  airlineName: string;
  programName: string;
  alliance: string;
  tiers: LoyaltyTierOption[];
}

export interface LoyaltyStatus {
  id: string;
  userId: string;
  airlineCode: string;
  airlineName: string;
  programName: string;
  tier: string;
  alliance: string;
  allianceTier: string;
  memberNumber?: string;
  createdAt?: string;
}

export interface FlightBenefits {
  matchedAirlineCode?: string;
  matchedProgram?: string;
  matchedTier?: string;
  alliance?: string;
  allianceTier?: string;
  matchType: 'direct' | 'alliance' | 'override' | 'fare_only';
  operatingCarrier: string;
  fareFamily: string;
  checkedBags: number;
  checkedBagsNote: string;
  seatSelection: string;
  priorityCheckIn: boolean;
  priorityBoarding?: string;
  loungeAccess: boolean;
  loungeNote?: string;
  highlights: string[];
}

export type TripType = 'oneway' | 'roundtrip' | 'multicity';

export interface CreditCardSpec {
  slug: string;
  name: string;
  issuer: string;
  pointsCurrency: string;
  flightMultiplier: number;
  travelMultiplier: number;
  centsPerPoint: number;
  protections: string[];
}

export interface PaymentCard {
  id: string;
  userId: string;
  cardSlug: string;
  cardName: string;
  issuer: string;
  isDefault: boolean;
  createdAt?: string;
}

export interface BookingRewards {
  cardSlug?: string;
  cardName?: string;
  cardPoints?: number;
  cardCurrency?: string;
  cardValueUsd?: number;
  cardProtections?: string[];
  loyaltyProgram?: string;
  airlineMiles?: number;
  airlineCurrency?: string;
  tierPoints?: number;
  tierPointsLabel?: string;
  estimatedDistanceMi?: number;
  note?: string;
}

export interface CarrierMeta {
  code?: string;
  logoUrl?: string;
  manageBookingUrl?: string;
  aeroLopaUrl?: string;
}

export interface SeatSection {
  name: string;
  startRow: number;
  endRow: number;
  left: string[];
  center?: string[];
  right: string[];
}

export interface SeatMapSpec {
  kind?: 'flight' | 'train' | 'bus';
  aircraftType: string;
  aircraftName: string;
  aeroLopaUrl?: string;
  exitRows?: number[];
  sections: SeatSection[];
}

export interface SeatMapItem {
  id?: string;
  label?: string;
  route?: string;
  vehicle?: string;
  seatMap?: SeatMapSpec | null;
  seat?: string;
  aeroLopaUrl?: string;
  carrier?: string;
}

export interface BookingSegment {
  id?: string;
  bookingId?: string;
  segmentIndex: number;
  carrier: string;
  vehicleNumber: string;
  origin: string;
  originName: string;
  destination: string;
  destinationName: string;
  departureTime: string;
  arrivalTime: string;
  departureUtc?: string;
  arrivalUtc?: string;
  departureTz?: string;
  arrivalTz?: string;
  seat: string;
  cabinClass: string;
  bookingClass: string;
  aircraftType?: string;
  aircraftName?: string;
}

export interface Booking {
  id: string;
  userId?: string;
  tripId?: string;
  type: BookingType;
  tripType?: TripType;
  confirmationCode: string;
  carrier: string;
  vehicleNumber: string;
  origin: string;
  originName: string;
  destination: string;
  destinationName: string;
  departureTime: string;
  arrivalTime: string;
  departureUtc?: string;
  arrivalUtc?: string;
  departureTz?: string;
  arrivalTz?: string;
  seat: string;
  cabinClass: string;
  bookingClass?: string;
  loyaltyOverride?: string;
  paymentCard?: string;
  aircraftType?: string;
  aircraftName?: string;
  segments?: BookingSegment[];
  originTimezone?: string;
  destinationTimezone?: string;
  destinationCity?: string;
  carrierMeta?: CarrierMeta;
  seatMap?: SeatMapSpec;
  segmentSeatMaps?: (SeatMapSpec | null)[];
  benefits?: FlightBenefits;
  rewards?: BookingRewards;
  segmentBenefits?: FlightBenefits[];
  segmentTimezones?: { originTimezone?: string; destinationTimezone?: string }[];
  passengerName: string;
  price: number;
  currency: string;
  status: 'confirmed' | 'upcoming' | 'completed' | 'cancelled';
  notes: string;
  confirmationPdfKey?: string;
  confirmationPdfName?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface TimelineAlert {
  id: string;
  severity: 'error' | 'warning' | 'info';
  code: string;
  title: string;
  message: string;
  date?: string;
  bookingIds?: string[];
}

export interface MetroTransfer {
  fromCode: string;
  toCode: string;
  cityCode: string;
  transferMinutes: number;
  isTight: boolean;
}

export interface TimelineItem {
  id: string;
  bookingId: string;
  kind: 'transit' | 'lodging';
  bookingType: string;
  carrier: string;
  vehicleNumber: string;
  confirmationCode: string;
  origin: string;
  originName: string;
  destination: string;
  destinationName: string;
  originCity: string;
  destCity: string;
  startUtc: string;
  endUtc: string;
  startTz: string;
  endTz: string;
  startShortTz: string;
  endShortTz: string;
  startLocal: string;
  endLocal: string;
  localDate: string;
  endLocalDate: string;
  metroTransfer?: MetroTransfer;
}

export interface TimelineDay {
  date: string;
  label: string;
  items: TimelineItem[];
}

export interface Timeline {
  tripId: string;
  tripName: string;
  days: TimelineDay[];
  alerts: TimelineAlert[];
  coveredNights?: string[];
}

export interface Trip {
  id: string;
  userId: string;
  name: string;
  startUtc?: string;
  endUtc?: string;
  isLocked: boolean;
  coveredNights?: string[];
  bookings: Booking[];
  timeline?: Timeline;
}
