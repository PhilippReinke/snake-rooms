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
	worldSize      = 3000
	tickRate       = 30
	foodTarget     = 480
	maxPlayers     = 24
	maxBody        = 150
	spawnLength    = 14
	minBoostLength = 8
	boostCostTicks = tickRate / 2
)

type point struct{ X, Y float64 }

type food struct {
	X int `json:"x"`
	Y int `json:"y"`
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
}

type playerView struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Color    int      `json:"color"`
	Angle    float64  `json:"angle"`
	Boosting bool     `json:"boosting"`
	Body     [][2]int `json:"body"`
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

type room struct {
	tick         uint64
	cachedFood   *foodUpdate
	id           string
	name         string
	private      bool
	bots         bool
	decisionTick int
	salt         []byte
	password     []byte
	mu           sync.Mutex
	players      map[string]*player
	food         []food
	rng          *rand.Rand
	count        atomic.Int32
	closed       atomic.Bool
	lastUsed     atomic.Int64
	done         chan struct{}
}

func newRoom(id, name string, private, bots bool, salt, hash []byte) *room {
	r := &room{
		id: id, name: name, private: private, bots: bots,
		salt: salt, password: hash,
		players: make(map[string]*player),
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),
		done:    make(chan struct{}),
	}
	r.lastUsed.Store(time.Now().Unix())
	for i := 0; i < foodTarget; i++ {
		r.cachedFood = nil
		r.food = append(r.food, r.randomFood())
	}
	go r.run()
	return r
}

func (r *room) randomFood() food {
	return food{r.rng.Intn(worldSize-80) + 40,
		r.rng.Intn(worldSize-80) + 40}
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
	if r.closed.Load() || len(r.players) >= maxPlayers {
		return false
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
	x := float64(r.rng.Intn(worldSize-500) + 250)
	y := float64(r.rng.Intn(worldSize-500) + 250)
	p.angle = r.rng.Float64() * 2 * math.Pi
	p.wanted = p.angle
	p.boost = false
	p.boosting = false
	p.boostTicks = 0
	p.body = make([]point, spawnLength)
	for i := range p.body {
		d := float64(i * 11)
		p.body[i] = point{x - math.Cos(p.angle)*d,
			y - math.Sin(p.angle)*d}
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

func (r *room) step() {
	const dt = 1.0 / tickRate
	r.tick++
	if r.bots {
		r.steerBots()
	}
	for _, p := range r.players {
		if time.Since(p.lastMove) > 2*time.Second {
			p.boost = false
		}
		growth := float64(max(0, len(p.body)-spawnLength))
		turnLimit := (5.2 - 1.7*growth/(maxBody-spawnLength)) * dt
		p.angle += min(turnLimit, max(-turnLimit,
			turnDelta(p.angle, p.wanted)))
		speed := 145.0
		p.boosting = p.boost && len(p.body) > minBoostLength
		if p.boosting {
			speed = 245
			p.boostTicks++
			if p.boostTicks == boostCostTicks {
				p.boostTicks = 0
				tail := p.body[len(p.body)-1]
				r.cachedFood = nil
				r.food = append(r.food, food{int(tail.X), int(tail.Y)})
				p.body = p.body[:len(p.body)-1]
			}
		}
		head := &p.body[0]
		head.X = math.Max(12, math.Min(worldSize-12,
			head.X+math.Cos(p.angle)*speed*dt))
		head.Y = math.Max(12, math.Min(worldSize-12,
			head.Y+math.Sin(p.angle)*speed*dt))
		for i := 1; i < len(p.body); i++ {
			prev, cur := p.body[i-1], &p.body[i]
			dx, dy := prev.X-cur.X, prev.Y-cur.Y
			dist := math.Hypot(dx, dy)
			if dist > 11 {
				cur.X = prev.X - dx*11/dist
				cur.Y = prev.Y - dy*11/dist
			}
		}
	}
	for _, p := range r.players {
		head := p.body[0]
		dead := false
		for _, other := range r.players {
			if other == p {
				continue
			}
			for i := 0; i < len(other.body); i += 2 {
				part := other.body[i]
				dx, dy := head.X-part.X, head.Y-part.Y
				if math.Abs(dx) < 11 && math.Abs(dy) < 11 &&
					dx*dx+dy*dy < 121 {
					dead = true
					break
				}
			}
			if dead {
				break
			}
		}
		if dead {
			for i := 0; i < len(p.body); i += 5 {
				part := p.body[i]
				r.cachedFood = nil
				r.food = append(r.food, food{int(part.X), int(part.Y)})
			}
			r.spawn(p)
			if p.client != nil {
				p.client.sendJSON(map[string]string{"type": "died"})
			}
			continue
		}
		for i := 0; i < len(r.food); {
			f := r.food[i]
			dx := head.X - float64(f.X)
			dy := head.Y - float64(f.Y)
			if dx*dx+dy*dy < 18*18 {
				if len(p.body) < maxBody {
					p.body = append(p.body,
						p.body[len(p.body)-1])
				}
				r.cachedFood = nil
				r.food[i] = r.food[len(r.food)-1]
				r.food = r.food[:len(r.food)-1]
			} else {
				i++
			}
		}
	}
	for len(r.food) < foodTarget {
		r.cachedFood = nil
		r.food = append(r.food, r.randomFood())
	}
	if len(r.food) > foodTarget+100 {
		r.cachedFood = nil
		r.food = r.food[len(r.food)-foodTarget-100:]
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
