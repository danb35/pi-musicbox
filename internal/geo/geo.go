// Package geo finds a town by name, to set the music box's location and
// time zone without typing coordinates (DESIGN.md §6.5).
//
// The data is GeoNames' cities15000 (cities over 15,000 people), trimmed by
// tools/geonames-cities.py and embedded. Data © GeoNames (geonames.org),
// CC BY 4.0.
package geo

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

//go:embed cities.tsv.gz
var data []byte

// Attribution must be shown wherever the results are (CC BY 4.0).
const Attribution = "City data © GeoNames (geonames.org), CC BY 4.0"

// City is a search result.
type City struct {
	Name       string  `json:"name"`
	Region     string  `json:"region,omitempty"` // state/province code where it's readable (e.g. "IL")
	Country    string  `json:"country"`          // ISO 3166 code
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Timezone   string  `json:"timezone"`
	Population int     `json:"population"`
	Label      string  `json:"label"` // "Springfield, IL, US"
}

type entry struct {
	City
	key    string // folded name
	keyAlt string // folded ASCII name
}

var (
	once    sync.Once
	entries []entry
)

func load() {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return
	}
	sc := bufio.NewScanner(zr)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != 8 {
			continue
		}
		var c City
		c.Name, c.Country, c.Timezone = f[0], f[2], f[6]
		c.Lat, _ = strconv.ParseFloat(f[4], 64)
		c.Lon, _ = strconv.ParseFloat(f[5], 64)
		c.Population, _ = strconv.Atoi(f[7])
		if readableRegion(f[3]) {
			c.Region = f[3]
		}
		c.Label = c.Name
		if c.Region != "" {
			c.Label += ", " + c.Region
		}
		c.Label += ", " + c.Country
		entries = append(entries, entry{City: c, key: fold(f[0]), keyAlt: fold(f[1])})
	}
}

// readableRegion keeps admin1 codes people recognise (US states, Canadian
// provinces, Australian states): letters only. Elsewhere GeoNames uses
// numeric codes, which mean nothing in a label.
func readableRegion(s string) bool {
	if s == "" || len(s) > 3 {
		return false
	}
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

// fold lower-cases and strips common Latin diacritics, so "munchen" finds
// München and "sao paulo" finds São Paulo.
func fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if m, ok := latin[r]; ok {
			b.WriteString(m)
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' {
			b.WriteRune(r)
		} else if r == '-' || r == '\'' || r == '.' {
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

var latin = map[rune]string{}

func init() {
	for base, chars := range map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ďđ", "e": "èéêëēĕėęě", "g": "ĝğġģ",
		"h": "ĥħ", "i": "ìíîïĩīĭįı", "j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņňŉ",
		"o": "òóôõöøōŏő", "r": "ŕŗř", "s": "śŝşšș", "t": "ţťŧț", "u": "ùúûüũūŭůűų",
		"w": "ŵ", "y": "ýÿŷ", "z": "źżž", "ae": "æ", "oe": "œ", "ss": "ß", "th": "þ",
	} {
		for _, r := range chars {
			latin[r] = base
		}
	}
}

// Search returns up to limit towns matching q, best first: exact name,
// then names starting with q, then a word starting with q; ties go to the
// larger town. "springfield, il" narrows by region or country code.
func Search(q string, limit int) []City {
	once.Do(load)
	name, place, _ := strings.Cut(q, ",")
	key, where := fold(name), strings.ToUpper(strings.TrimSpace(place))
	if len(key) < 2 {
		return []City{}
	}
	type hit struct {
		i, score int
	}
	var hits []hit
	for i := range entries {
		e := &entries[i]
		s := score(e.key, key)
		if alt := score(e.keyAlt, key); alt < s {
			s = alt
		}
		if s > 2 {
			continue
		}
		if where != "" && !strings.HasPrefix(e.Region, where) && !strings.HasPrefix(e.Country, where) {
			continue
		}
		hits = append(hits, hit{i, s})
	}
	// Entries are stored most populous first, so a stable sort by score
	// keeps bigger towns first within each score.
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].score < hits[b].score })
	out := []City{}
	for _, h := range hits {
		if len(out) == limit {
			break
		}
		out = append(out, entries[h.i].City)
	}
	return out
}

func score(name, q string) int {
	switch {
	case name == q:
		return 0
	case strings.HasPrefix(name, q):
		return 1
	case strings.Contains(" "+name, " "+q):
		return 2
	}
	return 3
}
