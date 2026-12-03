# CLI SPACE

A space flight sim that runs entirely in your terminal. Every frame is ray traced
on the CPU and drawn with characters: half-block `▀` cells in 24-bit colour, with
fallbacks for 256 colours, ASCII and monochrome.

Space is shown at real scale. Planets sit where they really are right now (JPL
orbital elements, IAU rotation models), so Earth's day/night line and the Moon's
phase match the real sky at the current UTC time. Distances are real too: the
Moon is about 1.3 light-seconds away and Proxima Centauri is 4.24 light years.

## Features

- **The real Solar System**: Sun, all eight planets, Pluto, and the major moons.
  Each has its real radius, flattening, axial tilt, rotation and orbit.
- **Earth** uses NASA Blue Marble imagery and a land/ocean mask. It has Rayleigh
  and Mie atmospheric scattering, sunsets, a moving cloud layer with cloud shadows,
  ocean sun glint, and night-side city lights.
- **About 180 real cities**, labelled at their real coordinates. From close up,
  city lights break up into towns, districts and arterial roads. You can quantum
  straight to any city.
- **Procedural detail** on every other world: lunar maria and craters, Valles
  Marineris and the polar caps on Mars, Jupiter's belts and the Great Red Spot,
  Saturn's rings with shadows. Eclipses and planetshine are included.
- **Nearby stars** at their real positions: Alpha Centauri, Proxima Centauri b,
  Barnard's Star, Sirius, Epsilon Eridani, Tau Ceti, TRAPPIST-1 (seven planets),
  Vega, Betelgeuse and more. The background sky is about 9,000 stars plus the
  Milky Way, with correct parallax when you jump between systems.
- **Three ships**, all original designs: the Kestrel F7 light fighter, the
  Wayfarer X3 long-range explorer and the Atlas Hauler. Each has a 3D mesh,
  engine glow and nav lights.
- **Flight model**: Newtonian physics with patched-conic gravity. Coupled
  flight assist holds you in orbit, in the planet's co-rotating air or locked
  to a station; decoupled mode is pure inertia. The atmosphere has drag and
  re-entry heating, and you can land on or crash into surfaces.
- **Quantum drive** for in-system travel at a fraction of c: it spools, aligns,
  then streaks to the target. A **fold jump** takes you between star systems.
  Quantum fuel refills at stations and when you skim a star.
- **Systems console** (`Z`): a six-page ship computer drawn with half-block
  pixels and braille plots. Every ship runs a live simulation of its systems:
  - *Power*: a fusion reactor (off / load-follow / manual set point with
    ramp rate), a battery bank that buffers peaks, and eight breakers with
    P1–P3 priorities. Shed load goes lowest priority first.
  - *Propulsion*: per-nozzle output for every main, retro and RCS thruster,
    a hydrogen tank with real Isp and exhaust velocity, rocket-equation Δv
    and burn times, a thrust limiter, a G-limiter and a high-Isp cruise mode.
  - *Thermal*: eight components heat up and cool with their own time
    constants. Coolers, pump power and radiators set heat rejection. Overheated
    engines derate, and stowed radiators lower your IR signature.
  - *Quantum*: drive breaker, cruise speed (slower costs less fuel), a route
    planner with ETA and fuel, and a local-star chart with your fold range.
  - *Navigation*: live orbital elements (Pe, Ap, e, i, period, time to
    apsides), an orbit diagram, a navball with prograde, normal, radial and
    target markers, manoeuvre Δv and burn times, and target closing speed.
    Attitude hold (prograde, retrograde, normal, radial, target, horizon)
    steers the ship.

  Graphs show two minutes of history. Master caution and warning alerts
  appear on the flight HUD too.
- **Other ships** fly around the stations, and there is a nav computer with
  search, a system map, chase, cockpit and orbit cameras, and time warp up to
  ×1,000,000.

## Build & run

Requires Go 1.23+.

```sh
go build -o cli-space .
./cli-space            # title screen: pick a ship and a start location
```

Use a terminal with truecolor support (iTerm2, kitty, WezTerm, Alacritty, Windows
Terminal, GNOME Terminal…) and a small font. A bigger window gives more pixels.
Terminals that support the kitty keyboard protocol give smooth held-key
controls; other terminals fall back to key repeat.

Useful flags:

| flag | meaning |
|------|---------|
| `-ship 1..3 -start 1..7` | skip the title screen |
| `-mode true\|256\|ascii\|mono` | force a render mode |
| `-time 2026-12-24T22:00:00Z` | start at a given UTC time (default: now) |
| `-fps 30` | frame-rate cap |
| `-keys` | print the controls |
| `-shot out.png -near Mars -alt 2000` | render one frame to PNG without a terminal |
| `-console 1..6` | open the systems console on a page (also with `-shot`) |

Start locations: Meridian Station (Earth orbit), Selene Relay (Moon), Ares Gate
(Mars), Cassini Deep (Saturn), London Heathrow (landed), Proxima b, TRAPPIST-1e.

## Controls

```
FLIGHT
  W / S        throttle up / down (decoupled: thrust fwd/back)
  X            all stop
  ↑ ↓ / I K    pitch          ← → / J L   yaw
  Q / E        roll
  A / D        strafe left / right    R / F  strafe up / down
  Space        boost (hold)           V      SCM / NAV speed mode
  U            flight assist coupled / decoupled
  M            mouse flight
NAVIGATION
  N            nav computer (type to search, Enter to target)
  T / Shift+T  target nearest to crosshair / cycle
  O            auto-align to target
  B            quantum travel / fold jump to the target
  Tab          system map ( + / - zoom, Y re-centre )
SHIP SYSTEMS
  Z / F4       systems console (Tab / 1-6 pages, ↑↓ select, ←→ adjust,
               Enter toggle; flight keys keep working while it is open)
VIEW & TIME
  C            camera: cockpit / chase / orbit
  + / -        field of view
  G            render mode
  ] / [        time warp,  0 real time,  P pause
  H            help         Esc Esc  quit
```

Distances are real, so trips take real time: Earth to the Moon is about 6 s at
0.2c, but Saturn is an hour or more. Use `]` to warp time during quantum travel.

Try this: press `N`, type `tokyo`, press Enter, then `B`. If it is night in
Japan, you drop out of quantum 60 km above the lights of Tokyo. Or press `N`,
type `proxima`, and fold-jump 4.2 light years.

## Data sources

- Earth colour: NASA Blue Marble Next Generation, NASA Earth Observatory (public domain).
- Land/ocean mask: GLOBE-derived mask from the `global-land-mask` package.
- Planet positions: JPL "Approximate Positions of the Planets" Keplerian elements.
  Rotation: IAU WGCCRE reports.
- Stars: positions, distances and magnitudes of bright and nearby stars from
  public catalogues. Exoplanets follow published parameters where known; their
  surfaces are imagined.
- Cities: approximate coordinates and metro populations.

Ships, stations and all other names are original to this project.
