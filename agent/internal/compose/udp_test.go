package compose

import (
	"slices"
	"testing"
)

func TestUDPPorts(t *testing.T) {
	load := func(text string) Project {
		return Load(Source{ID: "x", Dir: t.TempDir(), Text: map[string]string{File: text}})
	}
	codes := func(p Project) (out []string) {
		for _, i := range p.Issues {
			if i.Code != "image_missing" {
				out = append(out, i.Code)
			}
		}
		return out
	}

	p := load("services: {web: {image: g, ports: ['27015:27015/udp']}}\n")
	if p.Port != 27015 || !p.UDP || !slices.Equal(p.UDPPorts, []int{27015}) || len(p.Ports) != 0 || len(codes(p)) != 0 {
		t.Fatalf("%+v", p)
	}
	// TCP can be asked, so it is preferred. The same number for both protocols is fine.
	p = load("services: {web: {image: g, ports: ['27015/udp', '27015', '8080/udp']}}\n")
	if p.Port != 27015 || p.UDP || !slices.Equal(p.Ports, []int{27015}) || !slices.Equal(p.UDPPorts, []int{8080, 27015}) {
		t.Fatalf("%+v", p)
	}
	p = load("services: {a: {image: g, ports: ['53/udp']}, b: {image: g, ports: ['53/udp', '7070/udp']}}\n")
	if got := codes(p); !slices.Contains(got, "port_shared") || !slices.Contains(got, "port_low") || slices.Contains(got, "port_reserved") {
		t.Fatal(got)
	}
	// x-phone-host chooses a UDP port without a health address, which only TCP has.
	p = load("x-phone-host: {port: 9000, protocol: udp, health: /ok}\nservices: {web: {image: g, ports: ['8080']}}\n")
	if p.Port != 9000 || !p.UDP || p.Health != "" || !slices.Contains(codes(p), "health_udp") || !slices.Equal(p.UDPPorts, []int{9000}) {
		t.Fatalf("%+v %v", p, codes(p))
	}
	p = load("services: {web: {image: g, ports: ['7777/udp'], healthcheck: {test: [CMD, ok]}}}\n")
	if s := p.Services[0]; !s.UDP || s.Check == nil {
		t.Fatalf("%+v", s)
	}
}
