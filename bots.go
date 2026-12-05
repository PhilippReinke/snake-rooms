package main

import (
	"math"
)

var botIDs = [...]string{"bot-orbit", "bot-cinder", "bot-comet"}
var botNames = [...]string{"Orbit · Bot", "Cinder · Bot", "Comet · Bot"}

// Fill to four snakes while people are playing. Human arrivals replace bots.
func (r *room) syncBots() {
	if !r.bots {
		return
	}
	humans := int(r.count.Load())
	needed := 0
	if humans > 0 {
		needed = max(0, 4-humans)
	}
	for i, id := range botIDs {
		if i >= needed {
			delete(r.players, id)
		} else if r.players[id] == nil {
			p := &player{id: id, name: botNames[i], color: r.freeColor()}
			r.spawn(p)
			r.players[id] = p
		}
	}
}

// Each bot thinks five times a second, on its own simulation tick.
func (r *room) steerBots() {
	slot := r.decisionTick
	r.decisionTick = (slot + 1) % (tickRate / 5)
	if slot >= len(botIDs) {
		return
	}
	p := r.players[botIDs[slot]]
	if p == nil {
		return
	}
	head := p.body[0]
	sin, cos := math.Sincos(p.angle)
	x, y := cos, sin
	best := math.Inf(1)
	for _, f := range r.food {
		dx, dy := float64(f.X)-head.X, float64(f.Y)-head.Y
		dist := dx*dx + dy*dy
		score := dist
		if dx*cos+dy*sin < 0 {
			score *= 4
		}
		if score < best && dist > 0 {
			best = score
			scale := 1 / math.Sqrt(dist)
			x, y = dx*scale, dy*scale
		}
	}

	// Look ahead so the snake has time to turn away from a body or wall.
	ahead := point{head.X + 55*cos, head.Y + 55*sin}
	for _, other := range r.players {
		if other == p {
			continue
		}
		for i := 0; i < len(other.body); i += 3 {
			dx := ahead.X - other.body[i].X
			dy := ahead.Y - other.body[i].Y
			dist := dx*dx + dy*dy
			if dist < 75*75 {
				weight := 75 / max(dist, 1)
				x += dx * weight
				y += dy * weight
			}
		}
	}
	const margin = 100
	x += (max(0, margin-ahead.X) - max(0, ahead.X-worldSize+margin)) / 25
	y += (max(0, margin-ahead.Y) - max(0, ahead.Y-worldSize+margin)) / 25
	p.wanted = math.Atan2(y, x)
}
