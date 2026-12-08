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
	p.trail.reset(point{700, 700}, 0)
	r.food.init(defaultArenaSize)
	for range foodTarget {
		r.food.add(food{X: 40, Y: 40, Mass: 1}, false)
	}

	p.boost = true
	r.step()
	if !p.boosting || p.trail.head.X <= 700+normalSpeed/tickRate {
		t.Fatal("a newly spawned snake did not accelerate")
	}
	for i := 1; i < boostCostTicks; i++ {
		r.step()
	}
	if p.mass != spawnMass-boostCost || r.food.nextDrop != 1 {
		t.Fatal("boost should spend mass and leave a pellet")
	}

	p.mass = minBoostMass
	x := p.trail.head.X
	r.step()
	if p.boosting || math.Abs(p.trail.head.X-x-normalSpeed/tickRate) > 1e-8 {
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
	if next := <-c.frames; &first.food[0] != &next.food[0] {
		t.Fatal("unchanged food should reuse its published map")
	}
	r.dropFood(point{500, 1400}, 6, 1)
	r.broadcast() // Leave one food update in an obsolete frame.
	head := r.players[c.id].trail.head
	r.food.add(food{X: int(head.X), Y: int(head.Y), Mass: 3}, false)
	r.dropFood(point{2500, 1400}, 6, 2)
	r.step()
	r.broadcast()
	latest := <-c.frames
	for _, position := range []point{{500, 1400}, {2500, 1400}} {
		index := r.food.coordinate(position.Y)*r.food.width + r.food.coordinate(position.X)
		if latest.food[index] == first.food[index] {
			t.Fatal("a client skipping updates must still see changes to both cells")
		}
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
		p.trail.reset(head, angle)
		p.angle, p.wanted = angle, angle
		r.step()
		if p.life != 2 || len(c.out) != 1 || p.mass != spawnMass {
			t.Fatalf("touching the diagonal border should kill and respawn at size %d", size)
		}
		p.trail.eachPoint(p.bodyLength(), func(part point) {
			if !r.inside(part, snakeRadius) {
				t.Fatalf("respawn left a segment outside the arena at size %d", size)
			}
		})
		for _, cell := range r.food.cells {
			for _, f := range cell.pellets {
				if !r.inside(f.position(), 0) {
					t.Fatalf("pellet outside the arena at size %d", size)
				}
			}
		}
	}
}

func TestGrowthPastOldLimit(t *testing.T) {
	r := botTestRoom(false)
	p := &player{id: "test", mass: 1500}
	head := r.center()
	p.trail.reset(head, 0)
	r.players[p.id] = p
	r.food.init(r.settings.arenaSize)
	r.food.add(food{X: int(head.X), Y: int(head.Y), Mass: 4}, false)
	r.step()
	if p.mass != 1504 || p.bodyLength() <= 150*bodySpacing {
		t.Fatalf("eating beyond the old length limit should still grow the snake, got score %d", p.mass)
	}
	if turnPerTick(1_000_000, false) <= 0 {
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
		p := &player{id: strconv.Itoa(side), angle: angle, wanted: angle, mass: spawnMass}
		head := point{center.X + float64(side*12), center.Y}
		p.trail.reset(head, angle)
		r.players[p.id] = p
	}
	r.step()
	for _, p := range r.players {
		if p.life != 1 {
			t.Fatal("both snakes should respawn after a head-on collision")
		}
	}
}

func TestTrailKeepsItsRadiusAfterRepeatedCircles(t *testing.T) {
	const radius = 70.0
	const stepsPerCircle = 72
	const turn = 2 * math.Pi / stepsPerCircle
	step := 2 * radius * math.Sin(turn/2)
	length := 1.2 * stepsPerCircle * step
	center := point{750, 750}
	var trail trail
	trail.reset(point{center.X + radius, center.Y}, math.Pi/2)
	for i := range stepsPerCircle * 30 {
		trail.advance(math.Pi/2+(float64(i)+.5)*turn, step)
		trail.trim(length)
	}
	count := 0
	trail.eachPoint(length, func(p point) {
		count++
		if got := math.Sqrt(distanceSquared(center, p)); math.Abs(got-radius) > .5 {
			t.Fatalf("body cut inside the head's circular path: radius %.3f", got)
		}
	})
	if count < int(length/bodySpacing) {
		t.Fatal("trail shortened while turning")
	}
}

func TestKeyboardTurnEndsWhenReleased(t *testing.T) {
	r := botTestRoom(false)
	p := &player{id: "test", mass: spawnMass}
	p.trail.reset(r.center(), 0)
	r.players[p.id] = p
	oldAim := -math.Pi / 2
	r.input(p.id, &oldAim, 0, false)
	r.input(p.id, nil, 1, false)
	for range 3 {
		r.step()
	}
	turned := p.angle
	if turned <= 0 {
		t.Fatal("the turn should override the previous pointer heading")
	}
	r.input(p.id, nil, 0, false)
	for range 3 {
		r.step()
	}
	if p.angle != turned {
		t.Fatal("the snake kept turning after the key was released")
	}
	r.input(p.id, nil, -1, false)
	r.input(p.id, nil, 0, false)
	r.step()
	if p.angle >= turned {
		t.Fatal("a tap between ticks should still turn the snake")
	}
}

func TestCarcassDropsMoreMassForLargerSnakes(t *testing.T) {
	lastCount := 0
	for _, mass := range []int{spawnMass, 150, 500} {
		r := botTestRoom(false)
		r.food.init(r.settings.arenaSize)
		p := player{mass: mass, color: 3}
		p.trail.reset(point{400, 1500}, 0)
		for range 120 {
			p.trail.advance(0, 8)
			p.trail.trim(p.bodyLength())
		}
		r.dropCarcass(&p)
		count, total := 0, 0
		for _, cell := range r.food.cells {
			for _, f := range cell.pellets {
				if f.Mass <= 3 || f.Glow != p.color+1 || f.Y != 1500 {
					t.Fatalf("expected a higher-value pellet along the snake's path, got %+v", f)
				}
				count++
				total += f.Mass
			}
		}
		if total != mass*3/4 || count <= lastCount || count > maxDeathDrops {
			t.Fatalf("score %d dropped %d points in %d pellets", mass, total, count)
		}
		lastCount = count
	}
}

func TestDropLimitKeepsAmbientFoodAndNewestLoot(t *testing.T) {
	var field foodField
	field.init(defaultArenaSize)
	field.add(food{X: 800, Y: 800, Mass: 1}, false)
	field.add(food{X: 800, Y: 800, Mass: 4}, true)
	for range maxDroppedFood {
		field.add(food{X: 1200, Y: 1200, Mass: 5}, true)
	}
	if got := field.eat(point{800, 800}); got != 1 || field.ambient != 0 {
		t.Fatalf("expected just the ambient pellet, got %d points", got)
	}
	if got := field.eat(point{1200, 1200}); got != 5*maxDroppedFood {
		t.Fatalf("expected the newest drops, got %d points", got)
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
