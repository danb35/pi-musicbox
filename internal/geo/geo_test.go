package geo

import "testing"

func TestSearch(t *testing.T) {
	r := Search("springfield", 5)
	if len(r) != 5 || r[0].Label != "Springfield, MO, US" || r[0].Timezone != "America/Chicago" {
		t.Fatalf("springfield: %+v", r)
	}
	if r := Search("springfield, il", 3); len(r) != 1 || r[0].Region != "IL" || r[0].Lat < 39 || r[0].Lat > 40 {
		t.Errorf("springfield, il: %+v", r)
	}
	if r := Search("zurich", 1); len(r) != 1 || r[0].Name != "Zürich" {
		t.Errorf("zurich (accent folding): %+v", r)
	}
	if r := Search("são paulo", 1); len(r) != 1 || r[0].Country != "BR" || r[0].Timezone != "America/Sao_Paulo" {
		t.Errorf("são paulo: %+v", r)
	}
	if r := Search("york", 3); r[0].Name != "York" && r[0].Name != "New York City" {
		t.Errorf("york first: %+v", r[0])
	}
	if r := Search("x", 5); len(r) != 0 {
		t.Errorf("one letter: %d results", len(r))
	}
	if r := Search("qqqzzz", 5); len(r) != 0 {
		t.Errorf("nonsense: %+v", r)
	}
	if r := Search("berlin", 3); r[0].Label != "Berlin, DE" {
		t.Errorf("numeric region shouldn't show: %+v", r[0])
	}
}
