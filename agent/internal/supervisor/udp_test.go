package supervisor

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"agent/internal/manifest"
)

const udpServer = "id: udp\nstart: run\nport: 27015\nprotocol: udp\n"

func TestUDPServerRunsWhileItsProgramDoes(t *testing.T) {
	e := newEnv(t)
	c := e.config()
	udpBusy := false
	c.UDPFree = func(int) bool { return !udpBusy }
	e.open(c)
	e.probe = errors.New("nothing answers TCP")
	e.add(udpServer)
	// The same number for TCP does not clash.
	e.add("id: web\nstart: run\nport: 27015\n")
	e.start("web")
	udpBusy = true
	var invalid Invalid
	if _, err := e.s.Start("udp"); !errors.As(err, &invalid) || !strings.Contains(invalid.Issues[0].Message, "UDP port 27015") {
		t.Fatal(err)
	}
	udpBusy = false
	e.start("udp")
	e.after(time.Second)
	if i := e.want("udp", Running); !i.UDP {
		t.Fatalf("%+v", i)
	}
	// A new agent does not start to ask the port.
	e.reopen()
	e.after(time.Minute)
	e.want("udp", Running)
	if _, err := e.s.Create(strings.Replace(udpServer, "id: udp", "id: second", 1)); err != nil {
		t.Fatal(err)
	}
	if i := e.want("second", Stopped); !slices.ContainsFunc(i.Issues, func(i manifest.Issue) bool { return i.Code == "port_shared" }) {
		t.Fatalf("%+v", i.Issues)
	}
}
