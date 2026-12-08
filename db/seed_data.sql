DELETE FROM bookings WHERE user_id = 'usr-demo-alex' OR user_id = '';

INSERT INTO bookings (
    id, user_id, type, confirmation_code, carrier, vehicle_number,
    origin, origin_name, destination, destination_name,
    departure_time, arrival_time, seat, cabin_class,
    passenger_name, price, currency, status, notes
) VALUES
(
    'bk-101', 'usr-demo-alex', 'flight', 'BA-89241', 'British Airways', 'BA 112',
    'JFK', 'John F. Kennedy Intl, New York', 'LHR', 'Heathrow, London',
    '2026-12-18 19:30', '2026-12-19 07:15', '24K', 'Premium Economy',
    'Alex Rivers', 645.00, 'USD', 'upcoming', 'Window seat, vegetarian meal requested'
),
(
    'bk-102', 'usr-demo-alex', 'flight', 'NH-44910', 'All Nippon Airways', 'NH 107',
    'SFO', 'San Francisco Intl', 'HND', 'Haneda, Tokyo',
    '2027-01-14 11:20', '2027-01-15 15:35', '04A', 'Business',
    'Alex Rivers', 1420.00, 'USD', 'confirmed', 'Lie-flat seat with lounge pass included'
),
(
    'bk-103', 'usr-demo-alex', 'train', 'AC-78921', 'Amtrak Acela', 'Acela 2153',
    'NYP', 'New York Penn Station', 'WAS', 'Washington Union Station',
    '2026-12-05 08:00', '2026-12-05 10:55', 'Car 3, Seat 12B', 'Business',
    'Alex Rivers', 138.50, 'USD', 'upcoming', 'Quiet car reserved'
),
(
    'bk-104', 'usr-demo-alex', 'train', 'ES-33120', 'Eurostar', 'Eurostar 9015',
    'XPG', 'Paris Gare du Nord', 'STP', 'London St Pancras Intl',
    '2026-12-23 13:12', '2026-12-23 14:30', 'Coach 5, Seat 41', 'Standard Premier',
    'Alex Rivers', 175.00, 'USD', 'confirmed', 'Light meal included'
),
(
    'bk-105', 'usr-demo-alex', 'bus', 'FL-90214', 'FlixBus', 'Route 2401',
    'BOS', 'Boston South Station', 'PABT', 'New York Port Authority',
    '2026-12-02 09:30', '2026-12-02 14:15', 'Seat 03F', 'Standard',
    'Alex Rivers', 34.99, 'USD', 'upcoming', 'Extra legroom row, 1 checked bag'
),
(
    'bk-106', 'usr-demo-alex', 'bus', 'GH-66129', 'Greyhound Lines', 'Express 1042',
    'SEA', 'Seattle Greyhound Station', 'VAC', 'Vancouver Pacific Central',
    '2026-11-10 07:45', '2026-11-10 11:30', 'Seat 08A', 'Economy',
    'Alex Rivers', 42.50, 'USD', 'completed', 'Border crossing cleared smoothly'
),
(
    'bk-107', 'usr-demo-alex', 'hotel', 'HT-55412', 'Park Hyatt Tokyo', 'Suite 3102',
    'TYO', 'Tokyo City Center', 'TYO', 'Park Hyatt Tokyo, Shinjuku',
    '2027-01-15 15:00', '2027-01-18 11:00', 'Room 3102', 'Deluxe King',
    'Alex Rivers', 1850.00, 'USD', 'confirmed', 'High floor requested, breakfast buffet included'
),
(
    'bk-108', 'usr-demo-alex', 'airbnb', 'AB-99401', 'Airbnb Homestay', 'Listing #8472910',
    'LHR', 'London Kensington', 'LHR', 'Kensington High St Homestay',
    '2026-12-19 15:00', '2026-12-23 10:00', 'Entire Loft', '2 Bedroom Flat',
    'Alex Rivers', 780.00, 'USD', 'upcoming', 'Keypad code 4821, self check-in with superhost'
);
