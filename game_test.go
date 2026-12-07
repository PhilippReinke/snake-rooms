package main

import (
	"encoding/json"
	"math"
	"math/rand"
	"strconv"
	"testing"
	"time"
)

func TestBoostStartsAtSpawnAndStopsAtMinimum(t *testing.T) {
	r := room{
		settings: roomSettings{arenaSize: defaultArenaSize},
		players:  make(map[string]*player),
		rng:      rand.New(rand.NewSource(1)),
	}
	p := &player{id: "test", lastMove: time.Now()}
	r.spawn(p)
	r.players[p.id] = p
	p.angle, p.wanted = 0, 0
	for i := range p.body {
		p.body[i] = point{700 - float64(i*11), 700}
	}
	for range foodTarget {
		r.food = append(r.food, food{X: 40, Y: 40})
	}

	p.boost = true
	r.step()
	if !p.boosting || p.body[0].X <= 700+145.0/tickRate {
		t.Fatal("a newly spawned snake did not accelerate")
	}
	for i := 1; i < boostCostTicks; i++ {
		r.step()
	}
	if len(p.body) != spawnLength-1 || len(r.food) != foodTarget+1 {
		t.Fatal("boost should spend one segment and leave a pellet")
	}

	p.body = p.body[:minBoostLength]
	x := p.body[0].X
	r.step()
	if p.boosting || math.Abs(p.body[0].X-x-145.0/tickRate) > 1e-8 {
		t.Fatal("boost should stop at the minimum length")
	}
}

func TestSlowClientReceivesLatestFoodAndPositions(t *testing.T) {
	r := botTestRoom(false)
	c := &client{id: "test", frames: make(chan roomFrame, 1)}
	r.add(c, "Test")
	r.step()
	r.broadcast()
	first := <-c.frames
	r.broadcast()
	if next := <-c.frames; first.food != next.food {
		t.Fatal("unchanged food should reuse its published map")
	}
	r.broadcast() // Leave an obsolete frame waiting for the writer.
	head := r.players[c.id].body[0]
	r.food[0] = food{X: int(head.X), Y: int(head.Y)}
	r.step()
	r.broadcast()
	latest := <-c.frames
	if latest.food == first.food {
		t.Fatal("a client skipping updates must still see food changes")
	}
	var s snapshot
	if err := json.Unmarshal(latest.players, &s); err != nil || s.Tick != r.tick {
		t.Fatal("writer received stale movement")
	}
}

func TestRoundBorderAndSafeRespawn(t *testing.T) {
	for _, size := range []int{minArenaSize, defaultArenaSize, maxArenaSize} {
		r := botTestRoom(false)
		r.settings.arenaSize = size
		c := &client{id: "test", out: make(chan []byte, 1)}
		r.add(c, "Test")
		p := r.players[c.id]
		center := r.center()
		angle := math.Pi / 4
		head := center.advance(angle, center.X-snakeRadius-1)
		for i := range p.body {
			p.body[i] = head.advance(angle, -float64(i*bodySpacing))
		}
		p.angle, p.wanted = angle, angle
		r.step()
		if p.life != 2 || len(c.out) != 1 || len(p.body) != spawnLength {
			t.Fatalf("touching the diagonal border should kill and respawn at size %d", size)
		}
		for _, part := range p.body {
			if !r.inside(part, snakeRadius) {
				t.Fatalf("respawn left a segment outside the arena at size %d", size)
			}
		}
		for _, f := range r.food {
			if !r.inside(point{float64(f.X), float64(f.Y)}, 0) {
				t.Fatalf("pellet outside the arena at size %d", size)
			}
		}
	}
}

func TestGrowthPastOldLimit(t *testing.T) {
	r := botTestRoom(false)
	p := &player{id: "test", body: make([]point, 150)}
	head := r.center()
	for i := range p.body {
		p.body[i] = point{head.X - float64(i*bodySpacing), head.Y}
	}
	r.players[p.id] = p
	r.food = []food{{X: int(head.X), Y: int(head.Y), Mass: 4}}
	r.step()
	if len(p.body) != 154 {
		t.Fatalf("eating at length 150 should still grow the snake, got %d", len(p.body))
	}
	if turnPerTick(1_000_000) <= 0 {
		t.Fatal("long snakes must still be able to turn")
	}
}

func TestHeadOnCollisionIsSimultaneous(t *testing.T) {
	r := botTestRoom(false)
	center := r.center()
	for _, side := range []int{-1, 1} {
		angle := 0.0
		if side > 0 {
			angle = math.Pi
		}
		p := &player{id: strconv.Itoa(side), angle: angle, wanted: angle,
			body: make([]point, spawnLength)}
		head := point{center.X + float64(side*12), center.Y}
		for i := range p.body {
			p.body[i] = head.advance(angle, -float64(i*bodySpacing))
		}
		r.players[p.id] = p
	}
	r.step()
	for _, p := range r.players {
		if p.life != 1 {
			t.Fatal("both snakes should respawn after a head-on collision")
		}
	}
}

func TestRoomColors(t *testing.T) {
	r := botTestRoom(true)
	check := func() {
		t.Helper()
		seen := map[int]bool{}
		for _, p := range r.players {
			if p.color < 0 || p.color >= maxPlayers || seen[p.color] {
				t.Fatalf("invalid or duplicate color %d for %s", p.color, p.id)
			}
			seen[p.color] = true
		}
	}
	for i := range maxPlayers {
		if !r.add(&client{id: strconv.Itoa(i)}, "Player") {
			t.Fatal("join failed")
		}
		check()
	}
	freed := r.players["1"].color
	r.remove("1")
	r.add(&client{id: "replacement"}, "Replacement")
	if r.players["replacement"].color != freed {
		t.Fatal("replacement did not receive the only free color")
	}
	check()
	for i := 2; i < maxPlayers; i++ {
		r.remove(strconv.Itoa(i))
		check()
	}
}
