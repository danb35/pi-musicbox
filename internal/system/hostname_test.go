package system

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestValidHostname(t *testing.T) {
	for _, ok := range []string{"music", "front-yard", "a", "box2"} {
		if err := ValidHostname(ok); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Music", "-a", "a-", "a.b", "a b", strings.Repeat("a", 64)} {
		if ValidHostname(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSetHostnameTellsAvahi(t *testing.T) {
	var cmds []string
	r := func(_ context.Context, name string, args ...string) error {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		if name == "avahi-set-host-name" {
			return errors.New("denied")
		}
		return nil
	}
	err := SetHostname(context.Background(), "yard", r)
	if len(cmds) != 2 || cmds[0] != "hostnamectl set-hostname yard" || cmds[1] != "avahi-set-host-name yard" {
		t.Errorf("commands %q", cmds)
	}
	if err == nil || !strings.Contains(err.Error(), "mDNS") {
		t.Errorf("err %v", err)
	}
}
