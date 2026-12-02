-- Schema for travel-app bookings
-- TODO(db-architecture):
--  1. Migrate `bookings` from SQLite to MySQL.
--  2. Add a lightweight NoSQL database (exact DB TBD) for city-code -> city airports
--     mapping (e.g. CHI -> (ORD, MDW), NYC -> (EWR, LGA, JFK)).
--  3. Spin up both databases locally via Docker.
CREATE TABLE IF NOT EXISTS bookings (
    id TEXT PRIMARY KEY,
    type TEXT NOT NULL, -- 'flight', 'plane', 'train', 'bus', 'hotel', 'airbnb', 'homestay'
    confirmation_code TEXT NOT NULL,
    carrier TEXT NOT NULL,
    vehicle_number TEXT, -- flight #, train #, bus route, room #, listing ID
    origin TEXT NOT NULL,
    origin_name TEXT,
    destination TEXT NOT NULL,
    destination_name TEXT,
    departure_time TEXT NOT NULL,
    arrival_time TEXT NOT NULL,
    seat TEXT,
    cabin_class TEXT, -- 'Economy', 'Premium Economy', 'Business', 'First', 'Standard Coach'
    passenger_name TEXT NOT NULL,
    price REAL NOT NULL,
    currency TEXT DEFAULT 'USD',
    status TEXT NOT NULL, -- 'confirmed', 'upcoming', 'completed', 'cancelled'
    notes TEXT,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
