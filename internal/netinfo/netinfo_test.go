package netinfo

import (
	"os"
	"testing"

	"pgregory.net/rapid"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProcNetRoute(t *testing.T) {
	r := read(t, "route.txt")
	if got := ProcNetRoute(r); got != "eth0" {
		t.Fatalf("iface = %q, want eth0 (lowest metric)", got)
	}
	if got := ProcNetRouteGateway(r); got != "192.168.1.1" {
		t.Fatalf("gateway = %q", got)
	}
	if ProcNetRoute("") != "" || ProcNetRouteGateway("header only\n") != "" {
		t.Fatal("empty input must give empty result")
	}
}

func TestProcNetDev(t *testing.T) {
	got := ProcNetDev(read(t, "dev.txt"))
	if got["lo"] != (Counters{100, 100}) || got["wlan0"] != (Counters{5000, 3000}) || len(got) != 3 {
		t.Fatalf("%+v", got)
	}
}

func TestVirtualInterfaces(t *testing.T) {
	for _, n := range []string{"lo", "docker0", "veth12ab", "br-3f2", "tailscale0", "wg0", "virbr0"} {
		if !IsVirtualInterface(n) {
			t.Errorf("%s should be virtual", n)
		}
	}
	for _, n := range []string{"wlan0", "wlp13s0", "eth0", "enp3s0", "en0"} {
		if IsVirtualInterface(n) {
			t.Errorf("%s should be physical", n)
		}
	}
}

// Regression: summing every interface counted docker/VPN traffic twice.
func TestPickCountersExcludesVirtual(t *testing.T) {
	all := ProcNetDev(read(t, "dev.txt"))
	if c := pickCounters(all, "wlan0"); c != (Counters{5000, 3000}) {
		t.Fatalf("default iface: %+v", c)
	}
	if c := pickCounters(all, ""); c != (Counters{5000, 3000}) {
		t.Fatalf("fallback must skip lo/docker0: %+v", c)
	}
	if c := pickCounters(all, "docker0"); c != (Counters{5000, 3000}) {
		t.Fatalf("a virtual default iface falls back: %+v", c)
	}
}

func TestDeltaCounterReset(t *testing.T) {
	rx, tx := Delta(Counters{1000, 500}, Counters{100, 900})
	if rx != 0 || tx != 400 {
		t.Fatalf("rx=%d tx=%d", rx, tx)
	}
	rapid.Check(t, func(t *rapid.T) {
		a := Counters{rapid.Uint64().Draw(t, "a"), rapid.Uint64().Draw(t, "b")}
		b := Counters{rapid.Uint64().Draw(t, "c"), rapid.Uint64().Draw(t, "d")}
		rx, tx := Delta(a, b)
		if rx > b.Rx || tx > b.Tx {
			t.Fatalf("delta larger than the counter: %d %d", rx, tx)
		}
	})
}

func TestWinDefaultRoute(t *testing.T) {
	out := "IPv4 Route Table\r\n  0.0.0.0          0.0.0.0      10.0.0.1     10.0.0.20     50\r\n  0.0.0.0          0.0.0.0  192.168.1.1  192.168.1.20     25\r\n"
	gw, ip := WinDefaultRoute(out)
	if gw != "192.168.1.1" || ip != "192.168.1.20" {
		t.Fatal(gw, ip)
	}
}

func TestNetstat(t *testing.T) {
	c, ok := NetstatWin("Estadísticas de interfaz\r\n\r\n                Recibidos     Enviados\r\nBytes          123456         7890\r\nUnicast          10   20  \r\n")
	if !ok || c != (Counters{123456, 7890}) {
		t.Fatal(c, ok)
	}
	mac := "Name  Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts Oerrs     Obytes  Coll\nen0   1500  <Link#6>    aa:bb:cc:dd:ee:ff   100     0     5000       90     0     3000     0\nen0   1500  192.168.1     192.168.1.20       100     -     5000       90     -     3000     -\n"
	c, ok = NetstatMac(mac, "en0")
	if !ok || c != (Counters{5000, 3000}) {
		t.Fatal(c, ok)
	}
}
