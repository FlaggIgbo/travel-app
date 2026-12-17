package llm

import (
	"context"
	"testing"
)

func TestParseConfirmationFromTextAirline(t *testing.T) {
	sample := `Alex Rivera <alex.rivera@example.com>
Your trip confirmation (JFK - ORD)
Confirmation code: ABC123
Monday, June 15, 2026
JFK
New York John F. Kennedy
9:30 AM
AA 100
ORD
Chicago O'Hare
11:25 AM
Seat: 14C
Class: Economy (Q)
Your purchase
Alex Rivera
Ticket #: 0010000000001
Total cost $249.50`

	parsed := parseConfirmationFromText(sample, "trip-confirmation.pdf")
	normalizeParsedConfirmation(parsed)

	if parsed.ConfirmationCode != "ABC123" {
		t.Fatalf("expected ABC123, got %q", parsed.ConfirmationCode)
	}
	if parsed.Carrier != "American Airlines" || parsed.VehicleNumber != "AA 100" {
		t.Fatalf("unexpected carrier/flight: %q / %q", parsed.Carrier, parsed.VehicleNumber)
	}
	if parsed.Origin != "JFK" || parsed.Destination != "ORD" {
		t.Fatalf("unexpected route: %s -> %s", parsed.Origin, parsed.Destination)
	}
	if parsed.DepartureTime != "2026-06-15 09:30" || parsed.ArrivalTime != "2026-06-15 11:25" {
		t.Fatalf("unexpected times: %q -> %q", parsed.DepartureTime, parsed.ArrivalTime)
	}
	if parsed.Seat != "14C" || parsed.CabinClass != "Economy" || parsed.BookingClass != "Q" {
		t.Fatalf("unexpected seat/cabin/class: %q / %q / %q", parsed.Seat, parsed.CabinClass, parsed.BookingClass)
	}
	if parsed.PassengerName != "Alex Rivera" {
		t.Fatalf("unexpected passenger: %q", parsed.PassengerName)
	}
	if parsed.Price != 249.50 {
		t.Fatalf("expected price 249.50, got %.2f", parsed.Price)
	}
	if parsed.Notes != "Ticket #: 0010000000001" {
		t.Fatalf("unexpected notes: %q", parsed.Notes)
	}
}

func TestParseConfirmationPDFEmptyRejected(t *testing.T) {
	if _, err := ParseConfirmationPDF(context.Background(), nil, "empty.pdf"); err == nil {
		t.Fatal("expected error for empty PDF payload")
	}
}
