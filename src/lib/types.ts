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

export interface Booking {
  id: string;
  userId?: string;
  type: BookingType;
  confirmationCode: string;
  carrier: string;
  vehicleNumber: string;
  origin: string;
  originName: string;
  destination: string;
  destinationName: string;
  departureTime: string;
  arrivalTime: string;
  seat: string;
  cabinClass: string;
  passengerName: string;
  price: number;
  currency: string;
  status: 'confirmed' | 'upcoming' | 'completed' | 'cancelled';
  notes: string;
  createdAt?: string;
  updatedAt?: string;
}
