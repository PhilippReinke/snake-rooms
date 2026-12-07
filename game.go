package main

import (
	"encoding/json"
	"math"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultArenaSize = 3000
	minArenaSize     = 1500
	maxArenaSize     = 6000
	tickRate         = 30
	foodTarget       = 480
	maxPlayers       = 24
	spawnLength      = 14
	minBoostLength   = 8
	boostCostTicks   = tickRate / 2
	normalSpeed      = 145.0
	boostSpeed       = 245.0
	bodySpacing      = 11
	collisionRadius  = 18
	snakeRadius      = 12
)

type point struct{ X, Y float64 }

func distanceSquared(a, b point) float64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

func (p point) advance(angle, distance float64) point {
	sin, cos := math.Sincos(angle)
	return point{p.X + cos*distance, p.Y + sin*distance}
}

type food struct {
	X    int `json:"x"`
	Y    int `json:"y"`
	Mass int `json:"mass,omitempty"`
}

type player struct {
	id         string
	name       string
	color      int
	angle      float64
	wanted     float64
	boost      bool
	boosting   bool
	boostTicks int
	body       []point
	client     *client
	lastMove   time.Time
	life       uint64
	bot        botNavigation
}

type playerView struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Color    int      `json:"color"`
	Angle    float64  `json:"angle"`
	Boosting bool     `json:"boosting"`
	Body     [][2]int `json:"body"`
	Life     uint64   `json:"life"`
}

type snapshot struct {
	Tick    uint64       `json:"tick"`
	Type    string       `json:"type"`
	Players []playerView `json:"players"`

	BoostFloor int `json:"boostFloor"`
}

type foodUpdate struct {
	data []byte
}

type roomFrame struct {
	players []byte
	food    *foodUpdate
}

type roomSettings struct {
	arenaSize int
	botCount  int
	fillBots  bool
}

type room struct {
	tick       uint64
	cachedFood *foodUpdate
	id         string
	name       string
	private    bool
	settings   roomSettings
	salt       []byte
	password   []byte
	mu         sync.Mutex
	players    map[string]*player
	food       []food
	bodies     bodyGrid
	rng        *rand.Rand
	count      atomic.Int32
	closed     atomic.Bool
	lastUsed   atomic.Int64
	done       chan struct{}
}

func newRoom(id, name string, private bool, settings roomSettings, salt, hash []byte) *room {
	r := &room{
		id: id, name: name, private: private, settings: settings,
		salt: salt, password: hash,
		players: make(map[string]*player),
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),
		done:    make(chan struct{}),
	}
	r.lastUsed.Store(time.Now().Unix())
	r.replenishFood()
	go r.run()
	return r
}

func (r *room) center() point {
	radius := float64(r.settings.arenaSize) / 2
	return point{radius, radius}
}

func (r *room) inside(p point, inset float64) bool {
	center := r.center()
	limit := center.X - inset
	return distanceSquared(p, center) < limit*limit
}

func (r *room) randomPoint(inset float64) point {
	center := r.center()
	radius := (center.X - inset) * math.Sqrt(r.rng.Float64())
	return center.advance(r.rng.Float64()*2*math.Pi, radius)
}

func (r *room) randomFood() food {
	p := r.randomPoint(40)
	return food{X: int(p.X), Y: int(p.Y)}
}

func (r *room) replenishFood() {
	size := r.settings.arenaSize
	target := int(foodTarget * int64(size) * int64(size) / (defaultArenaSize * defaultArenaSize))
	if len(r.food) < target || len(r.food) > target+100 {
		r.cachedFood = nil
	}
	for len(r.food) < target {
		r.food = append(r.food, r.randomFood())
	}
	if excess := len(r.food) - target - 100; excess > 0 {
		copy(r.food, r.food[excess:])
		r.food = r.food[:len(r.food)-excess]
	}
}

// Called under the room lock when there is space for another snake.
func (r *room) freeColor() int {
	var used [maxPlayers]bool
	for _, p := range r.players {
		used[p.color] = true
	}
	for color, taken := range used {
		if !taken {
			return color
		}
	}
	panic("room has no free snake color")
}

func (r *room) add(c *client, name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed.Load() || r.count.Load() >= maxPlayers {
		return false
	}
	if len(r.players) >= maxPlayers {
		r.removeLastBot()
	}
	p := &player{id: c.id, name: name, color: r.freeColor(),
		client: c, lastMove: time.Now()}
	r.spawn(p)
	r.players[p.id] = p
	r.count.Add(1)
	r.syncBots()
	r.lastUsed.Store(time.Now().Unix())
	return true
}

func (r *room) remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.players[id] == nil {
		return
	}
	delete(r.players, id)
	r.count.Add(-1)
	r.syncBots()
	if len(r.players) == 0 {
		r.lastUsed.Store(time.Now().Unix())
	}
}

func (r *room) input(id string, angle *float64, boost bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.players[id]; p != nil {
		if angle != nil {
			p.wanted = *angle
		}
		p.boost = boost
		p.lastMove = time.Now()
	}
}

func (r *room) spawn(p *player) {
	const length = (spawnLength - 1) * bodySpacing
	const clearance = 65
	var head point
	best := -1.0
	for range 24 {
		candidate := r.randomPoint(length + clearance)
		angle := r.rng.Float64() * 2 * math.Pi
		backY, backX := math.Sincos(angle + math.Pi)
		nearest := float64(clearance * clearance)
		for _, other := range r.players {
			if other == p {
				continue
			}
			for _, part := range other.body {
				dx, dy := part.X-candidate.X, part.Y-candidate.Y
				projection := min(length, max(0, dx*backX+dy*backY))
				dx, dy = dx-projection*backX, dy-projection*backY
				nearest = min(nearest, dx*dx+dy*dy)
			}
		}
		if nearest > best {
			head, p.angle, best = candidate, angle, nearest
		}
		if nearest >= clearance*clearance {
			break
		}
	}
	p.wanted = p.angle
	p.boost = false
	p.boosting = false
	p.boostTicks = 0
	p.life++
	p.bot = botNavigation{roamAngle: p.angle, roamUntil: r.tick + 2*tickRate,
		checkpoint: head, checkTick: r.tick + 4*tickRate}
	p.body = make([]point, spawnLength)
	for i := range p.body {
		p.body[i] = head.advance(p.angle, -float64(i*bodySpacing))
	}
}

func (r *room) run() {
	ticker := time.NewTicker(time.Second / tickRate)
	defer ticker.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-ticker.C:
			r.mu.Lock()
			if len(r.players) > 0 {
				r.step()
				r.broadcast()
			}
			r.mu.Unlock()
		}
	}
}

func turnDelta(from, to float64) float64 {
	return math.Atan2(math.Sin(to-from), math.Cos(to-from))
}

func turnPerTick(length int) float64 {
	growth := float64(max(0, length-spawnLength))
	return (5.2 - 1.7*growth/(growth+136)) / tickRate
}

func turnToward(angle, wanted, limit float64) float64 {
	return angle + min(limit, max(-limit, turnDelta(angle, wanted)))
}

func (r *room) step() {
	r.tick++
	if r.settings.botCount > 0 {
		r.bodies.rebuild(r.players)
		r.steerBots()
	}
	for _, p := range r.players {
		if time.Since(p.lastMove) > 2*time.Second {
			p.boost = false
		}
		p.angle = turnToward(p.angle, p.wanted, turnPerTick(len(p.body)))
		speed := normalSpeed
		p.boosting = p.boost && len(p.body) > minBoostLength
		if p.boosting {
			speed = boostSpeed
			p.boostTicks++
			if p.boostTicks == boostCostTicks {
				p.boostTicks = 0
				r.dropFood(p.body[len(p.body)-1], 1)
				p.body = p.body[:len(p.body)-1]
			}
		}
		p.body[0] = p.body[0].advance(p.angle, speed/tickRate)
		for i := 1; i < len(p.body); i++ {
			prev, cur := p.body[i-1], &p.body[i]
			dx, dy := prev.X-cur.X, prev.Y-cur.Y
			if distSquared := dx*dx + dy*dy; distSquared > bodySpacing*bodySpacing {
				scale := bodySpacing / math.Sqrt(distSquared)
				cur.X = prev.X - dx*scale
				cur.Y = prev.Y - dy*scale
			}
		}
	}

	r.bodies.rebuild(r.players)
	var crashed [maxPlayers]*player
	nCrashed := 0
	for _, p := range r.players {
		head := p.body[0]
		if !r.inside(head, snakeRadius) || r.bodies.near(head, p, collisionRadius) {
			crashed[nCrashed] = p
			nCrashed++
			continue
		}
		for i := 0; i < len(r.food); {
			f := r.food[i]
			if distanceSquared(head, point{float64(f.X), float64(f.Y)}) < 18*18 {
				tail := p.body[len(p.body)-1]
				for range max(1, f.Mass) {
					p.body = append(p.body, tail)
				}
				r.cachedFood = nil
				r.food[i] = r.food[len(r.food)-1]
				r.food = r.food[:len(r.food)-1]
			} else {
				i++
			}
		}
	}
	for _, p := range crashed[:nCrashed] {
		// Bundle a long snake's mass into richer pellets along its whole path.
		stride := max(5, (len(p.body)+79)/80)
		for i := 0; i < len(p.body); i += stride {
			r.dropFood(p.body[i], max(1, stride/5))
		}
		p.body = nil
	}
	for _, p := range crashed[:nCrashed] {
		r.spawn(p)
		if p.client != nil {
			p.client.sendJSON(map[string]string{"type": "died"})
		}
	}
	r.replenishFood()
}

func (r *room) dropFood(p point, mass int) {
	if r.inside(p, snakeRadius) {
		r.cachedFood = nil
		r.food = append(r.food, food{X: int(p.X), Y: int(p.Y), Mass: mass})
	}
}

func (r *room) broadcast() {
	// Cache immutable bytes so even a client that skips frames receives
	// the current food map before the corresponding player positions.
	if r.cachedFood == nil {
		data, err := json.Marshal(struct {
			Type string `json:"type"`
			Food []food `json:"food"`
		}{Type: "food", Food: r.food})
		if err != nil {
			return
		}
		r.cachedFood = &foodUpdate{data: data}
	}
	s := snapshot{Type: "state", Tick: r.tick, BoostFloor: minBoostLength,
		Players: make([]playerView, 0, len(r.players))}
	for _, p := range r.players {
		view := playerView{ID: p.id, Name: p.name, Color: p.color,
			Angle:    math.Remainder(p.angle, 2*math.Pi),
			Boosting: p.boosting,
			Life:     p.life,
			Body:     make([][2]int, len(p.body))}
		for i, part := range p.body {
			view.Body[i] = [2]int{int(part.X), int(part.Y)}
		}
		s.Players = append(s.Players, view)
	}
	data, err := json.Marshal(s)
	if err != nil {
		return
	}
	for _, p := range r.players {
		if p.client != nil {
			p.client.queueFrame(roomFrame{players: data, food: r.cachedFood})
		}
	}
}
