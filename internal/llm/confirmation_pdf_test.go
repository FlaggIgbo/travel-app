package llm

import (
	"context"
	"os"
	"testing"
)

func TestParseConfirmationFromTextAmericanAirlines(t *testing.T) {
	sample := `Ogechukwu Flagg-Igbo <theotherogeflagg@gmail.com>
Your trip confirmation (LGA - ORD)
Confirmation code: SYDIPM
Monday, December 14, 2026
LGA
New York La Guardia
12:16 PM
AA 2388
ORD
Chicago O'Hare
2:15 PM
Seat: 32D
Class: Economy (Q)
Your purchase
Ogechukwu Flagg Igbo
Ticket #: 0012398787479
Total cost $267.40`

	parsed := parseConfirmationFromText(sample, "Gmail - Your trip confirmation (LGA - ORD).pdf")
	normalizeParsedConfirmation(parsed)

	if parsed.ConfirmationCode != "SYDIPM" {
		t.Fatalf("expected SYDIPM, got %q", parsed.ConfirmationCode)
	}
	if parsed.Carrier != "American Airlines" || parsed.VehicleNumber != "AA 2388" {
		t.Fatalf("unexpected carrier/flight: %q / %q", parsed.Carrier, parsed.VehicleNumber)
	}
	if parsed.Origin != "LGA" || parsed.Destination != "ORD" {
		t.Fatalf("unexpected route: %s -> %s", parsed.Origin, parsed.Destination)
	}
	if parsed.DepartureTime != "2026-12-14 12:16" || parsed.ArrivalTime != "2026-12-14 14:15" {
		t.Fatalf("unexpected times: %q -> %q", parsed.DepartureTime, parsed.ArrivalTime)
	}
	if parsed.Seat != "32D" || parsed.CabinClass != "Economy" || parsed.BookingClass != "Q" {
		t.Fatalf("unexpected seat/cabin/class: %q / %q / %q", parsed.Seat, parsed.CabinClass, parsed.BookingClass)
	}
	if parsed.PassengerName != "Ogechukwu Flagg Igbo" {
		t.Fatalf("unexpected passenger: %q", parsed.PassengerName)
	}
	if parsed.Price != 267.40 {
		t.Fatalf("expected price 267.40, got %.2f", parsed.Price)
	}
	if parsed.Notes != "Ticket #: 0012398787479" {
		t.Fatalf("unexpected notes: %q", parsed.Notes)
	}
}

func TestParseRealSamplePDFIfPresent(t *testing.T) {
	const samplePath = "/Users/ogechukwuflagg-igbo/Downloads/Gmail - Your trip confirmation (LGA - ORD).pdf"
	pdfBytes, err := os.ReadFile(samplePath)
	if err != nil {
		t.Skipf("sample PDF not readable (%v); skipping local PDF test", err)
	}

	parsed, err := ParseConfirmationPDF(context.Background(), pdfBytes, "Gmail - Your trip confirmation (LGA - ORD).pdf")
	if err != nil {
		t.Fatalf("ParseConfirmationPDF failed: %v", err)
	}
	t.Logf("Parsed sample PDF: %+v", parsed)

	if parsed.ConfirmationCode != "SYDIPM" {
		t.Errorf("expected ConfirmationCode=SYDIPM, got %q", parsed.ConfirmationCode)
	}
	if parsed.VehicleNumber != "AA 2388" {
		t.Errorf("expected VehicleNumber=AA 2388, got %q", parsed.VehicleNumber)
	}
	if parsed.Origin != "LGA" || parsed.Destination != "ORD" {
		t.Errorf("expected LGA -> ORD, got %s -> %s", parsed.Origin, parsed.Destination)
	}
	if parsed.DepartureTime != "2026-12-14 12:16" || parsed.ArrivalTime != "2026-12-14 14:15" {
		t.Errorf("expected 2026-12-14 12:16 -> 2026-12-14 14:15, got %q -> %q", parsed.DepartureTime, parsed.ArrivalTime)
	}
	if parsed.Seat != "32D" || parsed.BookingClass != "Q" {
		t.Errorf("expected Seat=32D, BookingClass=Q, got %q / %q", parsed.Seat, parsed.BookingClass)
	}
	if parsed.Price != 267.40 {
		t.Errorf("expected Price=267.40, got %.2f", parsed.Price)
	}
}
