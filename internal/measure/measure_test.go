package measure

import (
	"encoding/json"
	"testing"
	"time"
)

func TestJSONRoundTripKeepsZeroValues(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	in := Of(0, "nl80211").Via("StationInfo").Timed(at, 1500*time.Microsecond)
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"measured","value":0,"source":"nl80211","method":"StationInfo","at":"2026-01-02T03:04:05Z","tookMs":1.5}`
	if string(b) != want {
		t.Fatalf("got %s", b)
	}
	var out M[int]
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if v, ok := out.Get(); !ok || v != 0 || !out.At.Equal(at) || out.Took != 1500*time.Microsecond || !SameOrigin(in, out) {
		t.Fatalf("round trip: %+v", out)
	}
}

func TestUnmarshalDefensive(t *testing.T) {
	for _, s := range []string{`{"kind":"measured"}`, `{"kind":"from-the-future","value":3}`} {
		var m M[int]
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
		if m.OK() {
			t.Fatalf("%s should not be OK: %+v", s, m)
		}
	}
	var d M[int]
	_ = json.Unmarshal([]byte(`{"kind":"denied","reason":"polkit"}`), &d)
	if d.Kind != Denied || d.OK() {
		t.Fatalf("%+v", d)
	}
}

func TestStats(t *testing.T) {
	l := Stats([]float64{10, 30, 20, -1}, 1)
	if l.Median != 20 || l.Min != 10 || l.P90 != 30 || l.Jitter != 15 || l.Lost != 1 || len(l.Samples) != 3 {
		t.Fatalf("%+v", l)
	}
	if e := Stats(nil, 3); e.Median != -1 || e.LossRatio() != 1 {
		t.Fatalf("%+v", e)
	}
}
