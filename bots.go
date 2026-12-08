package main

import "math"

var botIDs = [...]string{
	"bot-orbit", "bot-cinder", "bot-comet", "bot-ripple", "bot-flint", "bot-moss",
	"bot-drift", "bot-spark", "bot-nova", "bot-fern", "bot-flare", "bot-tide",
}
var botNames = [...]string{
	"Orbit", "Cinder", "Comet", "Ripple", "Flint", "Moss",
	"Drift", "Spark", "Nova", "Fern", "Flare", "Tide",
}

const legacyBotCount = 3

func (r *room) removeLastBot() {
	for i := r.settings.botCount - 1; i >= 0; i-- {
		if id := botIDs[i]; r.players[id] != nil {
			delete(r.players, id)
			return
		}
	}
}

// Bots occupy spare slots only while at least one human is playing.
func (r *room) syncBots() {
	humans := int(r.count.Load())
	needed := 0
	if humans > 0 {
		needed = min(r.settings.botCount, maxPlayers-humans)
		if r.settings.fillBots {
			needed = max(0, r.settings.botCount+1-humans)
		}
	}
	for i, id := range botIDs[:r.settings.botCount] {
		if i >= needed {
			delete(r.players, id)
		} else if r.players[id] == nil {
			p := &player{id: id, name: botNames[i] + " · Bot", color: r.freeColor()}
			r.spawn(p)
			r.players[id] = p
		}
	}
}

type botNavigation struct {
	roamAngle   float64
	roamUntil   uint64
	checkpoint  point
	checkTick   uint64
	escapeUntil uint64
}

// Each bot thinks five times a second, staggered across simulation ticks.
func (r *room) steerBots() {
	const decisionInterval = tickRate / 5
	for i := int(r.tick % decisionInterval); i < r.settings.botCount; i += decisionInterval {
		if p := r.players[botIDs[i]]; p != nil {
			r.steerBot(p)
		}
	}
}

func (r *room) steerBot(p *player) {
	head, nav := p.trail.head, &p.bot
	center := r.center()
	towardCenter := math.Atan2(center.Y-head.Y, center.X-head.X)
	nearEdge := !r.inside(head, 180)
	if r.tick >= nav.checkTick {
		if distanceSquared(head, nav.checkpoint) < 140*140 {
			// Give up on nearby food and travel across open space for a while.
			nav.escapeUntil = r.tick + 3*tickRate
			nav.roamAngle = towardCenter + (r.rng.Float64()-.5)*math.Pi/2
			nav.roamUntil = nav.escapeUntil
		}
		nav.checkpoint, nav.checkTick = head, r.tick+4*tickRate
	}
	if r.tick >= nav.roamUntil {
		nav.roamAngle = p.angle + (r.rng.Float64()-.5)*math.Pi/2
		nav.roamUntil = r.tick + uint64(2*tickRate+r.rng.Intn(2*tickRate))
	}

	wanted := nav.roamAngle
	if nearEdge {
		wanted = towardCenter
	} else if r.tick >= nav.escapeUntil {
		wanted = r.foodHeading(p, wanted)
	}

	// Predict the turn with the same speed and turning limit as the simulation.
	// Keep the heading closest to our goal that clears the full lookahead.
	const lookahead = 24
	best, bestClear, bestTurn := p.angle, -1, math.Inf(1)
	for _, offset := range [...]float64{0, .28, -.28, .55, -.55, .9, -.9, 1.3, -1.3, 1.8, -1.8, 2.4, -2.4, math.Pi} {
		candidate := wanted + offset
		clear := r.clearBotPath(p, candidate, lookahead)
		turn := math.Abs(turnDelta(p.angle, candidate))
		if clear > bestClear || (clear == bestClear && turn < bestTurn) {
			best, bestClear, bestTurn = candidate, clear, turn
		}
		if clear == lookahead {
			break
		}
	}
	p.wanted = best
}

func (r *room) foodHeading(p *player, fallback float64) float64 {
	head := p.trail.head
	sin, cos := math.Sincos(p.angle)
	wanted, best := fallback, 300.0*300
	r.food.nearby(head, 600, func(cell *foodCell) {
		for _, f := range cell.pellets {
			dx, dy := float64(f.X)-head.X, float64(f.Y)-head.Y
			forward := dx*cos + dy*sin
			lateral := dy*cos - dx*sin
			// Ignore close pellets that the snake cannot turn sharply enough to reach.
			if forward <= 0 || math.Abs(lateral) > 10+.55*forward {
				continue
			}
			score := (dx*dx + dy*dy + 3*lateral*lateral) / float64(min(4, f.Mass))
			if score < best {
				wanted, best = math.Atan2(dy, dx), score
			}
		}
	})
	return wanted
}

func (r *room) clearBotPath(p *player, wanted float64, ticks int) int {
	head, angle := p.trail.head, p.angle
	turn := turnPerTick(p.bodyLength(), false)
	for i := range ticks {
		angle = turnToward(angle, wanted, turn)
		head = head.advance(angle, normalSpeed/tickRate)
		if !r.inside(head, snakeRadius+8) || r.bodies.near(head, p, collisionRadius+8) {
			return i
		}
	}
	return ticks
}
