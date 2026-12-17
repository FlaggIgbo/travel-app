//go:build ignore

// sync_airports downloads OpenTravelData (optd_por_public_all.csv) and OurAirports (airports.csv),
// merges scheduled commercial airports worldwide, groups metropolitan airports (including newly
// opened airports like NMI -> Mumbai/BOM), and writes internal/traveldata/data/airports.json.gz.
//
// Usage:
//
//	go run ./scripts/sync_airports.go
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	optdURL        = "https://raw.githubusercontent.com/opentraveldata/opentraveldata/master/opentraveldata/optd_por_public_all.csv"
	ourAirportsURL = "https://davidmegginson.github.io/ourairports-data/airports.csv"
	outPath        = "internal/traveldata/data/airports.json.gz"
)

type airportRecord struct {
	Code     string   `json:"c"`
	Name     string   `json:"n"`
	City     string   `json:"ct"`
	CityCode string   `json:"cc"`
	Country  string   `json:"co"`
	Lat      float64  `json:"la,omitempty"`
	Lon      float64  `json:"lo,omitempty"`
	Timezone string   `json:"tz,omitempty"`
	Rank     float64  `json:"r,omitempty"`
	Aliases  []string `json:"a,omitempty"`
}

type datasetPayload struct {
	GeneratedAt string          `json:"generatedAt"`
	Sources     []string        `json:"sources"`
	Airports    []airportRecord `json:"airports"`
}

func main() {
	client := &http.Client{Timeout: 90 * time.Second}

	log.Printf("Downloading OpenTravelData from %s ...", optdURL)
	optdAirports, cityNames, cityAliases, err := fetchOpenTravelData(client)
	if err != nil {
		log.Fatalf("OpenTravelData fetch failed: %v", err)
	}
	log.Printf("Loaded %d OpenTravelData airports and %d city entries", len(optdAirports), len(cityNames))

	log.Printf("Downloading OurAirports from %s ...", ourAirportsURL)
	oaAirports, err := fetchOurAirports(client)
	if err != nil {
		log.Fatalf("OurAirports fetch failed: %v", err)
	}
	log.Printf("Loaded %d OurAirports scheduled/commercial airports", len(oaAirports))

	merged := mergeDatasets(optdAirports, oaAirports, cityNames, cityAliases)
	log.Printf("Merged total: %d commercial airports", len(merged))

	if err := writeGzipJSON(outPath, datasetPayload{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Sources:     []string{"opentraveldata/optd_por_public_all.csv", "ourairports-data/airports.csv"},
		Airports:    merged,
	}); err != nil {
		log.Fatalf("Failed to write %s: %v", outPath, err)
	}

	fi, _ := os.Stat(outPath)
	log.Printf("Wrote %s (%d bytes)", outPath, fi.Size())
}

func isValidIATA(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

func fetchOpenTravelData(client *http.Client) (map[string]airportRecord, map[string]string, map[string][]string, error) {
	resp, err := client.Get(optdURL)
	if err != nil {
		return nil, nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	r := csv.NewReader(bufio.NewReaderSize(resp.Body, 256*1024))
	r.Comma = '^'
	r.LazyQuotes = true
	r.FieldsPerRecord = -1

	header, err := r.Read()
	if err != nil {
		return nil, nil, nil, err
	}
	col := make(map[string]int, len(header))
	for i, h := range header {
		col[strings.TrimSpace(h)] = i
	}
	get := func(row []string, name string) string {
		idx, ok := col[name]
		if !ok || idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	airports := make(map[string]airportRecord, 8000)
	cityNames := make(map[string]string, 4000)
	cityAliases := make(map[string][]string, 4000)

	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}

		iata := strings.ToUpper(get(row, "iata_code"))
		if !isValidIATA(iata) {
			continue
		}
		locType := strings.ToUpper(get(row, "location_type"))
		name := get(row, "name")
		cityCodeList := get(row, "city_code_list")
		cityNameList := get(row, "city_name_list")
		country := strings.ToUpper(get(row, "country_code"))
		tz := get(row, "timezone")
		lat, _ := strconv.ParseFloat(get(row, "latitude"), 64)
		lon, _ := strconv.ParseFloat(get(row, "longitude"), 64)
		rank, _ := strconv.ParseFloat(get(row, "page_rank"), 64)
		altSection := get(row, "alt_name_section")

		primaryCityCode := iata
		if cityCodeList != "" {
			first := strings.ToUpper(strings.TrimSpace(strings.Split(cityCodeList, ",")[0]))
			if isValidIATA(first) {
				primaryCityCode = first
			}
		}
		primaryCityName := ""
		if cityNameList != "" {
			primaryCityName = strings.TrimSpace(strings.Split(cityNameList, "=")[0])
			if idx := strings.Index(primaryCityName, ","); idx > 0 {
				primaryCityName = strings.TrimSpace(primaryCityName[:idx])
			}
		}

		if strings.Contains(locType, "C") {
			if name != "" {
				cityNames[iata] = name
			}
			if alts := extractEnglishAliases(altSection); len(alts) > 0 {
				cityAliases[iata] = appendUnique(cityAliases[iata], alts...)
			}
		}

		// Keep only airports (location_type contains "A", excluding heliports/rail/bus).
		if !strings.Contains(locType, "A") {
			continue
		}
		if primaryCityName == "" {
			primaryCityName = name
		}

		rec := airportRecord{
			Code:     iata,
			Name:     name,
			City:     primaryCityName,
			CityCode: primaryCityCode,
			Country:  country,
			Lat:      round4(lat),
			Lon:      round4(lon),
			Timezone: tz,
			Rank:     round4(rank),
		}

		// Prefer the higher-ranked record if OpenTravelData has duplicate IATA entries.
		if existing, ok := airports[iata]; ok {
			if existing.Rank > rec.Rank {
				continue
			}
		}
		airports[iata] = rec
	}

	return airports, cityNames, cityAliases, nil
}

func extractEnglishAliases(altSection string) []string {
	if altSection == "" {
		return nil
	}
	var out []string
	for _, token := range strings.Split(altSection, "=") {
		parts := strings.Split(token, "|")
		if len(parts) < 2 {
			continue
		}
		lang := strings.ToLower(strings.TrimSpace(parts[0]))
		if lang != "en" && lang != "" {
			continue
		}
		val := strings.TrimSpace(parts[1])
		if len(val) >= 3 && len(val) <= 36 {
			out = appendUnique(out, val)
		}
		if len(out) >= 4 {
			break
		}
	}
	return out
}

func fetchOurAirports(client *http.Client) (map[string]airportRecord, error) {
	resp, err := client.Get(ourAirportsURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	r := csv.NewReader(bufio.NewReaderSize(resp.Body, 256*1024))
	r.LazyQuotes = true
	r.FieldsPerRecord = -1

	header, err := r.Read()
	if err != nil {
		return nil, err
	}
	col := make(map[string]int, len(header))
	for i, h := range header {
		col[strings.TrimSpace(h)] = i
	}
	get := func(row []string, name string) string {
		idx, ok := col[name]
		if !ok || idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	out := make(map[string]airportRecord, 5000)
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}

		iata := strings.ToUpper(get(row, "iata_code"))
		if !isValidIATA(iata) {
			continue
		}
		apType := strings.ToLower(get(row, "type"))
		sched := strings.EqualFold(get(row, "scheduled_service"), "yes")

		// Keep large/medium airports or any open airport with scheduled commercial service.
		if apType == "closed" || apType == "heliport" || apType == "seaplane_base" || apType == "balloonport" {
			continue
		}
		if apType != "large_airport" && apType != "medium_airport" && !sched {
			continue
		}

		lat, _ := strconv.ParseFloat(get(row, "latitude_deg"), 64)
		lon, _ := strconv.ParseFloat(get(row, "longitude_deg"), 64)
		name := get(row, "name")
		city := get(row, "municipality")
		if city == "" {
			city = name
		}
		country := strings.ToUpper(get(row, "iso_country"))

		rank := 0.05
		if apType == "large_airport" {
			rank = 0.25
		} else if apType == "medium_airport" && sched {
			rank = 0.12
		}

		out[iata] = airportRecord{
			Code:     iata,
			Name:     name,
			City:     city,
			CityCode: iata,
			Country:  country,
			Lat:      round4(lat),
			Lon:      round4(lon),
			Rank:     rank,
		}
	}
	return out, nil
}

func mergeDatasets(optd, oa map[string]airportRecord, cityNames map[string]string, cityAliases map[string][]string) []airportRecord {
	merged := make(map[string]airportRecord, len(oa)+500)

	// Start with OurAirports scheduled/large/medium commercial airports as the active-airport filter,
	// enriched with OpenTravelData's metro city_code, page_rank, timezone, and aliases.
	for code, oaRec := range oa {
		rec := oaRec
		if optdRec, ok := optd[code]; ok {
			if optdRec.Name != "" {
				rec.Name = optdRec.Name
			}
			if optdRec.City != "" {
				rec.City = optdRec.City
			}
			if optdRec.CityCode != "" {
				rec.CityCode = optdRec.CityCode
			}
			if optdRec.Timezone != "" {
				rec.Timezone = optdRec.Timezone
			}
			if optdRec.Rank > 0 {
				rec.Rank = optdRec.Rank
			}
			if rec.Lat == 0 && optdRec.Lat != 0 {
				rec.Lat = optdRec.Lat
				rec.Lon = optdRec.Lon
			}
		}
		if cn, ok := cityNames[rec.CityCode]; ok && cn != "" {
			rec.City = cn
		}
		if alts, ok := cityAliases[rec.CityCode]; ok && len(alts) > 0 {
			rec.Aliases = alts
		}
		merged[code] = rec
	}

	// Also include high-rank OpenTravelData airports that might be missing from OurAirports.
	for code, optdRec := range optd {
		if _, exists := merged[code]; exists {
			continue
		}
		if optdRec.Rank < 0.02 {
			continue
		}
		rec := optdRec
		if cn, ok := cityNames[rec.CityCode]; ok && cn != "" {
			rec.City = cn
		}
		if alts, ok := cityAliases[rec.CityCode]; ok && len(alts) > 0 {
			rec.Aliases = alts
		}
		merged[code] = rec
	}

	// Metro proximity linking: for newly opened airports (e.g. NMI in "Navi Mumbai" ~20km from BOM
	// in "Mumbai"), attach them to the nearby major hub's metro CityCode when in the same country,
	// within 60 km, and the hub's city name appears in the airport's city or name.
	var majorHubs []airportRecord
	for _, rec := range merged {
		if rec.Rank >= 0.18 && rec.Lat != 0 && rec.Lon != 0 && len(rec.City) >= 4 {
			majorHubs = append(majorHubs, rec)
		}
	}
	sort.Slice(majorHubs, func(i, j int) bool { return majorHubs[i].Rank > majorHubs[j].Rank })

	for code, rec := range merged {
		if rec.CityCode != rec.Code || rec.Lat == 0 || rec.Lon == 0 {
			continue
		}
		lowerCity := strings.ToLower(rec.City)
		lowerName := strings.ToLower(rec.Name)
		for _, hub := range majorHubs {
			if hub.Code == rec.Code || hub.Country != rec.Country {
				continue
			}
			hubCityLower := strings.ToLower(hub.City)
			if !strings.Contains(lowerCity, hubCityLower) && !strings.Contains(lowerName, hubCityLower) {
				continue
			}
			if haversineKm(rec.Lat, rec.Lon, hub.Lat, hub.Lon) <= 60 {
				rec.CityCode = hub.CityCode
				rec.City = hub.City
				if rec.Timezone == "" {
					rec.Timezone = hub.Timezone
				}
				merged[code] = rec
				break
			}
		}
	}

	out := make([]airportRecord, 0, len(merged))
	for _, rec := range merged {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank > out[j].Rank
		}
		return out[i].Code < out[j].Code
	})
	return out
}

func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const earthR = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthR * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func appendUnique(dst []string, vals ...string) []string {
	for _, v := range vals {
		found := false
		for _, existing := range dst {
			if strings.EqualFold(existing, v) {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, v)
		}
	}
	return dst
}

func writeGzipJSON(path string, payload datasetPayload) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(gz)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		_ = gz.Close()
		return err
	}
	return gz.Close()
}
