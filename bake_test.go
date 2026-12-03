package main

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestBakeTimes reports light-map bake times; set CLI_SPACE_BAKE=1 to run it.
func TestBakeTimes(t *testing.T) {
	if os.Getenv("CLI_SPACE_BAKE") == "" {
		t.Skip("set CLI_SPACE_BAKE=1 to time light-map bakes")
	}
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

// TestAutoDock flies each ship from Meridian orbit to a gate with the
// docking computer, walks off and back, and undocks.
func TestAutoDock(t *testing.T) {
	if err := loadTextures(); err != nil {
		t.Fatal(err)
	}
	for si := range ShipSpecs {
		u := NewUniverse()
		g := NewGame(u)
		g.sunlitStations()
		g.U.Update(g.SimT)
		g.Spawn(si, 1)
		s := g.Ship
		g.RequestDock()
		if s.DockReq == nil {
			t.Fatalf("%s: no clearance: %v", s.Spec.Name, g.Msgs)
		}
		g.RequestDock() // docking computer
		simT := 0.0
		for s.Docked == nil && simT < 900 {
			g.Update(0.05)
			simT += 0.05
		}
		if s.Docked == nil {
			t.Log(g.Msgs)
			t.Fatalf("%s: not docked after %.0f s (phase %d)", s.Spec.Name, simT, s.dockPhase)
		}
		t.Logf("%s docked at gate %s in %.0f s", s.Spec.Name, s.Docked.Ports[s.DockPort].Name, simT)
		g.LeaveSeat()
		if g.Foot == nil {
			t.Fatalf("%s: could not leave seat", s.Spec.Name)
		}
		for i := 0; i < 20; i++ {
			g.Update(0.05)
		}
		g.Foot = nil
		g.RequestDock()
		if s.Docked != nil {
			t.Fatalf("%s: undock failed", s.Spec.Name)
		}
		for i := 0; i < 20; i++ {
			g.Update(0.05)
		}
	}
}
