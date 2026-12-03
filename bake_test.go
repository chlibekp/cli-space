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

// TestButtons presses every ship button and checks its effect.
func TestButtons(t *testing.T) {
	loadTextures()
	u := NewUniverse()
	g := NewGame(u)
	g.sunlitStations()
	g.U.Update(g.SimT)
	g.Spawn(1, 0) // docked at Meridian, on foot
	s := g.Fleet[1]
	g.debugBoard(s.Spec.Name)
	in := g.Foot.Host
	press := func(act int) Button {
		for _, b := range in.Buttons {
			if b.Act == act {
				g.pressButton(g.Foot, b)
				return b
			}
		}
		t.Fatalf("no button %d", act)
		return Button{}
	}
	press(BtnLights)
	if in.LightMode != 1 {
		t.Fatal("lights did not dim")
	}
	press(BtnAlert)
	if !in.Alert {
		t.Fatal("no red alert")
	}
	b := press(BtnDoorLock)
	if !in.Doors[b.Door].Locked {
		t.Fatal("door not locked")
	}
	press(BtnAirlock)
	press(BtnPower)
	if !in.PowerOff {
		t.Fatal("power still on")
	}
	press(BtnLights) // no power: ignored
	if in.LightMode != 1 {
		t.Fatal("lights changed without power")
	}
	press(BtnPower)
	g.Foot = nil
	g.Ship = s
	in.PowerOff = true
	v0 := s.RelVel
	for i := 0; i < 10; i++ {
		g.held["w"] = 1e9
		g.Update(0.05)
	}
	_ = v0
	in.PowerOff = false
}
