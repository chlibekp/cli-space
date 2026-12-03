package main

import (
	"fmt"
	"testing"
	"time"
)

func TestBakeTimes(t *testing.T) {
	loadTextures()
	u := NewUniverse()
	for _, sp := range ShipSpecs {
		in := BuildShipInterior(sp)
		t0 := time.Now()
		in.Bake()
		fmt.Printf("%-16s boxes %5d lights %4d bake %v\n", sp.Name, len(in.Boxes), len(in.Lights), time.Since(t0))
	}
	for _, n := range []string{"Meridian Station", "Selene Relay", "Ares Gate"} {
		si := BuildStation(u.Find(n))
		t0 := time.Now()
		si.Int.Bake()
		fmt.Printf("%-16s boxes %5d lights %4d bake %v\n", n, len(si.Int.Boxes), len(si.Int.Lights), time.Since(t0))
	}
}
