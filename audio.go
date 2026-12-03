package main

import (
	"math"
	"sync"
)

// ---------------------------------------------------------------------------
// Sound: everything is synthesised in real time, no sample files. The game
// sets continuous parameters every frame (engine thrust, wind, quantum
// spool...) and fires one-shot effects; an audio backend (audio_*.go) pulls
// stereo float samples from the synth.

const sampleRate = 44100

// one-shot effects
const (
	sfxClick = iota
	sfxToggleOn
	sfxToggleOff
	sfxOpen
	sfxClose
	sfxChime
	sfxWarn
	sfxThump
	sfxCrash
	sfxBoom
	sfxEngage
	sfxBlip
	sfxRefuel
)

type SoundParams struct {
	Engine  float64 // main drive 0..1
	Boost   float64
	RCS     float64 // manoeuvring thrusters 0..1
	Wind    float64 // airflow 0..1
	Reentry float64 // plasma 0..1
	Spool   float64 // quantum spool 0..1
	QT      float64 // quantum travel 0..1
	Hum     float64 // reactor / avionics hum 0..1
	Prox    float64 // proximity beeps per second (0 = off)
	Pull    bool
	Sink    bool
}

type sfxEv struct {
	kind int
	t    float64
	amp  float64
}

type Synth struct {
	mu     sync.Mutex
	target SoundParams
	queue  []sfxEv
	Muted  bool
	Vol    float64

	// audio thread state
	cur            SoundParams
	evs            []sfxEv
	rng            uint32
	t              float64
	brownL, brownR float64
	engLP          [2]float64
	engLP2         [2]float64
	windSV         [2]svf
	boostSV        svf
	rcsHP          [2]float64
	rcsEnv         float64
	reLP           [2]float64
	qtSV           [2]svf
	ph             [8]float64
	proxPh         float64
	gpwsPh         float64
	crackle        float64
	lfo            float64
	vibr           float64
}

type svf struct{ low, band float64 }

// process runs a Chamberlin state-variable filter and returns the band-pass.
func (f *svf) bp(x, fc, q float64) float64 {
	g := 2 * math.Sin(math.Pi*math.Min(fc, sampleRate/6)/sampleRate)
	f.low += g * f.band
	high := x - f.low - q*f.band
	f.band += g * high
	return f.band
}

func NewSynth() *Synth {
	return &Synth{rng: 0x9E3779B9, Vol: 0.8}
}

// Set updates the continuous parameters (called once per game frame).
func (s *Synth) Set(p SoundParams) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.target = p
	s.mu.Unlock()
}

// Play queues a one-shot effect.
func (s *Synth) Play(kind int, amp float64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if len(s.queue) < 32 {
		s.queue = append(s.queue, sfxEv{kind: kind, amp: amp})
	}
	s.mu.Unlock()
}

func (s *Synth) rnd() float64 {
	x := s.rng
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	s.rng = x
	return float64(x)/2147483648.0 - 1
}

// Render fills an interleaved stereo buffer.
func (s *Synth) Render(buf []float32) {
	s.mu.Lock()
	tg := s.target
	s.evs = append(s.evs, s.queue...)
	s.queue = s.queue[:0]
	muted := s.Muted
	vol := s.Vol
	s.mu.Unlock()
	if muted {
		vol = 0
	}
	const dt = 1.0 / sampleRate
	k := 1 - math.Exp(-dt/0.06) // parameter smoothing
	kf := 1 - math.Exp(-dt/0.012)
	sm := func(c *float64, t float64, k float64) { *c += (t - *c) * k }
	for i := 0; i+1 < len(buf); i += 2 {
		c := &s.cur
		sm(&c.Engine, tg.Engine, k)
		sm(&c.Boost, tg.Boost, k)
		sm(&c.RCS, tg.RCS, kf)
		sm(&c.Wind, tg.Wind, k*0.5)
		sm(&c.Reentry, tg.Reentry, k*0.5)
		sm(&c.Spool, tg.Spool, k)
		sm(&c.QT, tg.QT, k*0.3)
		sm(&c.Hum, tg.Hum, k*0.2)
		s.t += dt
		wl, wr := s.rnd(), s.rnd()
		s.brownL = s.brownL*0.997 + wl*0.03
		s.brownR = s.brownR*0.997 + wr*0.03
		var L, R float64

		// cabin hum: mains-like 50/100 Hz plus faint electronics whine
		if c.Hum > 0.001 {
			s.ph[0] += 50 * dt
			h := (math.Sin(2*math.Pi*s.ph[0])*0.6 + math.Sin(4*math.Pi*s.ph[0])*0.3 + math.Sin(6*math.Pi*s.ph[0])*0.1) * 0.035 * c.Hum
			h += math.Sin(2*math.Pi*s.ph[0]*143) * 0.0025 * c.Hum
			L += h
			R += h
		}
		// main drive: deep filtered roar with a throbbing low tone
		if e := c.Engine + c.Boost*0.6; e > 0.001 {
			fc := 120 + 900*e
			a := 1 - math.Exp(-2*math.Pi*fc*dt)
			s.engLP[0] += a * (s.brownL*3 - s.engLP[0])
			s.engLP[1] += a * (s.brownR*3 - s.engLP[1])
			s.engLP2[0] += a * (s.engLP[0] - s.engLP2[0])
			s.engLP2[1] += a * (s.engLP[1] - s.engLP2[1])
			amp := math.Pow(e, 0.7) * 0.55
			s.ph[1] += (34 + 22*e + 3*math.Sin(s.t*7)) * dt
			tone := math.Sin(2*math.Pi*s.ph[1]) * 0.22 * math.Pow(e, 0.8)
			L += s.engLP2[0]*amp + tone
			R += s.engLP2[1]*amp + tone
		}
		// boost: bright tearing band and crackle
		if c.Boost > 0.001 {
			b := s.boostSV.bp((wl+wr)*0.5, 1400+300*math.Sin(s.t*3), 0.8) * c.Boost * 0.35
			if s.rnd() > 0.996 {
				s.crackle = (s.rnd()*0.5 + 0.5) * c.Boost * 0.5
			}
			s.crackle *= 0.985
			b += s.crackle * s.rnd()
			L += b
			R += b
		}
		// RCS: pulsed hiss of the cold-gas thrusters
		{
			sm(&s.rcsEnv, c.RCS, kf)
			if s.rcsEnv > 0.002 {
				hpA := math.Exp(-2 * math.Pi * 2500 * dt)
				s.rcsHP[0] = hpA*(s.rcsHP[0]) + (1-hpA)*wl
				s.rcsHP[1] = hpA*(s.rcsHP[1]) + (1-hpA)*wr
				pulse := 0.55 + 0.45*math.Sin(2*math.Pi*14*s.t)
				amp := s.rcsEnv * 0.22 * pulse
				L += (wl - s.rcsHP[0]) * amp
				R += (wr - s.rcsHP[1]) * amp
			}
		}
		// wind: moving band-passed noise with a low rumble
		if c.Wind > 0.001 {
			s.lfo += dt * 0.23
			fc := 300 + 1100*c.Wind + 180*math.Sin(2*math.Pi*s.lfo)
			a := math.Sqrt(c.Wind)
			L += s.windSV[0].bp(wl, fc, 0.35)*a*0.45 + s.brownL*a*0.35
			R += s.windSV[1].bp(wr, fc*1.07, 0.35)*a*0.45 + s.brownR*a*0.35
		}
		// re-entry plasma: heavy low roar and crackle
		if c.Reentry > 0.001 {
			a := 1 - math.Exp(-2*math.Pi*500*dt)
			s.reLP[0] += a * (wl - s.reLP[0])
			s.reLP[1] += a * (wr - s.reLP[1])
			cr := 0.0
			if s.rnd() > 0.992 {
				cr = s.rnd() * 0.6
			}
			L += (s.reLP[0]*2.2 + cr) * c.Reentry * 0.6
			R += (s.reLP[1]*2.2 + cr) * c.Reentry * 0.6
		}
		// quantum spool: rising harmonic tone with a quickening tremolo
		if c.Spool > 0.001 {
			f := 70 + 520*math.Pow(c.Spool, 1.5)
			s.ph[2] += f * dt
			trem := 0.6 + 0.4*math.Sin(2*math.Pi*(3+18*c.Spool)*s.t)
			x := math.Sin(2*math.Pi*s.ph[2]) + 0.45*math.Sin(4*math.Pi*s.ph[2]) + 0.2*math.Sin(6*math.Pi*s.ph[2]+0.3)
			v := x * 0.12 * c.Spool * trem
			L += v
			R += v
		}
		// quantum travel: deep drone, rushing noise and a shimmering high tone
		if c.QT > 0.001 {
			s.ph[3] += 41 * dt
			s.vibr += dt
			s.ph[4] += (1760 + 25*math.Sin(2*math.Pi*5*s.vibr)) * dt
			d := math.Sin(2*math.Pi*s.ph[3])*0.25 + math.Sin(2*math.Pi*s.ph[3]*1.5)*0.08
			sh := math.Sin(2*math.Pi*s.ph[4]) * 0.025
			sweep := 500 + 350*math.Sin(2*math.Pi*0.15*s.t)
			L += (d + sh + s.qtSV[0].bp(wl, sweep, 0.5)*0.35) * c.QT
			R += (d + sh + s.qtSV[1].bp(wr, sweep*1.1, 0.5)*0.35) * c.QT
		}
		// ground proximity beeper (faster as the ground gets closer)
		if tg.Prox > 0 {
			s.proxPh += tg.Prox * dt
			if s.proxPh >= 1 {
				s.proxPh -= 1
			}
			if s.proxPh*1/tg.Prox < 0.05 {
				s.ph[5] += 1250 * dt
				v := math.Sin(2*math.Pi*s.ph[5]) * 0.09
				L += v
				R += v
			}
		} else {
			s.proxPh = 0.99
		}
		// GPWS: "pull up" whoop / "sink rate" double beep
		if tg.Pull || tg.Sink {
			s.gpwsPh += dt
			if tg.Pull {
				p := math.Mod(s.gpwsPh, 0.85)
				if p < 0.5 {
					s.ph[6] += (380 + 900*p) * dt
					v := sq(s.ph[6]) * 0.08
					L += v
					R += v
				}
			} else {
				p := math.Mod(s.gpwsPh, 1.3)
				if p < 0.12 || (p > 0.22 && p < 0.34) {
					s.ph[6] += 720 * dt
					v := sq(s.ph[6]) * 0.06
					L += v
					R += v
				}
			}
		} else {
			s.gpwsPh = 0
		}
		// one-shots
		for j := range s.evs {
			e := &s.evs[j]
			v := s.oneShot(e, wl, wr)
			e.t += dt
			L += v
			R += v
		}
		L = math.Tanh(L*vol) * 0.9
		R = math.Tanh(R*vol) * 0.9
		buf[i] = float32(L)
		buf[i+1] = float32(R)
	}
	// drop finished effects
	n := 0
	for _, e := range s.evs {
		if e.t < sfxLen(e.kind) {
			s.evs[n] = e
			n++
		}
	}
	s.evs = s.evs[:n]
}

func sq(ph float64) float64 {
	// soft square wave
	return math.Tanh(math.Sin(2*math.Pi*ph) * 3)
}

func sfxLen(k int) float64 {
	switch k {
	case sfxClick:
		return 0.03
	case sfxToggleOn, sfxToggleOff:
		return 0.09
	case sfxOpen, sfxClose:
		return 0.18
	case sfxChime:
		return 1.4
	case sfxWarn:
		return 0.75
	case sfxThump:
		return 0.6
	case sfxCrash:
		return 1.8
	case sfxBoom:
		return 2.2
	case sfxEngage:
		return 0.5
	case sfxBlip:
		return 0.08
	case sfxRefuel:
		return 0.9
	}
	return 0.1
}

func tone(f, t float64) float64 { return math.Sin(2 * math.Pi * f * t) }

func (s *Synth) oneShot(e *sfxEv, wl, wr float64) float64 {
	t := e.t
	a := e.amp
	switch e.kind {
	case sfxClick:
		return (wl*math.Exp(-t/0.002)*0.25 + tone(2100, t)*math.Exp(-t/0.008)*0.12) * a
	case sfxToggleOn, sfxToggleOff:
		f1, f2 := 900.0, 1350.0
		if e.kind == sfxToggleOff {
			f1, f2 = f2, f1
		}
		f := f1
		if t > 0.045 {
			f = f2
		}
		return tone(f, t) * 0.1 * math.Exp(-math.Mod(t, 0.045)/0.03) * a
	case sfxOpen, sfxClose:
		f := 500 + 900*t/0.18
		if e.kind == sfxClose {
			f = 1400 - 900*t/0.18
		}
		return tone(f, t) * 0.07 * math.Sin(math.Pi*t/0.18) * a
	case sfxChime:
		v := tone(880, t)*0.6 + tone(1320, t)*0.4
		if t > 0.35 {
			v = tone(660, t)*0.6 + tone(990, t)*0.4
		}
		return v * 0.11 * math.Exp(-math.Mod(t, 0.35)/0.25) * a
	case sfxWarn:
		p := math.Mod(t, 0.25)
		if p < 0.15 {
			return sq(1000*t) * 0.08 * a
		}
		return 0
	case sfxThump:
		f := 70 * math.Exp(-t*3)
		return (tone(f, t)*0.6 + wl*math.Exp(-t/0.03)*0.4) * math.Exp(-t/0.15) * a
	case sfxCrash:
		return (wl*0.7*math.Exp(-t/0.5) + tone(45*math.Exp(-t), t)*0.5*math.Exp(-t/0.4)) * a
	case sfxBoom:
		f := 120*math.Exp(-t*1.2) + 30
		return (tone(f, t)*0.5 + wr*0.25*math.Exp(-t/0.6)) * math.Exp(-t/0.7) * a
	case sfxEngage:
		f := 250 + 1500*t/0.5
		return tone(f, t) * 0.08 * math.Sin(math.Pi*t/0.5) * a
	case sfxBlip:
		return tone(1250, t) * 0.06 * math.Exp(-t/0.03) * a
	case sfxRefuel:
		v := tone(523, t)
		if t > 0.3 {
			v = tone(659, t)
		}
		if t > 0.6 {
			v = tone(784, t)
		}
		return v * 0.08 * math.Exp(-math.Mod(t, 0.3)/0.2) * a
	}
	return 0
}

// ---------------------------------------------------------------------------
// game side

type audioState struct {
	synth    *Synth
	stop     func()
	ok       bool
	landed   bool
	qs       QState
	nCaution int
	nWarning int
	msgCount int
}

// startAudio opens the platform audio device. Failure leaves the game silent.
func (g *Game) startAudio(muted bool) {
	g.Snd.synth = NewSynth()
	g.Snd.synth.Muted = muted
	stop, err := startAudioBackend(g.Snd.synth)
	if err != nil {
		g.Snd.synth = nil
		g.Msg("Sound unavailable: " + err.Error())
		return
	}
	g.Snd.stop = stop
	g.Snd.ok = true
	if g.Ship != nil { // nil on the title screen
		g.Snd.landed = g.Ship.Landed
		g.Snd.qs = g.Ship.QS
	}
}

func (g *Game) stopAudio() {
	if g.Snd.stop != nil {
		g.Snd.stop()
	}
}

// Sfx plays a one-shot effect (no-op without audio).
func (g *Game) Sfx(kind int, amp float64) {
	if g.Snd.ok {
		g.Snd.synth.Play(kind, amp)
	}
}

func (g *Game) toggleMute() {
	if !g.Snd.ok {
		g.Msg("Sound is not available on this system")
		return
	}
	sy := g.Snd.synth
	sy.mu.Lock()
	sy.Muted = !sy.Muted
	m := sy.Muted
	sy.mu.Unlock()
	if m {
		g.Msg("Sound muted (;)")
	} else {
		g.Msg("Sound on (;)")
	}
}

// updateAudio maps the ship state to sound parameters once per frame.
func (g *Game) updateAudio(dt float64) {
	if !g.Snd.ok {
		return
	}
	s := g.Ship
	ys := s.Subs
	var p SoundParams
	inQT := s.QS == QTravel
	if !inQT && !s.Landed {
		p.Engine = clamp(math.Abs(s.Thrust.Y), 0, 1.5) / 1.5 * ys.EngFactor
		if s.Boosting && p.Engine > 0.05 {
			p.Boost = 1
		}
		rot := s.RotCmd.Len()
		p.RCS = clamp(math.Abs(s.Thrust.X)+math.Abs(s.Thrust.Z)+rot*0.6, 0, 1) * ys.RCSFactor
	}
	p.Hum = clamp(ys.ReactorOut/ys.Spec.ReactorMW, 0, 1)*0.7 + 0.3
	// airflow over the hull: dynamic pressure
	if a := s.Ref.Atmo; a != nil && s.Ref.Kind != KStar && !inQT {
		h := s.Altitude()
		rho := math.Exp(-math.Max(h, 0) / a.HR)
		v := s.RelVel.Sub(s.airVel()).Len() * 1000
		q := rho * v * v / (1.2 * 250 * 250)
		p.Wind = clamp(math.Sqrt(q), 0, 1)
		p.Reentry = clamp(s.Heat, 0, 1)
	}
	switch s.QS {
	case QSpool:
		p.Spool = clamp(g.Effects.Spool, 0.15, 1)
	case QTravel:
		p.QT = clamp(s.QV/math.Max(s.QVmax, 1e-9), 0.3, 1)
	}
	// landing aids
	li := g.Land
	if li.ok && !s.Landed {
		p.Pull = li.state == gpwsPull
		p.Sink = li.state == gpwsSink
		if li.agl < 120 && li.vs < -0.3 && !p.Pull && !p.Sink {
			p.Prox = clamp(1+12*(1-li.agl/120), 1, 12)
		}
	}
	g.Snd.synth.Set(p)

	// events
	if s.Landed && !g.Snd.landed {
		if s.Hull < 100 && s.LastImpact > 25 {
			g.Sfx(sfxCrash, 1)
		} else {
			g.Sfx(sfxThump, clamp(0.4+s.LastImpact/20, 0.4, 1))
		}
	}
	g.Snd.landed = s.Landed
	if s.QS != g.Snd.qs {
		switch {
		case s.QS == QSpool:
			g.Sfx(sfxEngage, 0.6)
		case s.QS == QTravel:
			g.Sfx(sfxEngage, 1)
		case g.Snd.qs == QTravel && s.QS == QIdle:
			g.Sfx(sfxBoom, 1)
		}
		g.Snd.qs = s.QS
	}
	if n := len(ys.Warnings); n > g.Snd.nWarning {
		g.Sfx(sfxWarn, 1)
		g.Snd.nWarning = n
	} else {
		g.Snd.nWarning = n
	}
	if n := len(ys.Cautions); n > g.Snd.nCaution {
		g.Sfx(sfxChime, 0.8)
		g.Snd.nCaution = n
	} else {
		g.Snd.nCaution = n
	}
}
