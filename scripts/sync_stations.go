//go:build ignore

// sync_stations builds internal/traveldata/data/stations.json.gz by combining:
//   1. Curated V1 baseline rail & coach stations (Amtrak, UK CRS/RARS/NaPTAN, EU UIC/ERA/NeTEx, JP/US bus hubs).
//   2. Optional live OpenTravelData rail/bus POR entries (location_type containing 'R' or 'B')
//      and Wikidata station graph bridges (IATA <-> UIC / CRS / Amtrak / NaPTAN / GTFS / OSM).
//
// Usage:
//
//	go run ./scripts/sync_stations.go            # offline deterministic baseline build
//	go run ./scripts/sync_stations.go --live     # merge live OpenTravelData + Wikidata station feeds
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	optdURL     = "https://raw.githubusercontent.com/opentraveldata/opentraveldata/master/opentraveldata/optd_por_public_all.csv"
	wikidataURL = "https://query.wikidata.org/sparql"
	outPath     = "internal/traveldata/data/stations.json.gz"
)

type stationRecord struct {
	Code     string   `json:"c"`
	Kind     string   `json:"k"` // "rail" | "bus" | "hub"
	Name     string   `json:"n"`
	City     string   `json:"ct"`
	CityCode string   `json:"cc"`
	Country  string   `json:"co"`
	Lat      float64  `json:"la,omitempty"`
	Lon      float64  `json:"lo,omitempty"`
	Timezone string   `json:"tz"`
	UIC      string   `json:"uic,omitempty"`
	CRS      string   `json:"crs,omitempty"`
	ERA      string   `json:"era,omitempty"`
	Amtrak   string   `json:"amtrak,omitempty"`
	NaPTAN   string   `json:"naptan,omitempty"`
	GTFS     string   `json:"gtfs,omitempty"`
	Wikidata string   `json:"wd,omitempty"`
	OSM      string   `json:"osm,omitempty"`
	Aliases  []string `json:"a,omitempty"`
}

type stationDatasetPayload struct {
	GeneratedAt string          `json:"generatedAt"`
	Sources     []string        `json:"sources"`
	Stations    []stationRecord `json:"stations"`
}

func main() {
	live := flag.Bool("live", false, "Fetch and merge live OpenTravelData + Wikidata rail/bus station feeds")
	flag.Parse()

	byCode := make(map[string]stationRecord)
	for _, st := range baselineStations() {
		byCode[strings.ToUpper(st.Code)] = st
	}

	sources := []string{
		"curated-v1-rail-bus-baseline",
		"UIC/ERA/CRS/NaPTAN/Amtrak/GTFS/OSM/Wikidata-bridge",
	}

	if *live {
		client := &http.Client{Timeout: 60 * time.Second}
		if optdStations, err := fetchOPTDRailBus(client); err != nil {
			log.Printf("WARN: OpenTravelData rail/bus fetch failed (%v); continuing with baseline", err)
		} else {
			sources = append(sources, "opentraveldata/optd_por_public_all.csv")
			for _, st := range optdStations {
				key := strings.ToUpper(st.Code)
				if existing, exists := byCode[key]; exists {
					byCode[key] = mergeStation(existing, st)
				} else {
					byCode[key] = st
				}
			}
			log.Printf("Merged %d OpenTravelData rail/bus entries", len(optdStations))
		}

		if wdLinks, err := fetchWikidataStationLinks(client); err != nil {
			log.Printf("WARN: Wikidata station graph fetch failed (%v); continuing", err)
		} else {
			sources = append(sources, "wikidata-sparql-station-graph")
			for code, patch := range wdLinks {
				if existing, exists := byCode[code]; exists {
					byCode[code] = mergeStation(existing, patch)
				}
			}
		}
	}

	list := make([]stationRecord, 0, len(byCode))
	for _, st := range byCode {
		list = append(list, st)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Code < list[j].Code
	})

	if err := writeGzipJSON(outPath, stationDatasetPayload{
		GeneratedAt: "2026-12-21T00:00:00Z",
		Sources:     sources,
		Stations:    list,
	}); err != nil {
		log.Fatalf("Failed to write %s: %v", outPath, err)
	}

	fi, _ := os.Stat(outPath)
	log.Printf("Wrote %s (%d stations, %d bytes)", outPath, len(list), fi.Size())
}

func mergeStation(base, patch stationRecord) stationRecord {
	if base.Name == "" {
		base.Name = patch.Name
	}
	if base.City == "" {
		base.City = patch.City
	}
	if base.CityCode == "" {
		base.CityCode = patch.CityCode
	}
	if base.Country == "" {
		base.Country = patch.Country
	}
	if base.Timezone == "" {
		base.Timezone = patch.Timezone
	}
	if base.Lat == 0 && base.Lon == 0 {
		base.Lat = patch.Lat
		base.Lon = patch.Lon
	}
	if base.UIC == "" {
		base.UIC = patch.UIC
	}
	if base.CRS == "" {
		base.CRS = patch.CRS
	}
	if base.ERA == "" {
		base.ERA = patch.ERA
	}
	if base.Amtrak == "" {
		base.Amtrak = patch.Amtrak
	}
	if base.NaPTAN == "" {
		base.NaPTAN = patch.NaPTAN
	}
	if base.GTFS == "" {
		base.GTFS = patch.GTFS
	}
	if base.Wikidata == "" {
		base.Wikidata = patch.Wikidata
	}
	if base.OSM == "" {
		base.OSM = patch.OSM
	}
	return base
}

func fetchOPTDRailBus(client *http.Client) ([]stationRecord, error) {
	resp, err := client.Get(optdURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	r := csv.NewReader(bufio.NewReaderSize(resp.Body, 256*1024))
	r.Comma = '^'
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
	get := func(rec []string, name string) string {
		if idx, ok := col[name]; ok && idx < len(rec) {
			return strings.TrimSpace(rec[idx])
		}
		return ""
	}

	var out []stationRecord
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		locType := strings.ToUpper(get(rec, "location_type"))
		if !strings.Contains(locType, "R") && !strings.Contains(locType, "B") {
			continue
		}
		code := strings.ToUpper(get(rec, "iata_code"))
		tz := get(rec, "timezone")
		if len(code) != 3 || tz == "" {
			continue
		}
		kind := "rail"
		if strings.Contains(locType, "B") && !strings.Contains(locType, "R") {
			kind = "bus"
		}
		cc := strings.ToUpper(get(rec, "city_code_list"))
		if idx := strings.Index(cc, ","); idx > 0 {
			cc = cc[:idx]
		}
		if cc == "" {
			cc = code
		}
		lat, _ := strconv.ParseFloat(get(rec, "latitude"), 64)
		lon, _ := strconv.ParseFloat(get(rec, "longitude"), 64)
		out = append(out, stationRecord{
			Code:     code,
			Kind:     kind,
			Name:     get(rec, "name"),
			City:     get(rec, "city_name_list"),
			CityCode: cc,
			Country:  get(rec, "country_code"),
			Lat:      lat,
			Lon:      lon,
			Timezone: tz,
		})
	}
	return out, nil
}

func fetchWikidataStationLinks(client *http.Client) (map[string]stationRecord, error) {
	// SPARQL query bridging IATA / Amtrak / UK CRS / UIC / OSM node IDs via Wikidata.
	query := `SELECT ?item ?iata ?uic ?crs ?amtrak WHERE {
  ?item wdt:P238 ?iata .
  OPTIONAL { ?item wdt:P722 ?uic . }
  OPTIONAL { ?item wdt:P4755 ?crs . }
  OPTIONAL { ?item wdt:P4801 ?amtrak . }
  FILTER(BOUND(?uic) || BOUND(?crs) || BOUND(?amtrak))
} LIMIT 500`
	req, err := http.NewRequest(http.MethodGet, wikidataURL+"?format=json&query="+strings.ReplaceAll(query, " ", "%20"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "travel-app-station-sync/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Results struct {
			Bindings []map[string]struct {
				Value string `json:"value"`
			} `json:"bindings"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make(map[string]stationRecord)
	for _, b := range payload.Results.Bindings {
		iata := strings.ToUpper(strings.TrimSpace(b["iata"].Value))
		if iata == "" {
			continue
		}
		out[iata] = stationRecord{
			Code:     iata,
			UIC:      b["uic"].Value,
			CRS:      b["crs"].Value,
			Amtrak:   b["amtrak"].Value,
			Wikidata: strings.TrimPrefix(b["item"].Value, "http://www.wikidata.org/entity/"),
		}
	}
	return out, nil
}

func baselineStations() []stationRecord {
	return []stationRecord{
		// North America (Amtrak, DOT/FRA, GTFS, Greyhound/FlixBus)
		{Code: "NYP", Kind: "rail", Name: "New York Penn Station", City: "New York", CityCode: "NYC", Country: "US", Lat: 40.7506, Lon: -73.9935, Timezone: "America/New_York", Amtrak: "NYP", GTFS: "NYP", Wikidata: "Q656244", OSM: "node/368098268", Aliases: []string{"Moynihan Train Hall", "Penn Station NY"}},
		{Code: "GCT", Kind: "rail", Name: "Grand Central Terminal", City: "New York", CityCode: "NYC", Country: "US", Lat: 40.7527, Lon: -73.9772, Timezone: "America/New_York", GTFS: "GCT", Wikidata: "Q11262", OSM: "way/162780169"},
		{Code: "PABT", Kind: "bus", Name: "New York Port Authority Bus Terminal", City: "New York", CityCode: "NYC", Country: "US", Lat: 40.7569, Lon: -73.9903, Timezone: "America/New_York", GTFS: "PABT", Wikidata: "Q1338036", OSM: "way/250699642", Aliases: []string{"Port Authority", "New York Port Authority"}},
		{Code: "WAS", Kind: "rail", Name: "Washington Union Station", City: "Washington", CityCode: "WAS", Country: "US", Lat: 38.8978, Lon: -77.0063, Timezone: "America/New_York", Amtrak: "WAS", GTFS: "WAS", Wikidata: "Q926731", OSM: "way/43525202"},
		{Code: "BOS", Kind: "rail", Name: "Boston South Station", City: "Boston", CityCode: "BOS", Country: "US", Lat: 42.3519, Lon: -71.0552, Timezone: "America/New_York", Amtrak: "BOS", GTFS: "place-sstat", Wikidata: "Q894589", OSM: "way/24221144"},
		{Code: "BBY", Kind: "rail", Name: "Boston Back Bay Station", City: "Boston", CityCode: "BOS", Country: "US", Lat: 42.3474, Lon: -71.0757, Timezone: "America/New_York", Amtrak: "BBY", GTFS: "place-bbsta"},
		{Code: "PHL", Kind: "rail", Name: "Philadelphia 30th Street Station", City: "Philadelphia", CityCode: "PHL", Country: "US", Lat: 39.9558, Lon: -75.1820, Timezone: "America/New_York", Amtrak: "PHL", GTFS: "PHL", Wikidata: "Q223600"},
		{Code: "BAL", Kind: "rail", Name: "Baltimore Penn Station", City: "Baltimore", CityCode: "BWI", Country: "US", Lat: 39.3074, Lon: -76.6157, Timezone: "America/New_York", Amtrak: "BAL", GTFS: "BAL"},
		{Code: "NWK", Kind: "rail", Name: "Newark Penn Station", City: "Newark", CityCode: "NYC", Country: "US", Lat: 40.7347, Lon: -74.1642, Timezone: "America/New_York", Amtrak: "NWK", GTFS: "NWK"},
		{Code: "CHI", Kind: "rail", Name: "Chicago Union Station", City: "Chicago", CityCode: "CHI", Country: "US", Lat: 41.8787, Lon: -87.6403, Timezone: "America/Chicago", Amtrak: "CHI", GTFS: "CHI", Wikidata: "Q1071950"},
		{Code: "LAX", Kind: "rail", Name: "Los Angeles Union Station", City: "Los Angeles", CityCode: "LAX", Country: "US", Lat: 34.0562, Lon: -118.2365, Timezone: "America/Los_Angeles", Amtrak: "LAX", GTFS: "LAUS", Wikidata: "Q1430502"},
		{Code: "SFC", Kind: "bus", Name: "San Francisco Salesforce Transit Center", City: "San Francisco", CityCode: "SFO", Country: "US", Lat: 37.7897, Lon: -122.3962, Timezone: "America/Los_Angeles", GTFS: "SFC"},
		{Code: "SEA", Kind: "hub", Name: "Seattle King Street / Greyhound Station", City: "Seattle", CityCode: "SEA", Country: "US", Lat: 47.5984, Lon: -122.3299, Timezone: "America/Los_Angeles", Amtrak: "SEA", GTFS: "SEA", Aliases: []string{"Seattle Greyhound Station", "King Street Station"}},
		{Code: "VAC", Kind: "hub", Name: "Vancouver Pacific Central Station", City: "Vancouver", CityCode: "YVR", Country: "CA", Lat: 49.2737, Lon: -123.0979, Timezone: "America/Vancouver", Amtrak: "VAC", GTFS: "VAC", Aliases: []string{"Vancouver Pacific Central"}},
		{Code: "TWO", Kind: "rail", Name: "Toronto Union Station", City: "Toronto", CityCode: "YTO", Country: "CA", Lat: 43.6453, Lon: -79.3806, Timezone: "America/Toronto", Amtrak: "TWO", GTFS: "UN"},
		{Code: "MTR", Kind: "rail", Name: "Montreal Central Station", City: "Montreal", CityCode: "YMQ", Country: "CA", Lat: 45.5000, Lon: -73.5667, Timezone: "America/Toronto", Amtrak: "MTR", GTFS: "GARE_CENTRALE"},

		// UK & Eurostar (CRS / RARS / NaPTAN / UIC / ERA)
		{Code: "STP", Kind: "rail", Name: "London St Pancras Intl", City: "London", CityCode: "LON", Country: "GB", Lat: 51.5319, Lon: -0.1263, Timezone: "Europe/London", UIC: "7015400", CRS: "STP", ERA: "GB00001", NaPTAN: "9100STPANCI", Wikidata: "Q800368", OSM: "way/169028353", Aliases: []string{"St Pancras International", "QQS"}},
		{Code: "QQS", Kind: "rail", Name: "London St Pancras Intl (UIC/IATA QQS)", City: "London", CityCode: "LON", Country: "GB", Lat: 51.5319, Lon: -0.1263, Timezone: "Europe/London"},
		{Code: "KGX", Kind: "rail", Name: "London King's Cross", City: "London", CityCode: "LON", Country: "GB", Lat: 51.5308, Lon: -0.1238, Timezone: "Europe/London", UIC: "7061210", CRS: "KGX", NaPTAN: "9100KNGX"},
		{Code: "EUS", Kind: "rail", Name: "London Euston", City: "London", CityCode: "LON", Country: "GB", Lat: 51.5282, Lon: -0.1337, Timezone: "Europe/London", UIC: "7014440", CRS: "EUS", NaPTAN: "9100EUSTON"},
		{Code: "PAD", Kind: "rail", Name: "London Paddington", City: "London", CityCode: "LON", Country: "GB", Lat: 51.5154, Lon: -0.1755, Timezone: "Europe/London", UIC: "7030870", CRS: "PAD", NaPTAN: "9100PADTON"},
		{Code: "VIC", Kind: "hub", Name: "London Victoria Station / Coach Station", City: "London", CityCode: "LON", Country: "GB", Lat: 51.4952, Lon: -0.1439, Timezone: "Europe/London", CRS: "VIC", NaPTAN: "9100VICTRIC", Aliases: []string{"Victoria Coach Station"}},
		{Code: "EDB", Kind: "rail", Name: "Edinburgh Waverley", City: "Edinburgh", CityCode: "EDI", Country: "GB", Lat: 55.9520, Lon: -3.1899, Timezone: "Europe/London", UIC: "7093280", CRS: "EDB", NaPTAN: "9100EDINBUR"},
		{Code: "MAN", Kind: "rail", Name: "Manchester Piccadilly", City: "Manchester", CityCode: "MAN", Country: "GB", Lat: 53.4774, Lon: -2.2309, Timezone: "Europe/London", CRS: "MAN", NaPTAN: "9100MNCRPIC"},

		// Continental Europe (UIC / ERA / NeTEx / SIRI)
		{Code: "XPG", Kind: "rail", Name: "Paris Gare du Nord", City: "Paris", CityCode: "PAR", Country: "FR", Lat: 48.8809, Lon: 2.3553, Timezone: "Europe/Paris", UIC: "8727100", ERA: "FR00001", GTFS: "StopArea:OCE87271007", Wikidata: "Q623716", OSM: "way/25560602", Aliases: []string{"Paris Nord", "Gare du Nord"}},
		{Code: "PLY", Kind: "rail", Name: "Paris Gare de Lyon", City: "Paris", CityCode: "PAR", Country: "FR", Lat: 48.8443, Lon: 2.3744, Timezone: "Europe/Paris", UIC: "8768600", ERA: "FR00002", Wikidata: "Q742523"},
		{Code: "XDB", Kind: "rail", Name: "Lille Europe", City: "Lille", CityCode: "LIL", Country: "FR", Lat: 50.6392, Lon: 3.0757, Timezone: "Europe/Paris", UIC: "8722326"},
		{Code: "ZYA", Kind: "rail", Name: "Amsterdam Centraal", City: "Amsterdam", CityCode: "AMS", Country: "NL", Lat: 52.3791, Lon: 4.9003, Timezone: "Europe/Amsterdam", UIC: "8400058", Wikidata: "Q50719"},
		{Code: "ZYR", Kind: "rail", Name: "Brussels Midi / Zuid", City: "Brussels", CityCode: "BRU", Country: "BE", Lat: 50.8357, Lon: 4.3365, Timezone: "Europe/Brussels", UIC: "8814001", Wikidata: "Q800592"},
		{Code: "FRX", Kind: "rail", Name: "Frankfurt (Main) Hbf", City: "Frankfurt", CityCode: "FRA", Country: "DE", Lat: 50.1071, Lon: 8.6638, Timezone: "Europe/Berlin", UIC: "8000105", Wikidata: "Q174719"},
		{Code: "QPP", Kind: "rail", Name: "Berlin Hbf", City: "Berlin", CityCode: "BER", Country: "DE", Lat: 52.5251, Lon: 13.3694, Timezone: "Europe/Berlin", UIC: "8011160", Wikidata: "Q623363"},
		{Code: "ZMU", Kind: "rail", Name: "Munich Hbf", City: "Munich", CityCode: "MUC", Country: "DE", Lat: 48.1402, Lon: 11.5600, Timezone: "Europe/Berlin", UIC: "8000261"},
		{Code: "ZDH", Kind: "rail", Name: "Zurich HB", City: "Zurich", CityCode: "ZRH", Country: "CH", Lat: 47.3779, Lon: 8.5402, Timezone: "Europe/Zurich", UIC: "8503000"},
		{Code: "XRJ", Kind: "rail", Name: "Roma Termini", City: "Rome", CityCode: "ROM", Country: "IT", Lat: 41.9009, Lon: 12.5020, Timezone: "Europe/Rome", UIC: "8308409"},
		{Code: "XJN", Kind: "rail", Name: "Madrid Atocha", City: "Madrid", CityCode: "MAD", Country: "ES", Lat: 40.4065, Lon: -3.6908, Timezone: "Europe/Madrid", UIC: "7160000"},
		{Code: "YJB", Kind: "rail", Name: "Barcelona Sants", City: "Barcelona", CityCode: "BCN", Country: "ES", Lat: 41.3792, Lon: 2.1402, Timezone: "Europe/Madrid", UIC: "7171801"},

		// Asia (Shinkansen / JR / major hubs)
		{Code: "TYO", Kind: "rail", Name: "Tokyo Station / Shinjuku Hub", City: "Tokyo", CityCode: "TYO", Country: "JP", Lat: 35.6812, Lon: 139.7671, Timezone: "Asia/Tokyo", GTFS: "JP:TYO", Wikidata: "Q211820"},
		{Code: "OSA", Kind: "rail", Name: "Shin-Osaka Station", City: "Osaka", CityCode: "OSA", Country: "JP", Lat: 34.7335, Lon: 135.5003, Timezone: "Asia/Tokyo", GTFS: "JP:OSA"},
		{Code: "UKY", Kind: "rail", Name: "Kyoto Station", City: "Kyoto", CityCode: "OSA", Country: "JP", Lat: 34.9858, Lon: 135.7588, Timezone: "Asia/Tokyo", GTFS: "JP:KYO"},
	}
}

func writeGzipJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	enc := json.NewEncoder(gz)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		gz.Close()
		return err
	}
	return gz.Close()
}
