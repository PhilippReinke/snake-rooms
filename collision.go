package main

type bodyPart struct {
	position point
	owner    *player
	next     int
}

// Index body points by cell so each head only checks nearby opponents.
type bodyGrid struct {
	cells map[[2]int]int
	parts []bodyPart
}

const cellSize = 32

func (g *bodyGrid) rebuild(players map[string]*player) {
	if g.cells == nil {
		g.cells = make(map[[2]int]int)
	}
	clear(g.cells)
	previousSize := len(g.parts)
	g.parts = g.parts[:0]
	for _, p := range players {
		p.trail.eachPoint(p.bodyLength(), func(position point) {
			cell := [2]int{int(position.X / cellSize), int(position.Y / cellSize)}
			g.parts = append(g.parts, bodyPart{position, p, g.cells[cell]})
			g.cells[cell] = len(g.parts)
		})
	}
	if previousSize > len(g.parts) {
		clear(g.parts[len(g.parts):previousSize])
	}
}

func (g *bodyGrid) near(position point, except *player, radius float64) bool {
	left, right := int((position.X-radius)/cellSize), int((position.X+radius)/cellSize)
	top, bottom := int((position.Y-radius)/cellSize), int((position.Y+radius)/cellSize)
	for y := top; y <= bottom; y++ {
		for x := left; x <= right; x++ {
			for i := g.cells[[2]int{x, y}]; i != 0; {
				part := g.parts[i-1]
				if part.owner != except && distanceSquared(position, part.position) < radius*radius {
					return true
				}
				i = part.next
			}
		}
	}
	return false
}
