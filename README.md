# CLI SPACE

A space flight sim with walkable ships and stations, ray traced on the CPU.
It opens in its own window on macOS and Windows (and Linux with `-tags window`)
and draws a full-resolution picture there. It still runs in any terminal too,
where the same picture is drawn with block glyphs that split each cell into
2×2, 2×3 or 2×4 pixels in 24-bit colour, with fallbacks for half blocks, 256
colours, ASCII and monochrome.

You can start docked at a space station, walk down the concourse to the gate
where your ship waits, cross the airlock, sit in the pilot seat, undock and
fly. Six ships, from a 19 m fighter to a 600 m carrier, all have interiors you
can walk through.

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
- **Real terrain**: Earth's land has relief from NOAA's ETOPO1 elevation model.
  Below its ~7 km resolution, eroded ridged fractal detail adds peaks, ridges
  and valleys down to a few metres, rugged where the real land is rugged (the
  Alps, the Himalaya, the Andes) and gently rolling on the plains. Mountains
  cast soft shadows. Forest climbs the lower slopes; above it are alpine
  meadow, bare rock on steep faces, and snow above a snow line that follows
  latitude. Cities stay level, the 3D city, woods and farms sit on the
  ground, and your ship collides with the hills.
- **About 180 real cities**, labelled at their real coordinates. From close up,
  city lights break up into towns, districts and arterial roads. You can quantum
  straight to any city.
- **Flying down into a city**: under a few kilometres, Earth's surface becomes
  a ray-traced 3D city. It has street grids laid out around each city's real
  location, buildings sized by district (towers downtown, apartment blocks,
  suburbs, industrial parks), trees, rivers, moving traffic with head and tail
  lights, and street lamps. Buildings cast real sun shadows. Your own ship casts
  a shadow too, and at dusk its landing lamp lights the ground. Lit windows come
  on at night. Further out, the same layout blends smoothly into districts,
  fields and woods.
- **Real cities from OpenStreetMap**: the centres of **London, Paris, New York
  and Prague** are built from real map data. Every building footprint has its
  mapped height and roof shape (flat, hipped, mansard, dome, skillion,
  pyramidal), with windows fitted to each facade, shopfronts, floodlit
  landmarks and city-specific materials (London brick and slate, Paris
  limestone and zinc, Prague terracotta). The streets, railways, rivers, parks
  and individual trees are all real. Fly over the Palace of Westminster, the
  Shard, St Paul's, the Eiffel Tower (open steel lattice, golden at night),
  Midtown Manhattan or Prague Castle and Charles Bridge. A 7×7 km centre is
  ray traced in 3D. A 20×20 km land-use map of the wider city (real street
  network, river, parks, building density) covers the ground around it and
  lights up street by street at night. Elsewhere the procedural city takes
  over. The data is made by `cmd/osmfetch`; see `assets/cities/README.md`.
- **Landing instruments**: a radar altimeter tape (height above the ground or
  the roof below you), a vertical speed indicator, ground speed, time to
  impact, and ground-proximity warnings (`SINK RATE`, `PULL UP`, and a green
  "descent rate good" cue when you're set up for a soft touchdown).
- **Sound**: engine rumble that follows thrust, boost, RCS puffs, wind and
  re-entry roar that build with air speed, quantum spool and the boom when you
  drop out, a proximity beeper close to the ground, a touchdown thump, warning
  tones and console clicks. All of it is synthesised in real time; there are
  no sample files. `;` or `F5` mutes.
- **Procedural detail** on every other world: lunar maria and craters, Valles
  Marineris and the polar caps on Mars, Jupiter's belts and the Great Red Spot,
  Saturn's rings with shadows. Eclipses and planetshine are included.
- **Nearby stars** at their real positions: Alpha Centauri, Proxima Centauri b,
  Barnard's Star, Sirius, Epsilon Eridani, Tau Ceti, TRAPPIST-1 (seven planets),
  Vega, Betelgeuse and more. The background sky is about 9,000 stars plus the
  Milky Way, with correct parallax when you jump between systems.
- **Six ships**, all original designs: the Kestrel F7 light fighter, the
  Wayfarer X3 long-range explorer, the Atlas Hauler, the Marlin C4 corvette
  (112 m), the Bastion frigate (262 m) and the Leviathan carrier (600 m, with
  a flight deck that holds smaller craft). Each has a 3D mesh, engine glow and
  nav lights, and a full interior.
- **Walking around**: press `Y` to leave the pilot seat. Interiors are built
  room by room (cockpit or bridge, CIC, crew quarters, mess, med bay, lab,
  armory, cargo holds, engineering with a reactor, hangars) with sliding
  doors, stairs, windows onto space, signs, consoles and furniture. Walk with
  WASD and look with the mouse (or arrows), run, crouch and jump. Sit in any
  seat with `E`; the pilot seat gives you the controls again.
- **Working buttons**: every ship has a control panel in the cockpit or on
  the bridge (POWER, LIGHTS, ALERT, DOCK, LOCKS, AIRLOCK) and a panel beside
  every bulkhead door (room lights and the door lock). Aim at a button and
  press `E`. Switching power off kills the lights, screens and flight
  controls; red alert pulses the lights and sounds a klaxon; the airlock
  button cycles the outer door while docked or landed.
- **Walking on planets and moons**: land anywhere solid and the outer airlock
  door opens. Walk through it and you climb down onto the ground beside your
  ship: stroll around it, under it and away across the terrain, with the
  gravity of the world you are on (jumps go six times as high on the Moon).
  Close to the ground the Moon, Mars and the other rocky worlds break up into
  craters down to the size of a footstep, and the ship casts its shadow.
  Walk back to the hatch and press `E` to climb aboard. The London Heathrow
  start puts you landed on the airfield, ready to step out.
- **Space stations you can walk around**: Meridian Station has a 300 m
  concourse with shops, a food court, a skylight, a glass-floored observation
  gallery over Earth, and a 760 m pier with moving walkways and a tram to the
  far gates. Selene Relay, Ares Gate and Cassini Deep have their own layouts.
- **Docking**: near a station press `G` to ask for a gate. The station assigns
  a docking collar that fits your ship, shows it on the HUD with range,
  closing speed and alignment, and you can fly in by hand (touch the collar
  below 3 m/s) or let the docking computer do it. Once docked the airlocks are
  joined and you walk straight from the ship into the station. Several ships
  can dock at once, and you can look out of one ship's window at another.
- **Landing computer**: target a city (`N`), aim the crosshair at the ground,
  or target a planet or moon, then press `G` away from stations (`Shift+G`
  anywhere, even docked). The computer undocks or climbs out of the air if it
  has to, quantum travels to a parking orbit on the great circle through the
  site, far enough back to brake, then flies the whole way down by itself:
  braking with the air doing much of the work while keeping re-entry heating
  moderate, gliding over the terrain and rooftops ahead, picking clear ground
  next to buildings, hovering over the mark and touching down softly. Short
  hops (say Heathrow to Paris) are flown directly. It raises the time warp
  while coasting and drops it near the ground; any stick or throttle input
  hands control back to you. Ships too heavy to hover on a world are refused.
- **Your fleet**: all six ships start docked at Meridian Station. Fleet
  terminals at the gates show where each one is and bring any of them to a
  free gate.
- **Film look** (window and `-native` screenshots): ACES tonemapping with a
  teal-and-amber colour grade, anamorphic light streaks from bright lights,
  lens chromatic aberration, vignette and animated film grain. `F7` toggles a
  2.39:1 cinema letterbox, `F8` the film look, `F9` hides the HUD (photo
  mode). For stills: `-shot out.png -native -cine -nohud -rs 0.5` renders 2×
  supersampled.
- **Lighting**: interiors use baked soft-shadowed light maps with ambient
  occlusion (computed in the background when you arrive), glossy floors that
  reflect the lights, glass with fresnel, holograms and force fields. Sunlight
  and planet light come in through windows.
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

Requires Go 1.24+ (Go downloads the right toolchain by itself).

```sh
go build -o cli-space .
./cli-space            # opens a window: pick a ship and a start location
./cli-space -term      # run inside the terminal instead
```

The first build downloads a few Go modules (`ebiten` for the window, `oto` and
`purego` for audio).
Sound works out of the box on macOS and Windows with no cgo or extra setup. On
Linux it plays through `pw-cat`, `pacat` or `aplay`, whichever is installed.
Build with `-tags noaudio` to leave sound out entirely.

### Window or terminal

On macOS and Windows, CLI SPACE opens its own window (built with
[Ebitengine](https://ebitengine.org)). The window renders real pixels: the
scene is traced at a resolution that adapts to keep the frame rate up and is
scaled smoothly to the window, with the HUD drawn on top as translucent panels
in a bundled DejaVu Sans Mono font. Press `/` in the window to switch to the
character-cell look instead (2×3 sextants, octants, half blocks or quadrants),
or start with `-cells`. Window keys:

| key | action |
|-----|--------|
| `Ctrl` / `Cmd` + `=` / `-` / `0` | bigger / smaller / default cells (smaller cells = more pixels) |
| `F11`, `Alt+Enter`, `Ctrl+Cmd+F` | fullscreen |
| `Cmd+Q`, `Esc Esc` | quit |

**GPU rendering.** In the window, Earth is drawn on the graphics card: the
atmosphere, clouds, night lights, the textured surface and the terrain
(ray-marched through the same height cache the CPU uses, with soft mountain
shadows). It is drawn at close to screen resolution, so the planet stays
sharp even when the rest of the picture is traced at a lower one. Bloom,
light streaks, sun glare, tone mapping and the colour grade run on the GPU
too. The CPU still draws the stars, ships, stations, interiors and the nearby
3D city, and hands them over with a depth buffer, so the two parts are
combined by distance. The GPU resolution adapts to keep the window at the
display rate. Set `CLISPACE_DEBUG=cpu` to draw everything on the CPU as
before, for comparison (the terminal and `-shot` always use the CPU).

Held keys work exactly (press and release are both seen), so flying feels
smoother than in most terminals. Rendering runs on its own thread, and the
window keeps reading keys at the display rate even when a frame is slow.

- **macOS** needs the Xcode command line tools for the window (`xcode-select
  --install`, one time). Without them Go builds a terminal-only binary and
  prints a hint at start up.
- **Windows** needs nothing extra.
- **Linux** is terminal-only by default. Build with `go build -tags window`
  to get the window; this needs a C compiler and the X11/OpenGL headers
  (Debian/Ubuntu: `libgl1-mesa-dev xorg-dev libasound2-dev`).
- `-term` forces the terminal on any build; `-tags nowindow` leaves the window
  out entirely.

### Pixel density

A terminal cell can show only two colours, but block characters split it into
smaller dots. CLI SPACE renders more pixels than there are cells and, for each
cell, picks the glyph and colour pair that best fits its dots. Press `/` to
cycle between the densities:

| mode | pixels per cell | characters | works in |
|------|-----------------|------------|----------|
| 2×2 quadrants | 4 | `▘▝▖▗▚▞▙▟…` | every terminal and font (default) |
| 2×3 sextants | 6 | Unicode 13 "legacy computing" | kitty, WezTerm, Ghostty and foot draw them built in (default there); elsewhere it depends on the font |
| 2×4 octants | 8 | Unicode 16 | very recent terminals only |
| 1×2 half blocks | 2 | `▀` | everywhere; the fastest |

If you see boxes or question marks, your terminal or font doesn't have those
glyphs, so press `/` again. More pixels cost more CPU time. When a frame takes
longer than its budget, the renderer switches to adaptive sampling: it traces
every other pixel and fills in the smooth areas between them. For extra detail,
shrink the font so the window has more cells.

Use a terminal with truecolor support (iTerm2, kitty, WezTerm, Alacritty, Windows
Terminal, GNOME Terminal…) and a small font. A bigger window gives more pixels.
Terminals that support the kitty keyboard protocol give smooth held-key
controls; other terminals fall back to key repeat.

Useful flags:

| flag | meaning |
|------|---------|
| `-ship 1..6 -start 1..8` | skip the title screen |
| `-cells` | window: draw with character cells like a terminal |
| `-shot out.png -native` | screenshot with real pixels (`-pw`, `-ph` set the size) |
| `-aboard Leviathan` | screenshot: stand inside that ship (with `-start 1`) |
| `-mode true\|256\|ascii\|mono` | force a render mode |
| `-time 2026-12-24T22:00:00Z` | start at a given UTC time (default: now) |
| `-fps 30` | frame-rate cap |
| `-keys` | print the controls |
| `-shot out.png -near Mars -alt 2000` | render one frame to PNG without a terminal |
| `-console 1..6` | open the systems console on a page (also with `-shot`) |
| `-mute` | start with sound off (toggle in game with `;`) |
| `-px quad\|sext\|oct\|half` | pixels per cell (default: auto, toggle in game with `/`) |
| `-term` | draw in the terminal instead of opening a window |
| `-ship 1 -near London -alt 1.5` | start 1.5 km above a city |
| `-near Earth -lat 48.853 -lon 2.302 -alt 0.17 -hdg 315 -tilt 2` | start at a place, heading 315° (here: the Eiffel Tower) |
| `-ship 1 -near Moon -lat 10 -lon 60 -alt 0.05 -outside` | land where you are and start on foot outside the ship |

Start locations: docked at Meridian Station (on foot in the concourse), Meridian
Station (Earth orbit), Selene Relay (Moon), Ares Gate (Mars), Cassini Deep
(Saturn), London Heathrow (landed), Proxima b, TRAPPIST-1e.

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
DOCKING & WALKING
  G            near a station: request docking, then docking computer on/off;
               while docked: undock; elsewhere: landing computer on/off
  Shift+G      landing computer on/off anywhere (target a city, a world, or
               aim at the ground first)
  Y            leave the pilot seat
ON FOOT
  W A S D      walk                 mouse / arrows / IJKL   look
  Shift or V   run                  Space jump     C crouch
  E            use: doors, seats, pilot seat, consoles, fleet terminal, tram
               landed: walk out through the airlock; E at the hatch to board
SHIP SYSTEMS
  Z / F4       systems console (Tab / 1-6 pages, ↑↓ select, ←→ adjust,
               Enter toggle; flight keys keep working while it is open)
VIEW & TIME
  C            camera: cockpit / chase / orbit
  + / -        field of view
  F3           render mode (character cells)
  /            window: pixels or cells; terminal: pixel density
  ] / [        time warp,  0 real time,  P pause
  ; / F5       sound on / off
  Ctrl + - 0   window only: cell size;  F11 / Alt+Enter fullscreen
  H            help         Esc Esc  quit
```

Distances are real, so trips take real time: Earth to the Moon is about 6 s at
0.2c, but Saturn is an hour or more. Use `]` to warp time during quantum travel.

Try this: press `N`, type `tokyo`, press Enter, then `B`. If it is night in
Japan, you drop out of quantum 60 km above the lights of Tokyo. Or press `N`,
type `proxima`, and fold-jump 4.2 light years.

**Landing in a city:** after you drop out of quantum above a city, press `X` to
stop, then hold `F` (strafe down) and `Space` to descend fast. Pitch the nose
down with `↓` to look at the ground. Below about 3 km the radar altimeter and
vertical speed tapes appear either side of the reticle. Ease off under 100 m
and let the V/S tape settle under 5 m/s for a soft touchdown. Turn on `V` (SCM)
for finer control. To jump straight in, run
`./cli-space -ship 1 -near Paris -alt 1.5`.

## Data sources

- Earth colour: NASA Blue Marble Next Generation, NASA Earth Observatory (public domain).
- Land/ocean mask: GLOBE-derived mask from the `global-land-mask` package.
- Elevation: ETOPO1 Global Relief Model, NOAA National Centers for
  Environmental Information (public domain), averaged to 4 arc-minutes.
- Planet positions: JPL "Approximate Positions of the Planets" Keplerian elements.
  Rotation: IAU WGCCRE reports.
- Stars: positions, distances and magnitudes of bright and nearby stars from
  public catalogues. Exoplanets follow published parameters where known; their
  surfaces are imagined.
- Cities: approximate coordinates and metro populations.
- City centres (London, Paris, New York, Prague): © OpenStreetMap
  contributors, available under the Open Database License (ODbL) 1.0
  (https://www.openstreetmap.org/copyright), via BBBike extracts.

Ships, stations and all other names are original to this project.
