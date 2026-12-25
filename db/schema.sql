-- Schema for travel-app users, OAuth accounts, and bookings
-- Note: City-code -> city airports mappings (e.g. CHI -> (ORD, MDW), NYC -> (EWR, LGA, JFK))
-- are served from OpenTravelData / OpenFlights data in internal/traveldata.

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    avatar_url TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS oauth_accounts (
    provider TEXT NOT NULL,          -- 'google' | 'github'
    provider_user_id TEXT NOT NULL,  -- immutable Google 'sub' or GitHub numeric ID
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, provider_user_id)
);

CREATE TABLE IF NOT EXISTS trips (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    start_utc TEXT DEFAULT '',
    end_utc TEXT DEFAULT '',
    is_locked INTEGER NOT NULL DEFAULT 0,
    covered_nights TEXT DEFAULT '[]',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_trips_user_id ON trips(user_id);

CREATE TABLE IF NOT EXISTS bookings (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL DEFAULT '' REFERENCES users(id) ON DELETE CASCADE,
    trip_id TEXT DEFAULT '' REFERENCES trips(id) ON DELETE SET NULL,
    type TEXT NOT NULL, -- 'flight', 'plane', 'train', 'bus', 'hotel', 'airbnb', 'homestay'
    trip_type TEXT DEFAULT 'oneway', -- 'oneway', 'roundtrip', 'multicity'
    confirmation_code TEXT NOT NULL,
    carrier TEXT NOT NULL,
    vehicle_number TEXT, -- flight #, train #, bus route, room #, listing ID
    origin TEXT NOT NULL,
    origin_name TEXT,
    destination TEXT NOT NULL,
    destination_name TEXT,
    departure_time TEXT NOT NULL,
    arrival_time TEXT NOT NULL,
    departure_utc TEXT DEFAULT '',
    arrival_utc TEXT DEFAULT '',
    departure_tz TEXT DEFAULT '',
    arrival_tz TEXT DEFAULT '',
    seat TEXT,
    cabin_class TEXT, -- 'Economy', 'Premium Economy', 'Business', 'First', 'Standard Coach'
    booking_class TEXT DEFAULT '', -- Fare/booking code or family (e.g. 'O', 'Y', 'Basic Economy', 'Main Cabin')
    loyalty_override TEXT DEFAULT '', -- Optional per-booking status override (e.g. 'BA:Bronze' or 'none')
    payment_card TEXT DEFAULT '', -- Optional payment card slug (e.g. 'chase_sapphire_reserve')
    aircraft_type TEXT DEFAULT '', -- ICAO aircraft type code (e.g. 'B738', 'A321')
    aircraft_name TEXT DEFAULT '', -- Human-readable aircraft model (e.g. 'Boeing 737-800')
    passenger_name TEXT NOT NULL,
    price REAL NOT NULL,
    currency TEXT DEFAULT 'USD',
    status TEXT NOT NULL, -- 'confirmed', 'upcoming', 'completed', 'cancelled'
    notes TEXT,
    confirmation_pdf_key TEXT DEFAULT '',
    confirmation_pdf_name TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_bookings_user_id ON bookings(user_id);
CREATE INDEX IF NOT EXISTS idx_bookings_user_dep_utc ON bookings(user_id, departure_utc);
CREATE INDEX IF NOT EXISTS idx_bookings_trip_id ON bookings(trip_id);

CREATE TABLE IF NOT EXISTS booking_segments (
    id TEXT PRIMARY KEY,
    booking_id TEXT NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    segment_index INTEGER NOT NULL DEFAULT 0,
    carrier TEXT NOT NULL DEFAULT '',
    vehicle_number TEXT DEFAULT '',
    origin TEXT NOT NULL,
    origin_name TEXT DEFAULT '',
    destination TEXT NOT NULL,
    destination_name TEXT DEFAULT '',
    departure_time TEXT NOT NULL,
    arrival_time TEXT NOT NULL,
    departure_utc TEXT DEFAULT '',
    arrival_utc TEXT DEFAULT '',
    departure_tz TEXT DEFAULT '',
    arrival_tz TEXT DEFAULT '',
    seat TEXT DEFAULT '',
    cabin_class TEXT DEFAULT '',
    booking_class TEXT DEFAULT '',
    aircraft_type TEXT DEFAULT '',
    aircraft_name TEXT DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_booking_segments_booking_id ON booking_segments(booking_id);

CREATE TABLE IF NOT EXISTS user_loyalty_statuses (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    airline_code TEXT NOT NULL,
    airline_name TEXT NOT NULL DEFAULT '',
    program_name TEXT NOT NULL DEFAULT '',
    tier TEXT NOT NULL,
    alliance TEXT NOT NULL DEFAULT '',
    alliance_tier TEXT NOT NULL DEFAULT '',
    member_number TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(user_id, airline_code)
);

CREATE INDEX IF NOT EXISTS idx_user_loyalty_user_id ON user_loyalty_statuses(user_id);

CREATE TABLE IF NOT EXISTS user_payment_cards (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    card_slug TEXT NOT NULL,
    card_name TEXT NOT NULL DEFAULT '',
    issuer TEXT NOT NULL DEFAULT '',
    is_default INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(user_id, card_slug)
);

CREATE INDEX IF NOT EXISTS idx_user_cards_user_id ON user_payment_cards(user_id);

CREATE TABLE IF NOT EXISTS chat_sessions (
    id TEXT PRIMARY KEY DEFAULT (lower(hex(randomblob(16)))),
    chat_session_id TEXT NOT NULL,
    tokens_used INTEGER NOT NULL DEFAULT 0,
    estimated_cost REAL NOT NULL DEFAULT 0.0,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_chat_sessions_chat_session_id ON chat_sessions(chat_session_id);

