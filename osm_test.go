package main

import (
	"testing"
	"time"
)

func TestOSMCityLoad(t *testing.T) {
	for _, e := range osmCities() {
		t0 := time.Now()
		c, err := parseOSMCity(e.key)
		if err != nil {
			t.Fatalf("%s: %v", e.key, err)
		}
		if len(c.bld) == 0 || len(c.segs) == 0 {
			t.Fatalf("%s: empty city", e.key)
		}
		t.Logf("%s: %d buildings, %d road segments, %d trees, %d lamps, max height %.0f m, loaded in %v",
			e.key, len(c.bld), len(c.segs), len(c.trees), len(c.lamps), c.maxH, time.Since(t0))
	}
}
