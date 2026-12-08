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
	snapshotEvery    = 2
	foodTarget       = 480
	maxPlayers       = 24
	spawnLength      = 14
	spawnMass        = 30
	minBoostMass     = 12
	boostCost        = 3
	boostCostTicks   = tickRate / 2
	normalSpeed      = 145.0
	boostSpeed       = 245.0
	bodySpacing      = 11
	pathScale        = 4 // Quarter-unit coordinates fit in int16 across the arena.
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

type player struct {
	id          string
	name        string
	color       int
	angle       float64
	wanted      float64
	turn        int
	pendingTurn int
	boost       bool
	boosting    bool
	boostTicks  int
	mass        int
	trail       trail
	viewBody    [][2]int16
	client      *client
	lastMove    time.Time
	life        uint64
	bot         botNavigation
}

func (p *player) bodyLength() float64 {
	return (spawnLength-1)*bodySpacing + float64(p.mass-spawnMass)*1.5
}

type playerView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Color    int        `json:"color"`
	Angle    float64    `json:"angle"`
	Boosting bool       `json:"boosting"`
	Score    int        `json:"score"`
	Body     [][2]int16 `json:"body"`
	Path     [3]int     `json:"path"` // Newest anchor, head gap, and length.
	Life     uint64     `json:"life"`
}

type snapshot struct {
	Tick    uint64       `json:"tick"`
	Type    string       `json:"type"`
	Players []playerView `json:"players"`

	BoostFloor int `json:"boostFloor"`
}

type roomFrame struct {
	players []byte
	food    []*foodUpdate
}

type roomSettings struct {
	arenaSize int
	botCount  int
	fillBots  bool
}

type room struct {
	tick     uint64
	id       string
	name     string
	owner    string
	private  bool
	settings roomSettings
	salt     []byte
	password []byte
	mu       sync.Mutex
	players  map[string]*player
	food     foodField
	bodies   bodyGrid
	views    []playerView
	rng      *rand.Rand
	count    atomic.Int32
	closed   atomic.Bool
	lastUsed atomic.Int64
	done     chan struct{}
	wake     chan struct{}
}

func newRoom(id, name string, private bool, settings roomSettings, salt, hash []byte) *room {
	r := &room{
		id: id, name: name, private: private, settings: settings,
		salt: salt, password: hash,
		players: make(map[string]*player),
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),
		done:    make(chan struct{}),
		wake:    make(chan struct{}, 1),
	}
	r.lastUsed.Store(time.Now().Unix())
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

func (r *room) replenishFood() {
	size := r.settings.arenaSize
	if r.food.width == 0 {
		r.food.init(size)
	}
	target := int(foodTarget * int64(size) * int64(size) / (defaultArenaSize * defaultArenaSize))
	for r.food.ambient < target {
		p := r.randomPoint(40)
		r.food.add(food{X: int(p.X), Y: int(p.Y), Mass: 1 + r.rng.Intn(3)}, false)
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
	if r.count.Add(1) == 1 {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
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
		r.bodies = bodyGrid{}
		r.views = nil
	}
}

func (r *room) input(id string, angle *float64, turn int, boost bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.players[id]; p != nil {
		if angle != nil {
			p.wanted = math.Remainder(*angle, 2*math.Pi)
		}
		p.turn = min(1, max(-1, turn))
		if p.turn != 0 || angle != nil {
			// Preserve a tap that begins and ends between two simulation ticks.
			p.pendingTurn = p.turn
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
			other.trail.eachPoint(other.bodyLength(), func(part point) {
				dx, dy := part.X-candidate.X, part.Y-candidate.Y
				projection := min(length, max(0, dx*backX+dy*backY))
				dx, dy = dx-projection*backX, dy-projection*backY
				nearest = min(nearest, dx*dx+dy*dy)
			})
		}
		if nearest > best {
			head, p.angle, best = candidate, angle, nearest
		}
		if nearest >= clearance*clearance {
			break
		}
	}
	p.wanted = p.angle
	p.turn = 0
	p.pendingTurn = 0
	p.boost = false
	p.boosting = false
	p.boostTicks = 0
	p.mass = spawnMass
	p.life++
	p.bot = botNavigation{roamAngle: p.angle, roamUntil: r.tick + 2*tickRate,
		checkpoint: head, checkTick: r.tick + 4*tickRate}
	p.trail.reset(head, p.angle)
	if cap(p.viewBody) > spawnLength*4 {
		p.viewBody = nil
	}
}

func (r *room) run() {
	var ticker *time.Ticker
	var ticks <-chan time.Time
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()
	for {
		select {
		case <-r.done:
			return
		case <-r.wake:
			if ticker == nil {
				ticker = time.NewTicker(time.Second / tickRate)
				ticks = ticker.C
			}
		case <-ticks:
			r.mu.Lock()
			if r.closed.Load() {
				r.mu.Unlock()
				return
			}
			if len(r.players) == 0 {
				ticker.Stop()
				ticker, ticks = nil, nil
			} else {
				r.step()
				if r.tick%snapshotEvery == 0 {
					r.broadcast()
				}
			}
			r.mu.Unlock()
		}
	}
}

func turnDelta(from, to float64) float64 {
	return math.Atan2(math.Sin(to-from), math.Cos(to-from))
}

func turnPerTick(length float64, boosting bool) float64 {
	growth := max(0, length-(spawnLength-1)*bodySpacing)
	rate := 5.2 - 1.7*growth/(growth+1500)
	if boosting {
		rate *= .8
	}
	return rate / tickRate
}

func turnToward(angle, wanted, limit float64) float64 {
	return angle + min(limit, max(-limit, turnDelta(angle, wanted)))
}

func (r *room) step() {
	r.tick++
	if r.food.width == 0 {
		r.replenishFood()
	}
	now := time.Now()
	for _, p := range r.players {
		if now.Sub(p.lastMove) > 2*time.Second {
			p.boost = false
			p.turn = 0
			p.pendingTurn = 0
		}
		speed := normalSpeed
		p.boosting = p.boost && p.mass >= minBoostMass+boostCost
		limit := turnPerTick(p.bodyLength(), p.boosting)
		turn := p.turn
		if turn == 0 {
			turn = p.pendingTurn
		}
		p.pendingTurn = 0
		if turn != 0 {
			p.angle = math.Remainder(p.angle+float64(turn)*limit, 2*math.Pi)
			p.wanted = p.angle
		} else {
			p.angle = turnToward(p.angle, p.wanted, limit)
		}
		if p.boosting {
			speed = boostSpeed
			p.boostTicks++
			if p.boostTicks == boostCostTicks {
				p.boostTicks = 0
				_, tail := p.trail.tailPosition(p.bodyLength())
				r.dropFood(tail, boostCost, 0)
				p.mass -= boostCost
			}
		}
		p.trail.advance(p.angle, speed/tickRate)
	}

	opponents := len(r.players) > 1
	if opponents {
		r.bodies.rebuild(r.players)
	}
	var crashed [maxPlayers]*player
	nCrashed := 0
	for _, p := range r.players {
		head := p.trail.head
		if !r.inside(head, snakeRadius) || (opponents && r.bodies.near(head, p, collisionRadius)) {
			crashed[nCrashed] = p
			nCrashed++
			continue
		}
		p.mass += r.food.eat(head)
		p.trail.trim(p.bodyLength())
	}
	for _, p := range crashed[:nCrashed] {
		r.dropCarcass(p)
		p.trail = trail{}
	}
	for _, p := range crashed[:nCrashed] {
		r.spawn(p)
		if p.client != nil {
			p.client.sendJSON(map[string]string{"type": "died"})
		}
	}
	r.replenishFood()
	if r.settings.botCount > 0 {
		if opponents && nCrashed > 0 {
			r.bodies.rebuild(r.players)
		}
		r.steerBots()
	}
}

func (r *room) dropCarcass(p *player) {
	length := p.trail.visibleLength(p.bodyLength())
	mass := p.mass * 3 / 4
	count := min(maxDeathDrops, 1+int(length)/22, mass/4)
	for i := range count {
		distance := (float64(i) + .5) * length / float64(count)
		_, position := p.trail.tailPosition(distance)
		value := mass / count
		if i < mass%count {
			value++
		}
		r.dropFood(position, value, p.color+1)
	}
}

func (r *room) dropFood(p point, mass, glow int) {
	if r.inside(p, snakeRadius) {
		r.food.add(food{X: int(p.X), Y: int(p.Y), Mass: mass, Glow: glow}, true)
	}
}

func (r *room) broadcast() {
	if cap(r.views) < len(r.players) {
		r.views = make([]playerView, 0, maxPlayers)
	}
	clear(r.views)
	r.views = r.views[:0]
	for _, p := range r.players {
		p.viewBody = p.viewBody[:0]
		length := p.trail.visibleLength(p.bodyLength())
		p.trail.eachPoint(length, func(part point) {
			p.viewBody = append(p.viewBody, [2]int16{
				int16(math.Round(part.X * pathScale)), int16(math.Round(part.Y * pathScale)),
			})
		})
		r.views = append(r.views, playerView{ID: p.id, Name: p.name, Color: p.color,
			Angle:    math.Remainder(p.angle, 2*math.Pi),
			Boosting: p.boosting,
			Score:    p.mass,
			Life:     p.life,
			Body:     p.viewBody,
			Path: [3]int{p.trail.sequence, int(math.Round(p.trail.gap * pathScale)),
				int(math.Round(length * pathScale))}})
	}
	s := snapshot{Type: "state", Tick: r.tick, BoostFloor: minBoostMass + boostCost,
		Players: r.views}
	data, err := json.Marshal(s)
	if err != nil {
		return
	}
	frame := roomFrame{players: data, food: r.food.snapshot()}
	for _, p := range r.players {
		if p.client != nil {
			p.client.queueFrame(frame)
		}
	}
}
