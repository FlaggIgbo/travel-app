package traveldata

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed data/stations.json.gz
var embeddedStationsGZ []byte

// StationRecord represents a rail or bus terminal bridged from native IDs
// (Amtrak, UIC, ERA, UK CRS/NaPTAN, GTFS, Wikidata/OSM) to a metro CityCode and IANA timezone.
type StationRecord struct {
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

type embeddedStationDatasetPayload struct {
	GeneratedAt string          `json:"generatedAt"`
	Sources     []string        `json:"sources"`
	Stations    []StationRecord `json:"stations"`
}

var (
	globalStationsByKey  map[string]StationRecord // primary code, UIC, CRS, ERA, Amtrak, NaPTAN, GTFS (upper)
	globalStationsByName map[string]StationRecord // lowercase exact station name / alias
)

func init() {
	loadEmbeddedStations()
	optionalExternalStationResolver = resolveStationFromRegistry
}

func loadEmbeddedStations() {
	globalStationsByKey = make(map[string]StationRecord, 256)
	globalStationsByName = make(map[string]StationRecord, 256)

	if len(embeddedStationsGZ) == 0 {
		return
	}
	gz, err := gzip.NewReader(bytes.NewReader(embeddedStationsGZ))
	if err != nil {
		return
	}
	defer gz.Close()

	var payload embeddedStationDatasetPayload
	if err := json.NewDecoder(gz).Decode(&payload); err != nil {
		return
	}

	for _, st := range payload.Stations {
		st.Code = strings.ToUpper(strings.TrimSpace(st.Code))
		st.CityCode = strings.ToUpper(strings.TrimSpace(st.CityCode))
		if st.Code == "" || st.Timezone == "" {
			continue
		}
		if st.CityCode == "" {
			st.CityCode = st.Code
		}
		for _, k := range []string{st.Code, st.UIC, st.CRS, st.ERA, st.Amtrak, st.NaPTAN, st.GTFS} {
			uk := strings.ToUpper(strings.TrimSpace(k))
			if uk != "" {
				if _, exists := globalStationsByKey[uk]; !exists {
					globalStationsByKey[uk] = st
				}
			}
		}
		if n := strings.ToLower(strings.TrimSpace(st.Name)); n != "" {
			globalStationsByName[n] = st
		}
		for _, alias := range st.Aliases {
			if a := strings.ToLower(strings.TrimSpace(alias)); a != "" {
				globalStationsByName[a] = st
			}
		}
	}
}

func resolveStationFromRegistry(upperCode, nameOrCity string) (LocationResolution, bool) {
	if upperCode != "" {
		if st, ok := globalStationsByKey[upperCode]; ok {
			return stationToResolution(st), true
		}
	}
	if trimmed := strings.ToLower(strings.TrimSpace(nameOrCity)); trimmed != "" {
		if st, ok := globalStationsByName[trimmed]; ok {
			return stationToResolution(st), true
		}
	}
	return LocationResolution{}, false
}

func stationToResolution(st StationRecord) LocationResolution {
	return LocationResolution{
		Code:         st.Code,
		Name:         st.Name,
		CityCode:     st.CityCode,
		IANATimezone: st.Timezone,
		Kind:         "station",
		Source:       "stations_dataset",
	}
}

// LookupStation returns the embedded StationRecord by code, native rail/bus ID (UIC, CRS, NaPTAN, Amtrak, GTFS), or name.
func LookupStation(codeOrID string) (StationRecord, bool) {
	key := strings.ToUpper(strings.TrimSpace(codeOrID))
	if st, ok := globalStationsByKey[key]; ok {
		return st, true
	}
	if st, ok := globalStationsByName[strings.ToLower(strings.TrimSpace(codeOrID))]; ok {
		return st, true
	}
	return StationRecord{}, false
}
