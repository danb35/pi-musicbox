package scheduler

import (
	"os"
	"path/filepath"
	"testing"
)

func TestZoneNamed(t *testing.T) {
	dir := t.TempDir()
	lt := filepath.Join(dir, "localtime")
	os.Symlink("/usr/share/zoneinfo/America/New_York", lt)
	tzf := filepath.Join(dir, "timezone")
	os.WriteFile(tzf, []byte("Europe/London\n"), 0o644)
	none := filepath.Join(dir, "missing")

	for _, c := range []struct{ env, lt, tzf, want string }{
		{"Asia/Tokyo", lt, tzf, "Asia/Tokyo"},
		{"", lt, tzf, "America/New_York"},
		{"", none, tzf, "Europe/London"},
		{"", none, none, "UTC"},
		{"Not/AZone", none, none, "UTC"},
	} {
		if got := zoneNamed(c.env, c.lt, c.tzf).String(); got != c.want {
			t.Errorf("zoneNamed(%q, %s, %s) = %s, want %s", c.env, c.lt, c.tzf, got, c.want)
		}
	}
}
