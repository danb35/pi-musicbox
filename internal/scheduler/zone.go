package scheduler

import (
	"os"
	"strings"
	"sync"
	"time"
)

// SystemZone is the system's time zone with its real name, used until a
// location is set. Go names time.Local "Local", which browsers reject as a
// time zone (issue #33), so read the name from /etc/localtime instead.
var SystemZone = sync.OnceValue(func() *time.Location {
	return zoneNamed(os.Getenv("TZ"), "/etc/localtime", "/etc/timezone")
})

func zoneNamed(env, localtime, timezoneFile string) *time.Location {
	var names []string
	if env != "" && !strings.HasPrefix(env, ":") {
		names = append(names, env)
	}
	if target, err := os.Readlink(localtime); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			names = append(names, target[i+len("zoneinfo/"):])
		}
	}
	if b, err := os.ReadFile(timezoneFile); err == nil {
		names = append(names, strings.TrimSpace(string(b)))
	}
	for _, n := range names {
		if loc, err := time.LoadLocation(n); err == nil && n != "" && n != "Local" {
			return loc
		}
	}
	return time.UTC
}
